//! Reading a `.7z` bundle through `sevenz-rust2`, with this crate's own extraction
//! loop: the library only ever hands over bytes, and every path, limit and cancellation
//! check is this crate's.

mod header;
#[cfg(test)]
mod tests;

use std::collections::HashMap;
use std::fs::File;
use std::io::{BufReader, Read};
use std::panic::{AssertUnwindSafe, catch_unwind};
use std::path::{Path, PathBuf};

use homedeck_core::CancellationToken;
use sevenz_rust2::{Archive, ArchiveEntry, BlockDecoder, Coder, Password};

use crate::error::{ArchiveError, Result};

use super::limits::ExtractLimits;
use super::members::{Member, MemberKind, ValidatedMembers, forbidden};
use super::staging::{Flow, MemberSource, Visit, unreadable};

/// One decoder thread: the multi-threaded LZMA2 reader allocates a dictionary per
/// thread, which would multiply the ceiling `header` enforces.
const DECODER_THREADS: u32 = 1;
const DRAIN_CHUNK_BYTES: usize = 64 * 1024;

const ATTRIBUTE_REPARSE_POINT: u32 = 0x400;
/// Set by 7-Zip when the upper half of the attributes is a Unix `st_mode`.
const ATTRIBUTE_UNIX_EXTENSION: u32 = 0x8000;
const UNIX_TYPE_MASK: u32 = 0o170_000;
const UNIX_TYPE_REGULAR: u32 = 0o100_000;
const UNIX_TYPE_DIRECTORY: u32 = 0o040_000;
const UNIX_TYPE_SYMLINK: u32 = 0o120_000;

pub(super) struct SevenZipSource {
    path: PathBuf,
    reader: BufReader<File>,
    archive: Archive,
    members: ValidatedMembers,
}

impl SevenZipSource {
    pub(super) fn open(path: &Path, limits: ExtractLimits) -> Result<Self> {
        header::guard(path)?;
        let file = File::open(path).map_err(|source| ArchiveError::Read {
            path: path.to_path_buf(),
            source,
        })?;
        let mut reader = BufReader::new(file);
        let archive = contained(path, || Archive::read(&mut reader, &Password::empty()))?
            .map_err(|source| library_error(path, source))?;

        for coder in archive.blocks.iter().flat_map(|block| &block.coders) {
            let properties = coder_properties(coder)
                .ok_or_else(|| unreadable(path, "a coder's properties cannot be inspected"))?;
            header::check_coder(path, coder.encoder_method_id(), &properties)?;
        }
        let listed = archive
            .files
            .iter()
            .map(member_of)
            .collect::<Result<Vec<_>>>()?;
        let members = ValidatedMembers::check(path, listed, limits)?;
        Ok(Self {
            path: path.to_path_buf(),
            reader,
            archive,
            members,
        })
    }
}

impl MemberSource for SevenZipSource {
    fn members(&self) -> &ValidatedMembers {
        &self.members
    }

    fn walk(
        &mut self,
        only: Option<usize>,
        cancel: &CancellationToken,
        visit: &mut Visit<'_>,
    ) -> Result<()> {
        // Names are unique once validated, so a name identifies its index.
        let indices: HashMap<&str, usize> = self
            .archive
            .files
            .iter()
            .enumerate()
            .map(|(index, entry)| (entry.name.as_str(), index))
            .collect();
        let wanted = |index: usize| only.is_none_or(|only| only == index);
        let password = Password::empty();
        let path = self.path.as_path();

        for block in 0..self.archive.blocks.len() {
            if cancel.is_cancelled() {
                return Err(ArchiveError::Cancelled);
            }
            let decoder = BlockDecoder::new(
                DECODER_THREADS,
                block,
                &self.archive,
                &password,
                &mut self.reader,
            );
            if !decoder
                .entries()
                .iter()
                .any(|entry| indices.get(entry.name.as_str()).is_some_and(|i| wanted(*i)))
            {
                continue;
            }
            let mut failure = None;
            let mut stopped = false;
            let decoded = contained(path, || {
                decoder.for_each_entries(&mut |entry, content| {
                    if !entry.has_stream || entry.is_directory {
                        return Ok(true);
                    }
                    let outcome = match indices.get(entry.name.as_str()) {
                        Some(&index) if wanted(index) => visit(index, content),
                        _ => Ok(Flow::Continue),
                    };
                    // The next member starts where this one ends, so whatever the
                    // visitor left unread has to be consumed.
                    match outcome.and_then(|flow| drain(path, content, cancel).map(|()| flow)) {
                        Ok(Flow::Continue) => Ok(true),
                        Ok(Flow::Stop) => {
                            stopped = true;
                            Ok(false)
                        }
                        Err(error) => {
                            failure = Some(error);
                            Ok(false)
                        }
                    }
                })
            })?;
            if let Some(error) = failure {
                return Err(error);
            }
            if cancel.is_cancelled() {
                return Err(ArchiveError::Cancelled);
            }
            decoded.map_err(|source| library_error(path, source))?;
            if stopped {
                return Ok(());
            }
        }

        // Empty files carry no data stream, so no block yields them reliably.
        for (index, entry) in self.archive.files.iter().enumerate() {
            if entry.has_stream || entry.is_directory || !wanted(index) {
                continue;
            }
            if visit(index, &mut std::io::empty())? == Flow::Stop {
                break;
            }
        }
        Ok(())
    }
}

