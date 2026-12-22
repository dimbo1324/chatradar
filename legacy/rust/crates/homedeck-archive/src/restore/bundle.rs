//! The one way a bundle is read, whatever container it is: a ZIP, a `.7z`, a `.rar`,
//! or a split-set folder of any of them. The container follows the file extension, and
//! anything unrecognised is read as ZIP.

use std::io::Read;
use std::path::Path;

use homedeck_core::CancellationToken;

use crate::error::{ArchiveError, Result};
use crate::format::ArchiveFormat;

use super::archive_set::restore_archive_set_with_limits;
use super::extract::extract_zip_inner;
use super::limits::{ExtractBudget, ExtractLimits};
use super::members::MemberKind;
use super::rar::RarSource;
use super::sevenz::SevenZipSource;
use super::staging::{self, Flow, MemberSource, unreadable};
use super::{list_zip_entries, read_zip_entry_to_string};

/// Extracts a bundle into `destination` and returns the number of files written. Every
/// member's target is validated before it is written (invariant I7), and
/// [`ExtractLimits::default`] bounds what the bundle may expand into.
///
/// A `.7z` or `.rar` that is refused, or a cancelled run, leaves `destination`
/// untouched. A ZIP keeps its ported behaviour: members written before a bad one stay.
pub fn extract_bundle(
    bundle: &Path,
    destination: &Path,
    cancel: &CancellationToken,
) -> Result<u64> {
    extract_bundle_with_limits(bundle, destination, ExtractLimits::default(), cancel)
}

/// [`extract_bundle`] with a caller-chosen budget.
pub fn extract_bundle_with_limits(
    bundle: &Path,
    destination: &Path,
    limits: ExtractLimits,
    cancel: &CancellationToken,
) -> Result<u64> {
    if bundle.is_dir() {
        return restore_archive_set_with_limits(bundle, destination, limits, cancel);
    }
    extract_one(bundle, destination, &mut limits.budget(), cancel)
}

/// One archive file, charged against a budget that may span several.
pub(super) fn extract_one(
    archive: &Path,
    destination: &Path,
    budget: &mut ExtractBudget,
    cancel: &CancellationToken,
) -> Result<u64> {
    match open_source(archive, budget.limits, cancel)? {
        Some(mut source) => staging::extract(archive, source.as_mut(), destination, budget, cancel),
        None => extract_zip_inner(archive, destination, budget, cancel),
    }
}

/// `None` for ZIP, which has its own extractor.
fn open_source(
    archive: &Path,
    limits: ExtractLimits,
    cancel: &CancellationToken,
) -> Result<Option<Box<dyn MemberSource>>> {
    if cancel.is_cancelled() {
        return Err(ArchiveError::Cancelled);
    }
    Ok(match ArchiveFormat::from_path(archive) {
        Some(ArchiveFormat::SevenZip) => Some(Box::new(SevenZipSource::open(archive, limits)?)),
        Some(ArchiveFormat::Rar) => Some(Box::new(RarSource::open(archive, limits, cancel)?)),
        Some(ArchiveFormat::Zip) | None => None,
    })
}

/// The file members of a bundle archive, `/`-separated. Folder entries are left out.
pub fn list_bundle_entries(archive: &Path, cancel: &CancellationToken) -> Result<Vec<String>> {
    let Some(source) = open_source(archive, ExtractLimits::default(), cancel)? else {
        return list_zip_entries(archive);
    };
    Ok(source
        .members()
        .as_slice()
        .iter()
        .filter(|member| member.kind == MemberKind::File)
        .map(|member| member.name.clone())
        .collect())
}

/// One member of a bundle archive as text, read into memory without writing anything,
/// and bounded by [`ExtractLimits::default`]'s per-member ceiling.
pub fn read_bundle_entry_to_string(
    archive: &Path,
    entry: &str,
    cancel: &CancellationToken,
) -> Result<String> {
    let limits = ExtractLimits::default();
    let Some(mut source) = open_source(archive, limits, cancel)? else {
        return read_zip_entry_to_string(archive, entry);
    };
    let index = source
        .members()
        .as_slice()
        .iter()
        .position(|member| member.kind == MemberKind::File && member.name == entry)
        .ok_or_else(|| unreadable(archive, &format!("it has no member named {entry}")))?;

    let mut text = None;
    source.walk(Some(index), cancel, &mut |_, content| {
        let mut buffer = String::new();
        content
            .take(limits.entry_allowance())
            .read_to_string(&mut buffer)
            .map_err(|error| unreadable(archive, &error.to_string()))?;
        limits.check_entry_bytes(archive, buffer.len() as u64)?;
        text = Some(buffer);
        Ok(Flow::Stop)
    })?;
    text.ok_or_else(|| unreadable(archive, &format!("{entry} could not be read")))
}
