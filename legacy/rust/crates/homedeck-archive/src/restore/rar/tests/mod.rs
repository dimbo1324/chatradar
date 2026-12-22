//! Hostile archives are built byte by byte and must be refused whether or not a tool
//! is installed: the refusal happens before one would be started.

mod builder;
mod real_tool;

use std::fs;
use std::path::Path;

use homedeck_core::CancellationToken;

use crate::error::{ArchiveError, Result};
use crate::restore::{ExtractLimits, extract_bundle, extract_bundle_with_limits};
use builder::{Entry, archive_bytes, archive_of, directory, extra_record, file, raw_block, vint};

pub(super) fn leftovers(dir: &Path) -> Vec<String> {
    let mut names: Vec<String> = fs::read_dir(dir)
        .unwrap()
        .map(|entry| entry.unwrap().file_name().to_string_lossy().into_owned())
        .filter(|name| !name.ends_with(".rar"))
        .collect();
    names.sort();
    names
}

fn extract(archive: &Path, destination: &Path) -> Result<u64> {
    extract_bundle(archive, destination, &CancellationToken::new())
}

/// Asserts the bytes are refused and nothing at all was created beside the archive.
fn refused(bytes: &[u8]) -> ArchiveError {
    let dir = tempfile::tempdir().unwrap();
    let archive = builder::write(dir.path(), bytes);
    let error = extract(&archive, &dir.path().join("out")).unwrap_err();
    assert!(
        leftovers(dir.path()).is_empty(),
        "{:?}",
        leftovers(dir.path())
    );
    error
}

fn refused_entries(entries: &[Entry]) -> ArchiveError {
    refused(&archive_bytes(0, entries))
}

#[test]
fn escaping_and_absolute_names_are_refused() {
    for name in [
        "../evil.txt",
        "a/../../evil.txt",
        "/etc/passwd",
        "C:/Windows/evil.dll",
        "..\\evil.txt",
        "a//b",
        "",
    ] {
        let error = refused_entries(&[file("innocent.txt", b"ok"), file(name, b"evil")]);
        assert!(
            matches!(error, ArchiveError::UnsafeMemberPath { .. }),
            "{name:?}: {error:?}"
        );
    }
}

/// Redirection record types: Unix symlink, Windows symlink, junction, hard link and
/// file copy.
#[test]
fn every_kind_of_link_is_refused() {
    for redirection in 1..=5u64 {
        let target = b"../../outside";
        let mut content = vint(redirection);
        content.extend(vint(0));
        content.extend(vint(target.len() as u64));
        content.extend_from_slice(target);
        let link = Entry {
            extra: extra_record(0x05, &content),
            ..file("link", b"")
        };
        let error = refused_entries(&[link]);
        assert!(
            matches!(error, ArchiveError::ForbiddenMember { .. }),
            "{redirection}: {error:?}"
        );
    }
}

#[test]
fn special_attributes_are_refused() {
    let unix_symlink = Entry {
        host: 1,
        attributes: 0o120_777,
        ..file("link", b"/etc/passwd")
    };
    let unix_device = Entry {
        host: 1,
        attributes: 0o060_600,
        ..file("device", b"")
    };
    let reparse_point = Entry {
        attributes: 0x400,
        ..file("junction", b"")
    };
    for entry in [unix_symlink, unix_device, reparse_point] {
        let error = refused_entries(&[entry]);
        assert!(
            matches!(error, ArchiveError::ForbiddenMember { .. }),
            "{error:?}"
        );
    }
}

#[test]
fn ambiguous_names_and_old_versions_are_refused() {
    for entries in [
        vec![file("a", b"1"), file("a", b"2")],
        vec![file("a", b"1"), file("a/b", b"2")],
        vec![directory("a"), file("a", b"2")],
        vec![Entry {
            extra: extra_record(0x04, &[0, 1]),
            ..file("a", b"1")
        }],
        vec![Entry {
            file_flags: 0x0008,
            ..file("a", b"1")
        }],
    ] {
        let error = refused_entries(&entries);
        assert!(
            matches!(error, ArchiveError::ForbiddenMember { .. }),
            "{error:?}"
        );
    }
}

#[test]
fn attached_streams_and_permissions_are_refused() {
    for name in ["STM", "ACL"] {
        let service = Entry {
            kind: builder::BLOCK_SERVICE,
            ..file(name, b":evil")
        };
        let error = refused_entries(&[file("a", b"1"), service]);
        assert!(
            matches!(error, ArchiveError::ForbiddenMember { .. }),
            "{name}: {error:?}"
        );
    }
}

#[test]
fn encryption_of_a_member_or_of_the_headers_is_refused_without_asking() {
    let member = Entry {
        extra: extra_record(0x01, &[0; 20]),
        ..file("a", b"1")
    };
    let error = refused_entries(&[member]);
    assert!(matches!(error, ArchiveError::Encrypted { .. }), "{error:?}");

    let mut headers = builder::SIGNATURE.to_vec();
    headers.extend(raw_block(builder::BLOCK_ENCRYPTION, 0, &[0; 20]));
    let error = refused(&headers);
    assert!(matches!(error, ArchiveError::Encrypted { .. }), "{error:?}");
}

#[test]
fn volumes_and_split_members_are_refused() {
    let split = Entry {
        block_flags: 0x0010,
        ..file("a", b"1")
    };
    for bytes in [
        archive_bytes(0x0001, &[file("a", b"1")]),
        archive_bytes(0, &[split]),
    ] {
        let error = refused(&bytes);
        assert!(error.to_string().contains("multi-volume"), "{error}");
    }
}

#[test]
fn damaged_and_foreign_files_are_refused() {
    let good = archive_bytes(0, &[file("a.txt", b"content")]);

    let mut corrupt = good.clone();
    corrupt[14] ^= 0xFF;
    let truncated = &good[..good.len() - 12];
    let mut huge_data = builder::SIGNATURE.to_vec();
    let mut header = vint(2);
    header.extend(vint(0x0002));
    header.extend(vint(u64::MAX));
    let mut sized = vint(header.len() as u64);
    sized.extend(header);
    huge_data.extend(crc32fast::hash(&sized).to_le_bytes());
    huge_data.extend(sized);

    for bytes in [
        corrupt.as_slice(),
        truncated,
        &huge_data,
        b"Rar!\x1a\x07\x01\x00",
        b"definitely not a RAR archive",
        b"Rar",
    ] {
        let error = refused(bytes);
        assert!(
            matches!(error, ArchiveError::Unreadable { .. }),
            "{error:?}"
        );
    }

    let error = refused(b"Rar!\x1a\x07\x00 an old archive");
    assert!(error.to_string().contains("RAR 4"), "{error}");
}

#[test]
fn every_limit_is_enforced_before_the_tool_runs() {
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
        let archive = archive_of(
            dir.path(),
            &[file("d/a.txt", b"123456"), file("b.txt", b"123456")],
        );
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
    let archive = archive_of(dir.path(), &[file("a.txt", b"first")]);
    let cancel = CancellationToken::new();
    cancel.cancel();

    let error = extract_bundle(&archive, &dir.path().join("out"), &cancel).unwrap_err();

    assert!(matches!(error, ArchiveError::Cancelled), "{error:?}");
    assert!(leftovers(dir.path()).is_empty());
}
