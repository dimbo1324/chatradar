use std::fs;
use std::io::Cursor;
use std::path::{Path, PathBuf};

use homedeck_core::CancellationToken;
use sevenz_rust2::{ArchiveEntry, ArchiveWriter, SourceReader};

use super::*;
use crate::error::ArchiveError;
use crate::format::ArchiveFormat;
use crate::restore::{
    ARCHIVE_SET_MANIFEST_FILE_NAME, extract_bundle, extract_bundle_with_limits,
    list_bundle_entries, read_bundle_entry_to_string,
};

const MEMBERS: [(&str, &[u8]); 4] = [
    ("manifest.json", b"{\"ok\":true}"),
    ("project/src/main.rs", b"fn main() {}\n"),
    ("project/empty.txt", b""),
    (
        "reports/\u{43e}\u{442}\u{447}\u{451}\u{442}.md",
        b"# report\n",
    ),
];

fn file_entry(name: &str) -> ArchiveEntry {
    ArchiveEntry::new_file(name)
}

/// A `.7z` holding exactly the entries given, one block each.
fn archive_of(dir: &Path, entries: Vec<(ArchiveEntry, &[u8])>) -> PathBuf {
    let path = dir.join("bundle.7z");
    let mut writer = ArchiveWriter::create(&path).unwrap();
    for (entry, content) in entries {
        let reader = entry.has_stream.then(|| Cursor::new(content.to_vec()));
        writer.push_archive_entry(entry, reader).unwrap();
    }
    writer.finish().unwrap();
    path
}

/// A `.7z` whose files all share one compressed block.
fn solid_archive(dir: &Path, members: &[(&str, &[u8])]) -> PathBuf {
    let path = dir.join("solid.7z");
    let mut writer = ArchiveWriter::create(&path).unwrap();
    let entries = members.iter().map(|(name, _)| file_entry(name)).collect();
    let readers = members
        .iter()
        .map(|(_, content)| SourceReader::new(Cursor::new(content.to_vec())))
        .collect();
    writer.push_archive_entries(entries, readers).unwrap();
    writer.finish().unwrap();
    path
}

fn packed_by_homedeck(dir: &Path) -> PathBuf {
    let root = dir.join("staged");
    let mut files = Vec::new();
    for (name, content) in MEMBERS {
        let path = root.join(name);
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(&path, content).unwrap();
        files.push(PathBuf::from(name));
    }
    let archive = dir.join("packed.7z");
    crate::pack_files(
        &root,
        &files,
        &archive,
        ArchiveFormat::SevenZip,
        &CancellationToken::new(),
    )
    .unwrap();
    archive
}

/// Everything under `dir` but the archives themselves, to prove nothing was written.
fn leftovers(dir: &Path) -> Vec<String> {
    let mut names: Vec<String> = fs::read_dir(dir)
        .unwrap()
        .map(|entry| entry.unwrap().file_name().to_string_lossy().into_owned())
        .filter(|name| !name.ends_with(".7z"))
        .collect();
    names.sort();
    names
}

fn extract(archive: &Path, destination: &Path) -> crate::error::Result<u64> {
    extract_bundle(archive, destination, &CancellationToken::new())
}

/// Asserts the archive is refused and that neither the destination nor any temporary
/// folder is left behind.
fn assert_refused(entries: Vec<(ArchiveEntry, &[u8])>) -> ArchiveError {
    let dir = tempfile::tempdir().unwrap();
    let archive = archive_of(dir.path(), entries);
    let destination = dir.path().join("out");
    let error = extract(&archive, &destination).unwrap_err();
    assert!(
        leftovers(dir.path()).is_empty(),
        "{:?}",
        leftovers(dir.path())
    );
    assert!(list_bundle_entries(&archive, &CancellationToken::new()).is_err());
    error
}

#[test]
fn a_bundle_homedeck_packed_extracts_byte_for_byte() {
    let dir = tempfile::tempdir().unwrap();
    let archive = packed_by_homedeck(dir.path());
    let destination = dir.path().join("out");

    assert_eq!(extract(&archive, &destination).unwrap(), 4);

    for (name, content) in MEMBERS {
        assert_eq!(fs::read(destination.join(name)).unwrap(), content, "{name}");
    }
    assert_eq!(leftovers(dir.path()), ["out", "staged"]);
}

