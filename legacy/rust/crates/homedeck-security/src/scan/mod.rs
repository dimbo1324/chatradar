//! The heuristic scanner — "Enhanced Security Scan v3" — ported from legacy
//! `reports/insights/security.py`, plus provider signatures and entropy (BLUEPRINT
//! §B.1). [`scan_project`] takes a **caller-supplied list of files**; it never walks
//! the filesystem itself (that is `homedeck-scanner`'s job, S2; combining the two is
//! S9's). Reading individual file contents from disk is not "walking" and stays in
//! scope here.

mod paths;
pub mod write;

use std::path::{Path, PathBuf};

use homedeck_core::CancellationToken;
use rayon::prelude::*;

use crate::error::{Result, SecurityError};
use crate::patterns::{confidence_rank, risky_code};

mod detect;
mod records;
mod types;

pub use types::{Finding, FindingKind, ScanOptions, ScanResult, ScanSummary, result_from_findings};

use records::{
    FileRecord, FileScanRecords, PartialScanRecord, RiskyRecord, SecretRecord, scan_one_file,
};

/// Scans a caller-supplied list of files (relative to `root`) for sensitive filenames,
/// secret-like lines (keyword cascade + provider signatures + entropy), and risky code
/// patterns. `max_bytes_per_file`, when set, skips reading files above that size —
/// their filename is still checked for sensitivity.
///
/// `cancel` is checked once per file (`.ai/project/12-domain-rules.md` requires
/// checking cancellation *inside* the loop, not only between pipeline steps; per-file
/// is this loop's natural granularity, matching `homedeck-scanner::walk_project`'s
/// per-entry checks from S2).
///
/// ## Why the parallelism cannot change a single byte of the output
///
/// Files are scanned in parallel, but their records are collected **in input order**
/// (`par_iter` is indexed, so `collect` restores the order) and only then flattened.
/// That matters because the three sorts below are stable and their keys are not unique:
/// two secret hits on the same file and line with the same confidence, or two paths
/// differing only in case, tie — and a tie is resolved by insertion order. Producing the
/// records in a different order would silently reorder findings in
/// `06_security_scan.json`, SARIF and the golden references (invariant I5).
///
/// Errors are selected the same way: the per-file results are collected as
/// `Vec<Result<_>>` and the **first** error in input order is returned, rather than
/// whichever thread happened to fail first.
pub fn scan_project(
    root: &Path,
    relative_files: &[PathBuf],
    max_bytes_per_file: Option<u64>,
    cancel: &CancellationToken,
) -> Result<ScanResult> {
    scan_project_with_options(
        root,
        relative_files,
        max_bytes_per_file,
        cancel,
        &ScanOptions::default(),
    )
}

/// [`scan_project`] with the knobs in [`ScanOptions`]. The four-argument form is kept as
/// the name every caller already uses, and is exactly this function with defaults.
pub fn scan_project_with_options(
    root: &Path,
    relative_files: &[PathBuf],
    max_bytes_per_file: Option<u64>,
    cancel: &CancellationToken,
    options: &ScanOptions<'_>,
) -> Result<ScanResult> {
    let per_file: Vec<Result<FileScanRecords>> = relative_files
        .par_iter()
        .map(|relative| {
            if cancel.is_cancelled() {
                return Err(SecurityError::Cancelled);
            }
            scan_one_file(root, relative, max_bytes_per_file, options)
        })
        .collect();

    let mut files: Vec<FileRecord> = Vec::new();
    let mut secrets: Vec<SecretRecord> = Vec::new();
    let mut risky: Vec<RiskyRecord> = Vec::new();
    let mut partial_scans: Vec<PartialScanRecord> = Vec::new();
    for record in per_file {
        let record = record?;
        files.extend(record.files);
        secrets.extend(record.secrets);
        risky.extend(record.risky);
        partial_scans.extend(record.partial_scans);
    }

    // `_cached`: computes each key once per element rather than on every comparison —
    // for 50,000 files, `sort_by`'s comparator shape here was on the order of 1.5
    // million throwaway `String`s (audit 2026-09-07, P-9/Q-9). `sort_by_cached_key` is
    // documented as stable, the same as `sort_by` was, so this does not disturb the
    // insertion-order tie-break this module's own doc comment above already commits to
    // (invariant I5) — restated here because that is exactly the property a reader
    // would otherwise have to re-derive on seeing a sort method change.
    partial_scans.sort_by_cached_key(|record| record.display.to_lowercase());

    files.sort_by_cached_key(|record| {
        (
            confidence_rank(record.severity),
            record.display.to_lowercase(),
        )
    });
    secrets.sort_by_cached_key(|record| {
        (
            confidence_rank(&record.confidence),
            record.display.to_lowercase(),
            record.line_number,
        )
    });
    risky.sort_by_cached_key(|record| {
        (
            confidence_rank(&record.severity),
            record.display.to_lowercase(),
            record.line_number,
        )
    });

    let mut findings =
        Vec::with_capacity(files.len() + secrets.len() + risky.len() + partial_scans.len());
    for file in &files {
        findings.push(Finding {
            kind: FindingKind::SensitiveFile,
            severity: file.severity.to_string(),
            confidence: "high".to_string(),
            file: file.display.clone(),
            line: None,
            rule: "sensitive_filename".to_string(),
            message: "Sensitive-looking filename or suffix.".to_string(),
        });
    }
    for secret in &secrets {
        findings.push(Finding {
            kind: FindingKind::PotentialSecret,
            severity: secret.confidence.clone(),
            confidence: secret.confidence.clone(),
            file: secret.display.clone(),
            line: Some(secret.line_number),
            rule: secret.rule.clone(),
            message: secret.message.clone(),
        });
    }
    for hit in &risky {
        findings.push(Finding {
            kind: FindingKind::RiskyCode,
            severity: hit.severity.clone(),
            confidence: risky_code::RISKY_CODE_FINDING_CONFIDENCE.to_string(),
            file: hit.display.clone(),
            line: Some(hit.line_number),
            rule: hit.rule.clone(),
            message: hit.explanation.clone(),
        });
    }
    // "medium", not "critical"/"high" like a confirmed secret: this is a gap in scan
    // coverage, not a finding of one. It still belongs in `findings` (and so under
    // `--fail-on medium`) rather than only a log line, because the whole point is that a
    // secret could be sitting past the ceiling undetected (audit 2026-09-07, P-2/Q-3).
    for partial in &partial_scans {
        findings.push(Finding {
            kind: FindingKind::PartialScan,
            severity: "medium".to_string(),
            confidence: "high".to_string(),
            file: partial.display.clone(),
            line: None,
            rule: "partial_scan_size_ceiling".to_string(),
            message: format!(
                "File is {} bytes; only the first {} were scanned for secrets. A secret \
                 past that point would not be detected.",
                partial.total_bytes, partial.bytes_scanned
            ),
        });
    }

    let summary = ScanSummary {
        sensitive_files: files.len(),
        potential_secrets: secrets.len(),
        risky_code: risky.len(),
        partial_scans: partial_scans.len(),
        total_findings: findings.len(),
    };

    Ok(ScanResult { summary, findings })
}

#[cfg(test)]
mod tests;
