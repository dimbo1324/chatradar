//! Reading a `.rar` bundle. Decompression is RARLAB's (see `crate::rar`); everything
//! else is not delegated to it: the headers are parsed and judged first, the tool is
//! only ever asked to print, and every file is created by this crate from that output.

mod headers;
mod process;
#[cfg(test)]
mod tests;

use std::io::Read;
use std::path::{Path, PathBuf};

use homedeck_core::CancellationToken;

use crate::error::{ArchiveError, Result};

use super::limits::ExtractLimits;
use super::members::{MemberKind, ValidatedMembers};
use super::staging::{Flow, MemberSource, Visit, unreadable};
use headers::RarEntry;
use process::ToolOutput;

/// `lb`: bare names. `-cfg-` ignores the user's configuration and `RARINISWITCHES`;
/// `-p-` refuses to ask for a password.
#[cfg(windows)]
const LIST_SWITCHES: &[&str] = &["lb", "-cfg-", "-p-", "-scfr"];
#[cfg(not(windows))]
const LIST_SWITCHES: &[&str] = &["lb", "-cfg-", "-p-"];
/// `p -inul`: the files' content, one after another, and nothing else.
const PRINT_SWITCHES: &[&str] = &["p", "-inul", "-cfg-", "-p-"];

const MAX_LISTING_BYTES: u64 = 64 * 1024 * 1024;
const DRAIN_CHUNK_BYTES: usize = 64 * 1024;

pub(super) struct RarSource {
    path: PathBuf,
    tool: PathBuf,
    entries: Vec<RarEntry>,
    members: ValidatedMembers,
}

impl RarSource {
    pub(super) fn open(
        path: &Path,
        limits: ExtractLimits,
        cancel: &CancellationToken,
    ) -> Result<Self> {
        let entries = headers::read_entries(path, limits)?;
        let listed = entries.iter().map(|entry| entry.member.clone()).collect();
        let members = ValidatedMembers::check(path, listed, limits)?;
        let tool = crate::rar::locate_reader_tool().ok_or(ArchiveError::RarToolMissing)?;
        // The tool is handed an absolute path so its working directory cannot matter.
        let path = std::path::absolute(path).map_err(|source| ArchiveError::Read {
            path: path.to_path_buf(),
            source,
        })?;
        let source = Self {
            path,
            tool,
            entries,
            members,
        };
        source.confirm_listing(cancel)?;
        Ok(source)
    }

    /// The tool must see exactly the members the headers declare. A difference would
    /// mean the bytes it prints belong to something other than what was checked.
    fn confirm_listing(&self, cancel: &CancellationToken) -> Result<()> {
        let mut output = ToolOutput::spawn(&self.tool, LIST_SWITCHES, &self.path, cancel)?;
        let mut listing = Vec::new();
        let read = (&mut output)
            .take(MAX_LISTING_BYTES)
            .read_to_end(&mut listing);
        if cancel.is_cancelled() {
            return Err(ArchiveError::Cancelled);
        }
        read.map_err(|error| unreadable(&self.path, &error.to_string()))?;
        output.finish()?;

        let listing = String::from_utf8_lossy(&listing);
        let mut printed: Vec<String> = listing
            .lines()
            .filter(|line| !line.is_empty())
            .map(|line| {
                if cfg!(windows) {
                    line.replace('\\', "/")
                } else {
                    line.to_string()
                }
            })
            .collect();
        let mut declared: Vec<&str> = self
            .members
            .as_slice()
            .iter()
            .map(|member| member.name.as_str())
            .collect();
        printed.sort_unstable();
        declared.sort_unstable();
        if printed != declared {
            return Err(unreadable(
                &self.path,
                "the RAR tool lists different members than the archive's headers",
            ));
        }
        Ok(())
    }

    /// Passes one file's bytes to `visit`, consumes the rest of them, and checks the
    /// length and checksum the headers promised.
    fn visit_entry(
        &self,
        index: usize,
        output: &mut ToolOutput,
        wanted: bool,
        cancel: &CancellationToken,
        visit: &mut Visit<'_>,
    ) -> Result<Flow> {
        let size = self.members.as_slice()[index].size;
        let mut content = Checksummed {
            inner: output.take(size),
            hasher: crc32fast::Hasher::new(),
            count: 0,
        };
        let flow = if wanted {
            visit(index, &mut content)?
        } else {
            Flow::Continue
        };
        content.drain(&self.path, cancel)?;
        let (count, checksum) = (content.count, content.hasher.finalize());

        if cancel.is_cancelled() {
            return Err(ArchiveError::Cancelled);
        }
        if count < size {
            // The tool stopped early; its own explanation is the useful one.
            output.finish()?;
            return Err(unreadable(&self.path, "the RAR tool stopped early"));
        }
        if self.entries[index]
            .crc32
            .is_some_and(|expected| expected != checksum)
        {
            return Err(unreadable(&self.path, "a file fails its checksum"));
        }
        Ok(flow)
    }
}

impl MemberSource for RarSource {
    fn members(&self) -> &ValidatedMembers {
        &self.members
    }

    fn walk(
        &mut self,
        only: Option<usize>,
        cancel: &CancellationToken,
        visit: &mut Visit<'_>,
    ) -> Result<()> {
        let mut output = ToolOutput::spawn(&self.tool, PRINT_SWITCHES, &self.path, cancel)?;
        for (index, member) in self.members.as_slice().iter().enumerate() {
            if cancel.is_cancelled() {
                return Err(ArchiveError::Cancelled);
            }
            if member.kind != MemberKind::File {
                continue;
            }
            let wanted = only.is_none_or(|only| only == index);
            if self.visit_entry(index, &mut output, wanted, cancel, visit)? == Flow::Stop {
                return Ok(());
            }
        }
        output.finish()
    }
}

struct Checksummed<R> {
    inner: R,
    hasher: crc32fast::Hasher,
    count: u64,
}

impl<R: Read> Checksummed<R> {
    fn drain(&mut self, archive: &Path, cancel: &CancellationToken) -> Result<()> {
        let mut buffer = vec![0u8; DRAIN_CHUNK_BYTES];
        loop {
            if cancel.is_cancelled() {
                return Err(ArchiveError::Cancelled);
            }
            match self.read(&mut buffer) {
                Ok(0) => return Ok(()),
                Ok(_) => {}
                Err(error) => return Err(unreadable(archive, &error.to_string())),
            }
        }
    }
}

impl<R: Read> Read for Checksummed<R> {
    fn read(&mut self, buffer: &mut [u8]) -> std::io::Result<usize> {
        let read = self.inner.read(buffer)?;
        self.hasher.update(&buffer[..read]);
        self.count += read as u64;
        Ok(read)
    }
}
