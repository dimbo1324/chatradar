//! Round trips against the RAR tools installed on this machine. Without them these
//! tests skip and say so; the parser's refusals are covered beside them regardless.

use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;

use homedeck_core::CancellationToken;

use super::builder::{Entry, archive_of, directory, file};
use super::{extract, leftovers};
use crate::error::ArchiveError;
use crate::format::ArchiveFormat;
use crate::rar::{RarAvailability, locate_reader_tool};
use crate::restore::{extract_bundle, list_bundle_entries, read_bundle_entry_to_string};

fn reader_installed() -> bool {
    let installed = locate_reader_tool().is_some();
    if !installed {
        eprintln!("skipping: no RAR tool installed on this machine");
    }
    installed
}

fn writer() -> Option<PathBuf> {
    let tool = RarAvailability::detect().tool;
    if tool.is_none() {
        eprintln!("skipping: no RAR writer installed on this machine");
    }
    tool
}

/// Runs the real writer over everything in `source` with extra switches.
fn rar(tool: &Path, source: &Path, archive: &Path, switches: &[&str]) {
    let status = Command::new(tool)
        .args(["a", "-idq", "-cfg-", "-r", "-ma5"])
        .args(switches)
        .arg("--")
        .arg(archive)
        .arg(".")
        .current_dir(source)
        .status()
        .unwrap();
    assert!(status.success(), "{status}");
}

fn tree(dir: &Path, members: &[(&str, &[u8])]) -> PathBuf {
    let root = dir.join("source");
    for (name, content) in members {
        let path = root.join(name);
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, content).unwrap();
    }
    root
}

const MEMBERS: [(&str, &[u8]); 5] = [
    ("manifest.json", b"{\"ok\":true}"),
    ("project/src/main.rs", b"fn main() {}\n"),
    ("project/src/copy.rs", b"fn main() {}\n"),
    ("project/empty.txt", b""),
    (
        "reports/\u{43e}\u{442}\u{447}\u{451}\u{442} 1.md",
        b"# report\n",
    ),
];

fn assert_members(destination: &Path) {
    for (name, content) in MEMBERS {
        assert_eq!(fs::read(destination.join(name)).unwrap(), content, "{name}");
    }
}

/// Proves the hand-built archives are real RAR 5, so a refusal of one is a refusal of
/// what it says and not of its encoding.
#[test]
fn the_real_tool_agrees_with_the_hand_built_format() {
    if !reader_installed() {
        return;
    }
    let dir = tempfile::tempdir().unwrap();
    let archive = archive_of(
        dir.path(),
        &[
            file("d/a.txt", b"first"),
            file("b.txt", b"second"),
            directory("d"),
        ],
    );
    let destination = dir.path().join("out");

    assert_eq!(extract(&archive, &destination).unwrap(), 2);
    assert_eq!(fs::read(destination.join("d/a.txt")).unwrap(), b"first");
    assert_eq!(fs::read(destination.join("b.txt")).unwrap(), b"second");
}

