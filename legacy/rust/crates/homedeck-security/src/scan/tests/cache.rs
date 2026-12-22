//! The per-file content cache.

use super::*;

#[test]
fn a_second_scan_is_served_from_the_cache() {
    let dir = tempfile::tempdir().unwrap();
    let files = many_files(dir.path());
    let cache = MemoryCache::default();

    let first = scan_with(
        dir.path(),
        &files,
        &ScanOptions {
            cache: Some(&cache),
            ..ScanOptions::default()
        },
    );
    let stored_after_first = cache.stores();
    assert!(stored_after_first > 0, "the first pass must fill the cache");

    let second = scan_with(
        dir.path(),
        &files,
        &ScanOptions {
            cache: Some(&cache),
            ..ScanOptions::default()
        },
    );

    assert_eq!(first, second, "a cached answer must equal a computed one");
    assert_eq!(
        cache.stores(),
        stored_after_first,
        "nothing new should have been scanned the second time"
    );
    assert!(cache.lookups() >= files.len());
}

/// The mistake a content-keyed cache invites: `.env` and a copy of it under another
/// name have the same bytes and different verdicts.
#[test]
fn the_sensitive_filename_verdict_is_never_served_from_content() {
    let dir = tempfile::tempdir().unwrap();
    let secret_line = "API_KEY=abcdef0123456789\n";
    let env = write_file(dir.path(), ".env", secret_line);
    let notes = write_file(dir.path(), "notes.txt", secret_line);
    let cache = MemoryCache::default();

    let options = ScanOptions {
        cache: Some(&cache),
        ..ScanOptions::default()
    };
    // `.env` first, so its entry is in the cache before `notes.txt` is looked at.
    let result = scan_with(dir.path(), &[env, notes], &options);

    let sensitive: Vec<&str> = result
        .findings
        .iter()
        .filter(|finding| finding.kind == FindingKind::SensitiveFile)
        .map(|finding| finding.file.as_str())
        .collect();
    assert_eq!(
        sensitive.len(),
        1,
        "notes.txt must not inherit .env's verdict: {sensitive:?}"
    );
    assert!(
        sensitive[0].ends_with(".env"),
        "the surviving sensitive-file finding should be .env's: {sensitive:?}"
    );
}

#[test]
fn a_cached_run_and_an_uncached_run_agree() {
    let dir = tempfile::tempdir().unwrap();
    let files = many_files(dir.path());
    let cache = MemoryCache::default();

    let uncached = scan_project(dir.path(), &files, None, &no_cancel()).unwrap();
    let cold = scan_with(
        dir.path(),
        &files,
        &ScanOptions {
            cache: Some(&cache),
            ..ScanOptions::default()
        },
    );
    let warm = scan_with(
        dir.path(),
        &files,
        &ScanOptions {
            cache: Some(&cache),
            ..ScanOptions::default()
        },
    );

    assert_eq!(uncached, cold);
    assert_eq!(uncached, warm);
}

/// Labels are numbered per run, so a message stored by an earlier one would carry a
/// number standing for a different value. The cache is skipped rather than risked.
#[test]
fn a_labelling_run_does_not_touch_the_cache() {
    let dir = tempfile::tempdir().unwrap();
    let files = many_files(dir.path());
    let cache = MemoryCache::default();
    let redactor = crate::Redactor::labelled();

    scan_with(
        dir.path(),
        &files,
        &ScanOptions {
            redactor: Some(&redactor),
            cache: Some(&cache),
            ..ScanOptions::default()
        },
    );

    assert_eq!(cache.lookups(), 0);
    assert_eq!(cache.stores(), 0);
}

/// An entry recorded with one option set must not answer a run with another, or the
/// switch would appear to do nothing.
#[test]
fn strict_mode_does_not_read_the_relaxed_run_s_entries() {
    let dir = tempfile::tempdir().unwrap();
    let files = vec![write_file(
        dir.path(),
        "docs.md",
        // A bare token, no keyword: `token = "..."` would be claimed by the keyword
        // cascade first (rule 1), and the provider rule would never be consulted.
        &format!("{PLACEHOLDER_TOKEN}\n"),
    )];
    let cache = MemoryCache::default();

    let relaxed = scan_with(
        dir.path(),
        &files,
        &ScanOptions {
            cache: Some(&cache),
            ..ScanOptions::default()
        },
    );
    let strict = scan_with(
        dir.path(),
        &files,
        &ScanOptions {
            cache: Some(&cache),
            strict_token_checksums: true,
            ..ScanOptions::default()
        },
    );

    let severity_of = |result: &ScanResult| {
        result
            .findings
            .iter()
            .find(|finding| finding.rule == "github-token")
            .map(|finding| finding.severity.clone())
            .unwrap()
    };
    assert_eq!(severity_of(&relaxed), "critical");
    assert_eq!(severity_of(&strict), "medium");
}

#[test]
fn result_from_findings_recounts_by_kind() {
    let dir = tempfile::tempdir().unwrap();
    let files = many_files(dir.path());
    let result = scan_project(dir.path(), &files, None, &no_cancel()).unwrap();

    let rebuilt = result_from_findings(result.findings.clone());
    assert_eq!(rebuilt.summary, result.summary);
    assert_eq!(rebuilt.findings, result.findings);

    let empty = result_from_findings(Vec::new());
    assert_eq!(empty.summary, ScanSummary::default());
}
