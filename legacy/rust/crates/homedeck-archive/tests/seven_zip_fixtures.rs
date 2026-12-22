//! Archives written by 7-Zip itself, not by this crate's writer: `restore` must read what
//! the real tool produces, not only what `sevenz-rust2` wrote.
//!
//! Fixtures in `tests/fixtures/7zip/` were made on 2026-11-29 with 7-Zip 25.01 (x64,
//! Debian 13 package `7zip`, binary `7z`) inside `debian:13-slim`, with
//! `-t7z -ms=on -mx=5`, from these trees (names are what the tests assert):
//!
//! - `solid.7z`: `7z a solid.7z a.txt b.rs c.md` — one solid block, three files.
//! - `solid_folders.7z`: `7z a solid_folders.7z docs src` — folder entries (`docs`,
//!   `docs/guide`, `src`) listed beside the files of one solid block.
//! - `empty_and_nested.7z`: `7z a empty_and_nested.7z a empty_dir zero.bin` — an empty
//!   file in a nested directory, an empty top-level file, an empty directory.

use std::fs;
use std::path::{Path, PathBuf};

use homedeck_archive::{
    ExtractLimits, extract_bundle, extract_bundle_with_limits, list_bundle_entries,
};
use homedeck_core::CancellationToken;

fn fixture(name: &str) -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("tests/fixtures/7zip")
        .join(name)
}

fn extract_to(name: &str) -> (tempfile::TempDir, PathBuf, u64) {
    let dir = tempfile::tempdir().unwrap();
    let destination = dir.path().join("out");
    let count = extract_bundle(&fixture(name), &destination, &CancellationToken::new())
        .unwrap_or_else(|error| panic!("{name}: {error:?}"));
    (dir, destination, count)
}

#[test]
fn a_solid_archive_made_by_7zip_restores_every_file() {
    let (_dir, out, count) = extract_to("solid.7z");
    assert_eq!(count, 3);
    assert_eq!(
        fs::read_to_string(out.join("a.txt")).unwrap(),
        "alpha file\n"
    );
    assert_eq!(
        fs::read_to_string(out.join("b.rs")).unwrap(),
        "fn main() {}\n"
    );
    assert_eq!(
        fs::read_to_string(out.join("c.md")).unwrap(),
        "second line of text\nthird line\n"
    );
    let mut names = list_bundle_entries(&fixture("solid.7z"), &CancellationToken::new()).unwrap();
    names.sort();
    assert_eq!(names, ["a.txt", "b.rs", "c.md"]);
}

#[test]
fn folder_entries_inside_a_solid_block_are_accepted() {
    let (_dir, out, _) = extract_to("solid_folders.7z");
    assert_eq!(
        fs::read_to_string(out.join("docs/readme.md")).unwrap(),
        "readme\n"
    );
    assert_eq!(
        fs::read_to_string(out.join("docs/guide/intro.md")).unwrap(),
        "guide\n"
    );
    assert_eq!(
        fs::read_to_string(out.join("src/lib.rs")).unwrap(),
        "code\n"
    );
    assert!(out.join("docs/guide").is_dir());
    assert!(out.join("src").is_dir());
}

#[test]
fn an_empty_file_and_nested_directories_restore_as_they_were() {
    let (_dir, out, _) = extract_to("empty_and_nested.7z");
    assert_eq!(fs::metadata(out.join("zero.bin")).unwrap().len(), 0);
    assert_eq!(fs::metadata(out.join("a/b/empty.txt")).unwrap().len(), 0);
    assert_eq!(
        fs::read_to_string(out.join("a/b/c/deep.txt")).unwrap(),
        "deep\n"
    );
    assert!(out.join("empty_dir").is_dir());
}

#[test]
fn the_size_guard_still_applies_to_archives_made_by_7zip() {
    let dir = tempfile::tempdir().unwrap();
    let limits = ExtractLimits {
        max_total_bytes: 10,
        ..ExtractLimits::default()
    };
    let destination = dir.path().join("out");
    let result = extract_bundle_with_limits(
        &fixture("solid.7z"),
        &destination,
        limits,
        &CancellationToken::new(),
    );
    assert!(result.is_err());
    assert!(!destination.exists());
}