#[test]
fn content_that_disagrees_with_its_header_leaves_an_earlier_copy_alone() {
    if !reader_installed() {
        return;
    }
    let wrong_checksum = Entry {
        crc32: 1,
        ..file("a.txt", b"content")
    };
    let claims_more = Entry {
        declared_size: 100,
        ..file("a.txt", b"content")
    };
    let claims_less = Entry {
        declared_size: 2,
        ..file("a.txt", b"content")
    };
    for entry in [wrong_checksum, claims_more, claims_less] {
        let dir = tempfile::tempdir().unwrap();
        let archive = archive_of(dir.path(), &[entry, file("b.txt", b"tail")]);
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
}

#[test]
fn a_bundle_homedeck_packed_extracts_byte_for_byte() {
    if writer().is_none() || !reader_installed() {
        return;
    }
    let dir = tempfile::tempdir().unwrap();
    let root = tree(dir.path(), &MEMBERS);
    let files: Vec<PathBuf> = MEMBERS.iter().map(|(name, _)| name.into()).collect();
    let archive = dir.path().join("packed.rar");
    crate::pack_files(
        &root,
        &files,
        &archive,
        ArchiveFormat::Rar,
        &CancellationToken::new(),
    )
    .unwrap();
    let destination = dir.path().join("out");

    assert_eq!(extract(&archive, &destination).unwrap(), 5);

    assert_members(&destination);
    assert_eq!(leftovers(dir.path()), ["out", "source"]);
}

#[test]
fn a_solid_archive_with_comment_and_recovery_record_is_listed_read_and_extracted() {
    let Some(tool) = writer() else { return };
    let dir = tempfile::tempdir().unwrap();
    let root = tree(dir.path(), &MEMBERS);
    let comment = dir.path().join("comment.txt");
    fs::write(&comment, "a comment\n").unwrap();
    let archive = dir.path().join("solid.rar");
    rar(
        &tool,
        &root,
        &archive,
        &[
            "-s",
            "-qo+",
            "-rr5p",
            "-oi-",
            &format!("-z{}", comment.display()),
        ],
    );
    let cancel = CancellationToken::new();

    let mut listed = list_bundle_entries(&archive, &cancel).unwrap();
    listed.sort();
    let mut expected: Vec<&str> = MEMBERS.iter().map(|(name, _)| *name).collect();
    expected.sort_unstable();
    assert_eq!(listed, expected);
    for (name, content) in MEMBERS {
        let text = read_bundle_entry_to_string(&archive, name, &cancel).unwrap();
        assert_eq!(text.as_bytes(), content, "{name}");
    }

    let destination = dir.path().join("out");
    assert_eq!(extract(&archive, &destination).unwrap(), 5);
    assert_members(&destination);
}

#[test]
fn encrypted_archives_are_refused_without_a_prompt() {
    let Some(tool) = writer() else { return };
    for switch in ["-psecret-fixture", "-hpsecret-fixture"] {
        let dir = tempfile::tempdir().unwrap();
        let root = tree(dir.path(), &[("a.txt", b"hidden")]);
        let archive = dir.path().join("enc.rar");
        rar(&tool, &root, &archive, &[switch]);

        let error = extract(&archive, &dir.path().join("out")).unwrap_err();

        assert!(
            matches!(error, ArchiveError::Encrypted { .. }),
            "{switch}: {error:?}"
        );
        assert_eq!(leftovers(dir.path()), ["source"]);
    }
}

#[test]
fn hard_links_and_file_references_from_the_real_tool_are_refused() {
    let Some(tool) = writer() else { return };
    for switches in [["-oh", "-oi-"], ["-oi1:0", "-oh-"]] {
        let dir = tempfile::tempdir().unwrap();
        let root = tree(dir.path(), &[("a.txt", b"the same bytes")]);
        if switches[0] == "-oh" {
            fs::hard_link(root.join("a.txt"), root.join("b.txt")).unwrap();
        } else {
            fs::write(root.join("b.txt"), b"the same bytes").unwrap();
        }
        let archive = dir.path().join("links.rar");
        let switches: Vec<&str> = switches.into_iter().filter(|s| *s != "-oh-").collect();
        rar(&tool, &root, &archive, &switches);

        let error = extract(&archive, &dir.path().join("out")).unwrap_err();

        assert!(
            matches!(error, ArchiveError::ForbiddenMember { .. }),
            "{switches:?}: {error:?}"
        );
        assert_eq!(leftovers(dir.path()), ["source"]);
    }
}

#[cfg(windows)]
#[test]
fn an_alternate_data_stream_from_the_real_tool_is_refused() {
    let Some(tool) = writer() else { return };
    let dir = tempfile::tempdir().unwrap();
    let root = tree(dir.path(), &[("a.txt", b"visible")]);
    fs::write(root.join("a.txt:hidden"), b"stream content").unwrap();
    let archive = dir.path().join("stream.rar");
    rar(&tool, &root, &archive, &["-os", "-oi-"]);

    let error = extract(&archive, &dir.path().join("out")).unwrap_err();

    assert!(
        matches!(error, ArchiveError::ForbiddenMember { .. }),
        "{error:?}"
    );
}

#[test]
fn cancelling_while_the_tool_is_running_stops_it_and_writes_nothing() {
    if writer().is_none() || !reader_installed() {
        return;
    }
    let dir = tempfile::tempdir().unwrap();
    let large = vec![b'x'; 4 * 1024 * 1024];
    let archive = archive_of(dir.path(), &[file("a.bin", &large), file("b.bin", &large)]);
    let cancel = CancellationToken::new();
    let mut source = super::super::RarSource::open(&archive, Default::default(), &cancel).unwrap();
    let mut visited = 0;

    let error =
        crate::restore::staging::MemberSource::walk(&mut source, None, &cancel, &mut |_, _| {
            visited += 1;
            cancel.cancel();
            Ok(crate::restore::staging::Flow::Continue)
        })
        .unwrap_err();

    assert!(matches!(error, ArchiveError::Cancelled), "{error:?}");
    assert_eq!(visited, 1, "nothing is visited after cancellation");
    let error = extract_bundle(&archive, &dir.path().join("out"), &cancel).unwrap_err();
    assert!(matches!(error, ArchiveError::Cancelled), "{error:?}");
    assert!(leftovers(dir.path()).is_empty());
}