#[test]
fn entries_are_listed_and_read_without_unpacking() {
    let dir = tempfile::tempdir().unwrap();
    let archive = solid_archive(
        dir.path(),
        &[
            ("a.txt", b"first"),
            ("b/c.txt", b"second"),
            ("d.txt", b"third"),
        ],
    );
    let cancel = CancellationToken::new();

    let mut listed = list_bundle_entries(&archive, &cancel).unwrap();
    listed.sort();
    assert_eq!(listed, ["a.txt", "b/c.txt", "d.txt"]);
    for (name, content) in [
        ("b/c.txt", "second"),
        ("d.txt", "third"),
        ("a.txt", "first"),
    ] {
        assert_eq!(
            read_bundle_entry_to_string(&archive, name, &cancel).unwrap(),
            content
        );
    }
    assert!(read_bundle_entry_to_string(&archive, "missing", &cancel).is_err());
    assert!(leftovers(dir.path()).is_empty());
}

#[test]
fn a_solid_archive_extracts_every_member() {
    let dir = tempfile::tempdir().unwrap();
    let archive = solid_archive(dir.path(), &[("a.txt", b"first"), ("b.txt", b"second")]);
    let destination = dir.path().join("out");

    assert_eq!(extract(&archive, &destination).unwrap(), 2);
    assert_eq!(fs::read(destination.join("b.txt")).unwrap(), b"second");
}

#[test]
fn re_extracting_merges_over_the_earlier_copy() {
    let dir = tempfile::tempdir().unwrap();
    let archive = packed_by_homedeck(dir.path());
    let destination = dir.path().join("out");
    fs::create_dir_all(&destination).unwrap();
    fs::write(destination.join("manifest.json"), "stale").unwrap();
    fs::write(destination.join("AI_HANDOFF.md"), "kept").unwrap();

    extract(&archive, &destination).unwrap();

    assert_eq!(
        fs::read_to_string(destination.join("manifest.json")).unwrap(),
        "{\"ok\":true}"
    );
    assert_eq!(
        fs::read_to_string(destination.join("AI_HANDOFF.md")).unwrap(),
        "kept"
    );
}

#[test]
fn escaping_and_absolute_names_are_refused_with_nothing_written() {
    for name in [
        "../evil.txt",
        "a/../../evil.txt",
        "/etc/passwd",
        "C:/Windows/evil.dll",
        "..\\evil.txt",
    ] {
        let error = assert_refused(vec![
            (file_entry("innocent.txt"), b"ok"),
            (file_entry(name), b"evil"),
        ]);
        assert!(
            matches!(error, ArchiveError::UnsafeMemberPath { .. }),
            "{name}: {error:?}"
        );
    }
}

#[test]
fn links_and_special_files_are_refused() {
    const SYMLINK: u32 = ATTRIBUTE_UNIX_EXTENSION | (0o120_777 << 16);
    const FIFO: u32 = ATTRIBUTE_UNIX_EXTENSION | (0o010_644 << 16);
    for attributes in [SYMLINK, 0o120_777 << 16, FIFO, ATTRIBUTE_REPARSE_POINT] {
        let mut entry = file_entry("link");
        entry.has_windows_attributes = true;
        entry.windows_attributes = attributes;
        let error = assert_refused(vec![(entry, b"/etc/passwd")]);
        assert!(
            matches!(error, ArchiveError::ForbiddenMember { .. }),
            "{attributes:#x}: {error:?}"
        );
    }
}

#[test]
fn a_regular_file_with_a_unix_mode_is_accepted() {
    let dir = tempfile::tempdir().unwrap();
    let mut entry = file_entry("gradlew");
    entry.has_windows_attributes = true;
    entry.windows_attributes = ATTRIBUTE_UNIX_EXTENSION | (0o100_755 << 16);
    let archive = archive_of(dir.path(), vec![(entry, b"#!/bin/sh\n")]);

    assert_eq!(extract(&archive, &dir.path().join("out")).unwrap(), 1);
}

