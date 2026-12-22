//! Extraction of a validated `.7z`/`.rar` member list: written into a fresh directory,
//! checked again there, and only then moved into the destination. A refused or
//! cancelled archive leaves the destination as it was.

use std::fs;
use std::io::{ErrorKind, Read, Write};
use std::path::Path;

use homedeck_core::CancellationToken;

use crate::error::{ArchiveError, Result};

use super::limits::ExtractBudget;
use super::members::{Member, MemberKind, ValidatedMembers};

const COPY_CHUNK_BYTES: usize = 64 * 1024;
const STAGING_PREFIX: &str = ".homedeck-extract-";

/// Whether a walk should go on to the next member.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(super) enum Flow {
    Continue,
    Stop,
}

/// What is done with one file member's content, identified by its index.
pub(super) type Visit<'a> = dyn FnMut(usize, &mut dyn Read) -> Result<Flow> + 'a;

/// A container opened for reading, its members already validated.
pub(super) trait MemberSource {
    fn members(&self) -> &ValidatedMembers;

    /// Calls `visit` for every file member -- or, with `only`, for that one -- passing
    /// its index into [`Self::members`] and a reader over its content.
    fn walk(
        &mut self,
        only: Option<usize>,
        cancel: &CancellationToken,
        visit: &mut Visit<'_>,
    ) -> Result<()>;
}

/// Writes every member of `source` into `destination`, returning the number of files.
pub(super) fn extract(
    archive: &Path,
    source: &mut dyn MemberSource,
    destination: &Path,
    budget: &mut ExtractBudget,
    cancel: &CancellationToken,
) -> Result<u64> {
    let members = source.members().as_slice().to_vec();
    budget.take_entries(archive, members.len())?;

    let parent = match destination.parent() {
        Some(parent) if !parent.as_os_str().is_empty() => parent,
        _ => Path::new("."),
    };
    fs::create_dir_all(parent).map_err(|error| write_error(parent, error))?;
    let staging = tempfile::Builder::new()
        .prefix(STAGING_PREFIX)
        .tempdir_in(parent)
        .map_err(|error| write_error(parent, error))?;

    for member in &members {
        if member.kind == MemberKind::Directory {
            let target = ValidatedMembers::target(staging.path(), member)?;
            fs::create_dir_all(&target).map_err(|error| write_error(&target, error))?;
        }
    }

    let mut written = vec![false; members.len()];
    source.walk(None, cancel, &mut |index, content| {
        let member = members
            .get(index)
            .filter(|member| member.kind == MemberKind::File)
            .ok_or_else(|| unreadable(archive, "the archive yielded an unlisted member"))?;
        if std::mem::replace(&mut written[index], true) {
            return Err(unreadable(archive, "the archive yielded a member twice"));
        }
        write_member(archive, staging.path(), member, content, budget, cancel)?;
        Ok(Flow::Continue)
    })?;
    if cancel.is_cancelled() {
        return Err(ArchiveError::Cancelled);
    }

    verify(archive, staging.path(), &members, &written)?;
    publish(staging.path(), destination)?;
    Ok(written.iter().filter(|done| **done).count() as u64)
}

fn write_member(
    archive: &Path,
    staging: &Path,
    member: &Member,
    content: &mut dyn Read,
    budget: &mut ExtractBudget,
    cancel: &CancellationToken,
) -> Result<()> {
    let target = ValidatedMembers::target(staging, member)?;
    if let Some(parent) = target.parent() {
        fs::create_dir_all(parent).map_err(|error| write_error(parent, error))?;
    }
    // `create_new`: a second member resolving to the same file is a failure, whatever
    // the file system's own idea of "the same" is.
    let mut output = fs::File::create_new(&target).map_err(|error| write_error(&target, error))?;
    let mut buffer = vec![0u8; COPY_CHUNK_BYTES];
    let mut total = 0u64;
    loop {
        if cancel.is_cancelled() {
            return Err(ArchiveError::Cancelled);
        }
        let read = match content.read(&mut buffer) {
            Ok(0) => break,
            Ok(read) => read,
            Err(_) if cancel.is_cancelled() => return Err(ArchiveError::Cancelled),
            Err(error) => return Err(unreadable(archive, &error.to_string())),
        };
        total = total.saturating_add(read as u64);
        budget.limits.check_entry_bytes(archive, total)?;
        budget.take_bytes(archive, read as u64)?;
        output
            .write_all(&buffer[..read])
            .map_err(|error| write_error(&target, error))?;
    }
    if total != member.size {
        return Err(unreadable(
            archive,
            &format!(
                "{} holds {total} bytes where the archive declares {}",
                member.name, member.size
            ),
        ));
    }
    drop(output);
    crate::unix_mode::apply_extracted(&target, member.unix_mode);
    Ok(())
}