fn drain(archive: &Path, content: &mut dyn Read, cancel: &CancellationToken) -> Result<()> {
    let mut buffer = vec![0u8; DRAIN_CHUNK_BYTES];
    loop {
        if cancel.is_cancelled() {
            return Err(ArchiveError::Cancelled);
        }
        match content.read(&mut buffer) {
            Ok(0) => return Ok(()),
            Ok(_) => {}
            Err(error) => return Err(unreadable(archive, &error.to_string())),
        }
    }
}

/// The decoder parses untrusted bytes; a panic inside it must fail this archive rather
/// than the thread that asked about it.
fn contained<T>(archive: &Path, call: impl FnOnce() -> T) -> Result<T> {
    catch_unwind(AssertUnwindSafe(call))
        .map_err(|_| unreadable(archive, "the 7z decoder failed on malformed data"))
}

fn library_error(path: &Path, source: sevenz_rust2::Error) -> ArchiveError {
    ArchiveError::SevenZip {
        path: path.to_path_buf(),
        source,
    }
}

fn member_of(entry: &ArchiveEntry) -> Result<Member> {
    if entry.is_anti_item {
        return Err(forbidden(&entry.name, "it is a deletion marker"));
    }
    let attributes = if entry.has_windows_attributes {
        entry.windows_attributes
    } else {
        0
    };
    let unix_type = (attributes >> 16) & UNIX_TYPE_MASK;
    let unix_mode = (attributes & ATTRIBUTE_UNIX_EXTENSION != 0).then_some(attributes >> 16);
    let special_unix_type =
        unix_mode.is_some() && !matches!(unix_type, 0 | UNIX_TYPE_REGULAR | UNIX_TYPE_DIRECTORY);
    if attributes & ATTRIBUTE_REPARSE_POINT != 0
        || unix_type == UNIX_TYPE_SYMLINK
        || special_unix_type
    {
        return Err(forbidden(&entry.name, "it is a link or a special file"));
    }
    if entry.is_directory && entry.has_stream {
        return Err(forbidden(&entry.name, "a folder that carries data"));
    }
    if !entry.has_stream && entry.size != 0 {
        return Err(forbidden(
            &entry.name,
            "it declares a size but carries no data",
        ));
    }
    Ok(Member {
        name: entry.name.clone(),
        kind: if entry.is_directory {
            MemberKind::Directory
        } else {
            MemberKind::File
        },
        size: entry.size,
        unix_mode,
    })
}

/// A coder's property bytes, read out of its `Debug` rendering: the library exposes
/// the method id but not the properties, and the dictionary size lives in them. A
/// rendering this cannot parse refuses the archive, and a test pins the format.
fn coder_properties(coder: &Coder) -> Option<Vec<u8>> {
    properties_in_rendering(&format!("{coder:?}"))
}

fn properties_in_rendering(rendered: &str) -> Option<Vec<u8>> {
    let (_, tail) = rendered.split_once("properties: [")?;
    let (list, _) = tail.split_once(']')?;
    list.split(',')
        .map(str::trim)
        .filter(|item| !item.is_empty())
        .map(|item| item.parse().ok())
        .collect()
}