#[test]
fn duplicate_names_and_deletion_markers_are_refused() {
    let error = assert_refused(vec![(file_entry("a"), b"1"), (file_entry("a"), b"2")]);
    assert!(
        matches!(error, ArchiveError::ForbiddenMember { .. }),
        "{error:?}"
    );

    let mut anti = ArchiveEntry::new_file("gone");
    anti.has_stream = false;
    anti.is_anti_item = true;
    let error = assert_refused(vec![(anti, b"")]);
    assert!(
        matches!(error, ArchiveError::ForbiddenMember { .. }),
        "{error:?}"
    );
}

#[test]
fn every_limit_stops_the_extraction_with_nothing_written() {
    let defaults = ExtractLimits::default();
    for limits in [
        ExtractLimits {
            max_total_bytes: 10,
            ..defaults
        },
        ExtractLimits {
            max_entry_bytes: 4,
            ..defaults
        },
        ExtractLimits {
            max_entries: 1,
            ..defaults
        },
        ExtractLimits {
            max_depth: 1,
            ..defaults
        },
    ] {
        let dir = tempfile::tempdir().unwrap();
        let archive = solid_archive(dir.path(), &[("d/a.txt", b"123456"), ("b.txt", b"123456")]);
        let error = extract_bundle_with_limits(
            &archive,
            &dir.path().join("out"),
            limits,
            &CancellationToken::new(),
        )
        .unwrap_err();
        assert!(
            matches!(error, ArchiveError::ExtractionTooLarge { .. }),
            "{limits:?}: {error:?}"
        );
        assert!(leftovers(dir.path()).is_empty());
    }
}

#[test]
fn a_cancelled_extraction_writes_nothing() {
    let dir = tempfile::tempdir().unwrap();
    let archive = solid_archive(dir.path(), &[("a.txt", b"first")]);
    let cancel = CancellationToken::new();
    cancel.cancel();

    let error = extract_bundle(&archive, &dir.path().join("out"), &cancel).unwrap_err();

    assert!(matches!(error, ArchiveError::Cancelled), "{error:?}");
    assert!(leftovers(dir.path()).is_empty());
}

#[test]
fn cancelling_between_members_stops_the_walk() {
    let dir = tempfile::tempdir().unwrap();
    let archive = solid_archive(dir.path(), &[("a.txt", b"first"), ("b.txt", b"second")]);
    let cancel = CancellationToken::new();
    let mut source = SevenZipSource::open(&archive, ExtractLimits::default()).unwrap();
    let mut visited = 0;

    let error = source
        .walk(None, &cancel, &mut |_, _| {
            visited += 1;
            cancel.cancel();
            Ok(Flow::Continue)
        })
        .unwrap_err();

    assert!(matches!(error, ArchiveError::Cancelled), "{error:?}");
    assert_eq!(visited, 1);
}

#[test]
fn damaged_content_is_refused_and_leaves_an_earlier_copy_alone() {
    let dir = tempfile::tempdir().unwrap();
    let content = vec![b'a'; 4096];
    let archive = archive_of(dir.path(), vec![(file_entry("a.txt"), &content)]);
    let mut bytes = fs::read(&archive).unwrap();
    // The first packed stream starts right after the 32-byte signature header.
    for byte in &mut bytes[33..37] {
        *byte ^= 0xFF;
    }
    fs::write(&archive, bytes).unwrap();
    let destination = dir.path().join("out");
    fs::create_dir_all(&destination).unwrap();
    fs::write(destination.join("a.txt"), "earlier").unwrap();

    assert!(extract(&archive, &destination).is_err());

    assert_eq!(
        fs::read_to_string(destination.join("a.txt")).unwrap(),
        "earlier"
    );
    assert_eq!(leftovers(dir.path()), ["out"]);
}

#[test]
fn a_file_that_is_not_a_7z_is_refused_by_name() {
    let dir = tempfile::tempdir().unwrap();
    let archive = dir.path().join("bundle.7z");
    fs::write(
        &archive,
        b"definitely not a 7z archive, but long enough to read",
    )
    .unwrap();

    let error = extract(&archive, &dir.path().join("out")).unwrap_err();

    assert!(error.to_string().contains("bundle.7z"), "{error}");
    assert!(leftovers(dir.path()).is_empty());
}

