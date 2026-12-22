use std::path::Path;

use homedeck_core::CancellationToken;
use serde::Deserialize;

use super::bundle::extract_one;
use super::limits::ExtractLimits;
use super::safe_member_target;
use crate::error::{ArchiveError, Result};

/// The manifest a split bundle carries beside its parts; its presence is what tells an
/// archive-set directory apart from an extracted bundle.
pub const ARCHIVE_SET_MANIFEST_FILE_NAME: &str = "ARCHIVE_SET_MANIFEST.json";

#[derive(Deserialize)]
struct ArchiveSetManifest {
    archives: Vec<String>,
}

/// How many parts one split bundle may claim to have.
///
/// The parts are listed in a manifest written by whoever produced the bundle, so the
/// count is their number, not ours. A real split set is tens of parts: `build_final_archives`
/// splits at a configured part size, and 4096 parts of even the smallest sensible size
/// is far beyond any bundle a person actually hands over. The cap exists so a manifest
/// cannot make this function open an unbounded number of files before the byte budget
/// has anything to say.
pub(super) const MAX_ARCHIVE_SET_PARTS: usize = 4096;

/// Reads `ARCHIVE_SET_MANIFEST.json` inside `archive_set_dir` and extracts every listed
/// part (in manifest order) into `destination`, returning the total file count across
/// all parts.
///
/// ## The manifest is untrusted input
///
/// Every caller of this function — `homedeck verify`, `handoff`, and the desktop's
/// bundle viewer — is looking at a bundle that arrived from somewhere else. The names in
/// `archives` are therefore strings from a stranger, and `Path::join` with an absolute
/// path discards the base entirely, so each name goes through [`safe_member_target`] —
/// the same lexical check applied to the names of members *inside* an archive.
///
/// The extraction budget spans the whole set rather than restarting per part; see
/// [`ExtractBudget`].
pub fn restore_archive_set(archive_set_dir: &Path, destination: &Path) -> Result<u64> {
    restore_archive_set_with_limits(
        archive_set_dir,
        destination,
        ExtractLimits::default(),
        &CancellationToken::new(),
    )
}

/// [`restore_archive_set`] with a caller-chosen budget and token, reached from outside
/// this module through [`super::extract_bundle_with_limits`].
pub(super) fn restore_archive_set_with_limits(
    archive_set_dir: &Path,
    destination: &Path,
    limits: ExtractLimits,
    cancel: &CancellationToken,
) -> Result<u64> {
    let manifest_path = archive_set_dir.join(ARCHIVE_SET_MANIFEST_FILE_NAME);
    let manifest_bytes = std::fs::read(&manifest_path).map_err(|source| ArchiveError::Read {
        path: manifest_path.clone(),
        source,
    })?;
    let manifest: ArchiveSetManifest = serde_json::from_slice(&manifest_bytes)?;

    if manifest.archives.len() > MAX_ARCHIVE_SET_PARTS {
        return Err(ExtractLimits::exceeded(
            &manifest_path,
            "archive-set-parts",
            MAX_ARCHIVE_SET_PARTS.to_string(),
        ));
    }

    let mut budget = limits.budget();
    let mut total = 0u64;
    for archive_name in &manifest.archives {
        // Resolved against the set directory the caller named, never against whatever
        // the manifest would like the base to be.
        let archive_path = safe_member_target(archive_set_dir, archive_name)?;
        total = total.saturating_add(extract_one(
            &archive_path,
            destination,
            &mut budget,
            cancel,
        )?);
    }
    Ok(total)
}
