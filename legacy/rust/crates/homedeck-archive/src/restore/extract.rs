use std::path::Path;

use homedeck_core::CancellationToken;

use super::limits::{ExtractBudget, ExtractLimits};
use super::{open_zip, safe_member_target};
use crate::error::{ArchiveError, Result};

/// [`extract_zip_safely`] with a caller-chosen budget.
pub fn extract_zip_with_limits(
    archive_path: &Path,
    destination: &Path,
    limits: ExtractLimits,
) -> Result<u64> {
    extract_zip_inner(
        archive_path,
        destination,
        &mut limits.budget(),
        &CancellationToken::new(),
    )
}

/// Extracts every entry of `archive_path` into `destination`, streaming file contents
/// rather than loading whole files into memory. Every entry is checked by **both**
/// `ZipFile::enclosed_name()` (the `zip` crate's own path-safety accessor) and the
/// independent lexical `safe_member_target` check; if either rejects an entry, the
/// whole extraction aborts immediately with an error — fail-closed, matching legacy's
/// abort-on-first-bad-entry behavior rather than skip-and-continue. A legitimate entry
/// written earlier in the same archive, before the bad one, stays on disk: this is the
/// honest, ported partial-write-before-abort behavior, not a gap.
pub fn extract_zip_safely(archive_path: &Path, destination: &Path) -> Result<u64> {
    extract_zip_inner(
        archive_path,
        destination,
        &mut ExtractLimits::default().budget(),
        &CancellationToken::new(),
    )
}

pub(super) fn extract_zip_inner(
    archive_path: &Path,
    destination: &Path,
    budget: &mut ExtractBudget,
    cancel: &CancellationToken,
) -> Result<u64> {
    let mut archive = open_zip(archive_path)?;
    std::fs::create_dir_all(destination).map_err(|source| ArchiveError::Write {
        path: destination.to_path_buf(),
        source,
    })?;

    budget.take_entries(archive_path, archive.len())?;

    let limits = budget.limits;
    let mut extracted = 0u64;
    for index in 0..archive.len() {
        if cancel.is_cancelled() {
            return Err(ArchiveError::Cancelled);
        }
        let mut zip_entry = archive
            .by_index(index)
            .map_err(|source| ArchiveError::Zip {
                path: archive_path.to_path_buf(),
                source,
            })?;
        let member_name = zip_entry
            .name()
            .map_err(|source| ArchiveError::Zip {
                path: archive_path.to_path_buf(),
                source,
            })?
            .to_string();
        // Read before the entry is consumed by the copy below. Masked and applied by
        // `crate::unix_mode::apply_extracted`, which is where the reasoning lives: this
        // value comes out of an archive and is untrusted like every other field in one.
        let member_mode = zip_entry.unix_mode();

        limits.check_depth(archive_path, &member_name)?;

        let enclosed_name = zip_entry.enclosed_name();
        let safe_target = safe_member_target(destination, &member_name);
        let target = match (enclosed_name, safe_target) {
            (Some(_), Ok(target)) => target,
            _ => {
                return Err(ArchiveError::UnsafeMemberPath {
                    member: member_name,
                });
            }
        };

        if zip_entry.is_dir() {
            std::fs::create_dir_all(&target).map_err(|source| ArchiveError::Write {
                path: target.clone(),
                source,
            })?;
            continue;
        }
        if let Some(parent) = target.parent() {
            std::fs::create_dir_all(parent).map_err(|source| ArchiveError::Write {
                path: parent.to_path_buf(),
                source,
            })?;
        }
        // The header's own claim, used only to refuse early. It is written by whoever
        // built the archive, so it is never the check that matters.
        limits.check_entry_bytes(archive_path, zip_entry.size())?;

        let mut output = std::fs::File::create(&target).map_err(|source| ArchiveError::Write {
            path: target.clone(),
            source,
        })?;
        let written = std::io::copy(
            &mut std::io::Read::take(&mut zip_entry, limits.entry_allowance()),
            &mut output,
        )
        .map_err(|source| ArchiveError::Write {
            path: target.clone(),
            source,
        })?;
        limits.check_entry_bytes(archive_path, written)?;
        // After the bytes, and after the handle is done with: a mode set before writing
        // would be undone by nothing, but a read-only mode set first would stop the write.
        drop(output);
        crate::unix_mode::apply_extracted(&target, member_mode);

        budget.take_bytes(archive_path, written)?;
        extracted = extracted.saturating_add(1);
    }

    Ok(extracted)
}
