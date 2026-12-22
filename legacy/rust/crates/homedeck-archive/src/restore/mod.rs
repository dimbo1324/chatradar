//! Path-traversal-safe reading of bundles (invariant I7). [`extract_bundle`] is the
//! entry point for any container; the ZIP extractor and `restore_archive_set` (which
//! reads `ARCHIVE_SET_MANIFEST.json` and extracts every listed part) are ported from
//! legacy's bundled `restore_archives.py` script.

mod archive_set;
mod bundle;
mod extract;
mod limits;
mod members;
mod rar;
mod sevenz;
mod staging;

use std::fs::File;
use std::path::{Path, PathBuf};

use crate::error::{ArchiveError, Result};

pub use archive_set::{ARCHIVE_SET_MANIFEST_FILE_NAME, restore_archive_set};
pub use bundle::{
    extract_bundle, extract_bundle_with_limits, list_bundle_entries, read_bundle_entry_to_string,
};
pub use extract::{extract_zip_safely, extract_zip_with_limits};
pub use limits::ExtractLimits;

/// Validates `member_name` lexically and joins it onto `destination`.
///
/// The rule itself is [`homedeck_core::safe_join`]; this keeps the archive crate's own
/// name and error for it, because "unsafe archive member path" is what a caller here
/// needs to read.
pub fn safe_member_target(destination: &Path, member_name: &str) -> Result<PathBuf> {
    homedeck_core::safe_join(destination, Path::new(member_name)).map_err(|_| {
        ArchiveError::UnsafeMemberPath {
            member: member_name.to_string(),
        }
    })
}

/// Opens `archive_path` as a zip, mapping both failure modes to this crate's errors.
fn open_zip(archive_path: &Path) -> Result<zip::ZipArchive<File>> {
    let file = File::open(archive_path).map_err(|source| ArchiveError::Read {
        path: archive_path.to_path_buf(),
        source,
    })?;
    zip::ZipArchive::new(file).map_err(|source| ArchiveError::Zip {
        path: archive_path.to_path_buf(),
        source,
    })
}

/// The file members of a zip archive, by name.
///
/// Reading a produced bundle without unpacking it: the export deletes its staging folder
/// as soon as the archive is written, so the archive is the only copy left. Directory
/// entries are skipped — a caller wants the artifacts, not the shape of the tree.
pub fn list_zip_entries(archive_path: &Path) -> Result<Vec<String>> {
    let mut archive = open_zip(archive_path)?;

    let mut names = Vec::with_capacity(archive.len());
    for index in 0..archive.len() {
        let member = archive
            .by_index(index)
            .map_err(|source| ArchiveError::Zip {
                path: archive_path.to_path_buf(),
                source,
            })?;
        if member.is_file() {
            let name = member.name().map_err(|source| ArchiveError::Zip {
                path: archive_path.to_path_buf(),
                source,
            })?;
            names.push(name.to_string());
        }
    }
    Ok(names)
}

/// One member of a zip archive, as text.
///
/// Nothing is written to disk, so the path-traversal question [`safe_member_target`]
/// answers does not arise: a member is read into memory under the name the caller asked
/// for, and a name that is not in the archive is an error rather than a guess.
pub fn read_zip_entry_to_string(archive_path: &Path, entry: &str) -> Result<String> {
    let mut archive = open_zip(archive_path)?;
    let mut member = archive.by_name(entry).map_err(|source| ArchiveError::Zip {
        path: archive_path.to_path_buf(),
        source,
    })?;

    // Bounded for the same reason extraction is, and on the same terms: this reads into
    // memory, so an unbounded member is an out-of-memory abort rather than a full disk.
    let limits = ExtractLimits::default();
    let mut text = String::new();
    let read = std::io::Read::read_to_string(
        &mut std::io::Read::take(&mut member, limits.entry_allowance()),
        &mut text,
    )
    .map_err(|source| ArchiveError::Read {
        path: archive_path.to_path_buf(),
        source,
    })?;
    limits.check_entry_bytes(archive_path, u64::try_from(read).unwrap_or(u64::MAX))?;
    Ok(text)
}

#[cfg(test)]
mod ambiguous_member_names;
#[cfg(test)]
mod tests;