#[test]
fn a_split_set_of_7z_parts_restores_under_one_budget() {
    let dir = tempfile::tempdir().unwrap();
    let set = dir.path().join("set");
    fs::create_dir_all(&set).unwrap();
    for (part, member) in [("one.7z", "a.txt"), ("two.7z", "b.txt")] {
        let source = archive_of(dir.path(), vec![(file_entry(member), b"123456")]);
        fs::rename(source, set.join(part)).unwrap();
    }
    fs::write(
        set.join(ARCHIVE_SET_MANIFEST_FILE_NAME),
        r#"{"archives":["one.7z","two.7z"]}"#,
    )
    .unwrap();

    let destination = dir.path().join("out");
    assert_eq!(extract(&set, &destination).unwrap(), 2);
    assert!(destination.join("a.txt").is_file() && destination.join("b.txt").is_file());

    let limits = ExtractLimits {
        max_total_bytes: 10,
        ..ExtractLimits::default()
    };
    let error = extract_bundle_with_limits(
        &set,
        &dir.path().join("bounded"),
        limits,
        &CancellationToken::new(),
    )
    .unwrap_err();
    assert!(
        matches!(error, ArchiveError::ExtractionTooLarge { .. }),
        "each part fits, the set does not: {error:?}"
    );
}

/// The dictionary check reads coder properties from the library's `Debug` output; a
/// release that renders them differently must fail here, not silently skip the check.
#[test]
fn coder_properties_are_readable_from_a_real_archive() {
    let dir = tempfile::tempdir().unwrap();
    let path = packed_by_homedeck(dir.path());
    let archive = Archive::open(&path).unwrap();
    let coders: Vec<&Coder> = archive
        .blocks
        .iter()
        .flat_map(|block| &block.coders)
        .collect();

    assert!(!coders.is_empty());
    for coder in coders {
        let properties = coder_properties(coder).expect("a parseable rendering");
        assert_eq!(coder.encoder_method_id(), [0x21], "the writer uses LZMA2");
        assert_eq!(properties.len(), 1, "{coder:?}");
    }
}

/// 7-Zip's own LZMA2 coders (fixtures made by 7-Zip 25.01, see
/// `tests/seven_zip_fixtures.rs`) must yield a one-byte dictionary code that decodes to a
/// plausible size and passes the guard. A `Debug` shape change makes `coder_properties`
/// return `None`, which fails here and, in `open`, refuses the archive.
#[test]
fn a_real_7zip_coder_yields_a_plausible_dictionary() {
    let fixtures = Path::new(env!("CARGO_MANIFEST_DIR")).join("tests/fixtures/7zip");
    for name in ["solid.7z", "solid_folders.7z", "empty_and_nested.7z"] {
        let path = fixtures.join(name);
        let archive = Archive::open(&path).unwrap();
        let mut lzma2 = 0;
        for coder in archive.blocks.iter().flat_map(|block| &block.coders) {
            let properties = coder_properties(coder).expect("a parseable rendering");
            header::check_coder(&path, coder.encoder_method_id(), &properties).unwrap();
            if coder.encoder_method_id() == [0x21] {
                lzma2 += 1;
                assert_eq!(properties.len(), 1, "{name}: {coder:?}");
                let code = properties[0];
                assert!(code < 40, "{name}: dictionary code {code}");
            }
        }
        assert!(lzma2 > 0, "{name}: no LZMA2 coder was inspected");
    }
}

#[test]
fn an_unrecognised_rendering_reads_as_no_properties_so_the_archive_is_refused() {
    assert_eq!(
        properties_in_rendering("Coder { properties: [24] }"),
        Some(vec![24])
    );
    for changed in [
        "Coder { props: [24] }",
        "Coder { properties: 0x18 }",
        "Coder { properties: [0x18] }",
        "Coder { properties: \"GA==\" }",
        "",
    ] {
        assert_eq!(properties_in_rendering(changed), None, "{changed}");
    }
}