/// The second look: what is on disk is exactly the listed members, all of them ordinary
/// files and folders of the declared sizes.
fn verify(archive: &Path, staging: &Path, members: &[Member], written: &[bool]) -> Result<()> {
    let mut expected_files = 0usize;
    for (member, done) in members.iter().zip(written) {
        if member.kind != MemberKind::File {
            continue;
        }
        expected_files += 1;
        let target = ValidatedMembers::target(staging, member)?;
        let intact = *done
            && fs::symlink_metadata(&target)
                .is_ok_and(|meta| meta.is_file() && meta.len() == member.size);
        if !intact {
            return Err(unreadable(
                archive,
                &format!("{} was not extracted intact", member.name),
            ));
        }
    }
    let mut found_files = 0usize;
    for entry in walkdir::WalkDir::new(staging).follow_links(false) {
        let entry = entry.map_err(|source| ArchiveError::Walk {
            path: staging.to_path_buf(),
            source,
        })?;
        let kind = entry.file_type();
        if kind.is_file() {
            found_files += 1;
        } else if !kind.is_dir() {
            return Err(unreadable(
                archive,
                "extraction produced something that is neither a file nor a folder",
            ));
        }
    }
    if found_files != expected_files {
        return Err(unreadable(
            archive,
            "extraction produced files the archive does not list",
        ));
    }
    Ok(())
}

/// Moves the verified tree into place, merging over an earlier extraction of the same
/// bundle the way re-extracting a ZIP does.
fn publish(staging: &Path, destination: &Path) -> Result<()> {
    // File by file rather than renaming the staging folder itself, which is private to
    // its owner on Unix and would hand that mode to the destination.
    ensure_real_directory(destination)?;
    for entry in walkdir::WalkDir::new(staging)
        .follow_links(false)
        .min_depth(1)
        .sort_by_file_name()
    {
        let entry = entry.map_err(|source| ArchiveError::Walk {
            path: staging.to_path_buf(),
            source,
        })?;
        let Ok(relative) = entry.path().strip_prefix(staging) else {
            continue;
        };
        let target = destination.join(relative);
        if entry.file_type().is_dir() {
            ensure_real_directory(&target)?;
        } else {
            fs::rename(entry.path(), &target).map_err(|error| write_error(&target, error))?;
        }
    }
    Ok(())
}

/// A link standing where a folder should be would redirect everything beneath it.
fn ensure_real_directory(path: &Path) -> Result<()> {
    match fs::symlink_metadata(path) {
        Ok(meta) if meta.is_dir() => Ok(()),
        Ok(_) => Err(write_error(
            path,
            std::io::Error::new(
                ErrorKind::AlreadyExists,
                "something other than a folder is already there",
            ),
        )),
        Err(_) => fs::create_dir_all(path).map_err(|error| write_error(path, error)),
    }
}

fn write_error(path: &Path, source: std::io::Error) -> ArchiveError {
    ArchiveError::Write {
        path: path.to_path_buf(),
        source,
    }
}

pub(super) fn unreadable(archive: &Path, reason: &str) -> ArchiveError {
    ArchiveError::Unreadable {
        archive: archive.to_path_buf(),
        reason: reason.to_string(),
    }
}

#[cfg(test)]
mod tests;
