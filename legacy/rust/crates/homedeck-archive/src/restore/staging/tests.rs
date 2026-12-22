//! The extractor's own guarantees, held against a container reader that misbehaves.

use std::fs;
use std::path::{Path, PathBuf};

use homedeck_core::CancellationToken;

use super::*;
use crate::restore::limits::ExtractLimits;

/// Yields exactly what a test says, whatever the validated list promised.
struct Scripted {
    members: ValidatedMembers,
    /// `(member index, bytes)` in the order they are handed over.
    yields: Vec<(usize, Vec<u8>)>,
    /// Cancels after this many members.
    cancel_after: Option<usize>,
}

impl MemberSource for Scripted {
    fn members(&self) -> &ValidatedMembers {
        &self.members
    }

    fn walk(
        &mut self,
        _only: Option<usize>,
        cancel: &CancellationToken,
        visit: &mut Visit<'_>,
    ) -> Result<()> {
        for (position, (index, bytes)) in self.yields.iter().enumerate() {
            visit(*index, &mut bytes.as_slice())?;
            if self.cancel_after == Some(position + 1) {
                cancel.cancel();
            }
        }
        Ok(())
    }
}

fn scripted(yields: &[(usize, &str)]) -> Scripted {
    let file = |name: &str| Member {
        name: name.to_string(),
        kind: MemberKind::File,
        size: 4,
        unix_mode: None,
    };
    Scripted {
        members: ValidatedMembers::check(
            Path::new("scripted.7z"),
            vec![file("d/a.txt"), file("b.txt")],
            ExtractLimits::default(),
        )
        .unwrap(),
        yields: yields
            .iter()
            .map(|(index, text)| (*index, text.as_bytes().to_vec()))
            .collect(),
        cancel_after: None,
    }
}

/// A destination holding an earlier copy of one member.
fn earlier(dir: &Path) -> PathBuf {
    let destination = dir.join("out");
    fs::create_dir_all(&destination).unwrap();
    fs::write(destination.join("b.txt"), "earlier").unwrap();
    destination
}

fn run(source: &mut Scripted, destination: &Path, cancel: &CancellationToken) -> Result<u64> {
    extract(
        Path::new("scripted.7z"),
        source,
        destination,
        &mut ExtractLimits::default().budget(),
        cancel,
    )
}

fn assert_untouched(dir: &Path, destination: &Path) {
    assert_eq!(
        fs::read_to_string(destination.join("b.txt")).unwrap(),
        "earlier"
    );
    assert!(!destination.join("d").exists());
    assert_eq!(fs::read_dir(dir).unwrap().count(), 1, "staging was left");
}

#[test]
fn a_complete_walk_replaces_the_earlier_copy() {
    let dir = tempfile::tempdir().unwrap();
    let destination = earlier(dir.path());
    let mut source = scripted(&[(0, "aaaa"), (1, "bbbb")]);

    let count = run(&mut source, &destination, &CancellationToken::new()).unwrap();

    assert_eq!(count, 2);
    assert_eq!(
        fs::read_to_string(destination.join("b.txt")).unwrap(),
        "bbbb"
    );
    assert_eq!(fs::read_dir(dir.path()).unwrap().count(), 1);
}

#[test]
fn short_long_repeated_missing_and_unlisted_members_publish_nothing() {
    for yields in [
        &[(0, "aaaa"), (1, "bb")][..],
        &[(0, "aaaa"), (1, "bbbbbbbb")],
        &[(0, "aaaa"), (0, "aaaa")],
        &[(1, "bbbb")],
        &[(0, "aaaa"), (7, "bbbb")],
    ] {
        let dir = tempfile::tempdir().unwrap();
        let destination = earlier(dir.path());

        let error = run(
            &mut scripted(yields),
            &destination,
            &CancellationToken::new(),
        )
        .unwrap_err();

        assert!(
            matches!(error, ArchiveError::Unreadable { .. }),
            "{yields:?}: {error:?}"
        );
        assert_untouched(dir.path(), &destination);
    }
}

#[test]
fn cancelling_between_members_publishes_nothing() {
    let dir = tempfile::tempdir().unwrap();
    let destination = earlier(dir.path());
    let mut source = scripted(&[(0, "aaaa"), (1, "bbbb")]);
    source.cancel_after = Some(1);

    let error = run(&mut source, &destination, &CancellationToken::new()).unwrap_err();

    assert!(matches!(error, ArchiveError::Cancelled), "{error:?}");
    assert_untouched(dir.path(), &destination);
}

/// The ceiling is charged against the bytes that arrive, not the sizes declared.
#[test]
fn bytes_past_the_total_ceiling_stop_the_write() {
    let dir = tempfile::tempdir().unwrap();
    let destination = earlier(dir.path());
    let limits = ExtractLimits {
        max_total_bytes: 6,
        ..ExtractLimits::default()
    };
    let mut budget = limits.budget();

    let error = extract(
        Path::new("scripted.7z"),
        &mut scripted(&[(0, "aaaa"), (1, "bbbb")]),
        &destination,
        &mut budget,
        &CancellationToken::new(),
    )
    .unwrap_err();

    assert!(
        matches!(error, ArchiveError::ExtractionTooLarge { .. }),
        "{error:?}"
    );
    assert_untouched(dir.path(), &destination);
}

#[test]
fn a_file_standing_where_a_folder_belongs_is_an_error() {
    let dir = tempfile::tempdir().unwrap();
    let destination = earlier(dir.path());
    fs::write(destination.join("d"), "not a folder").unwrap();

    let error = run(
        &mut scripted(&[(0, "aaaa"), (1, "bbbb")]),
        &destination,
        &CancellationToken::new(),
    )
    .unwrap_err();

    assert!(matches!(error, ArchiveError::Write { .. }), "{error:?}");
    assert_eq!(
        fs::read_to_string(destination.join("d")).unwrap(),
        "not a folder"
    );
}
