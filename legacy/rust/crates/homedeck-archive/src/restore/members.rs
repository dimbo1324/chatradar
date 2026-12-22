//! The check every member of a `.7z` or `.rar` bundle passes before anything is
//! written: its name, its kind, its size, and its relation to the other members.

use std::collections::HashSet;
use std::path::{Path, PathBuf};

use crate::error::{ArchiveError, Result};

use super::limits::ExtractLimits;
use super::safe_member_target;

/// Windows and macOS file systems fold case by default, so two names differing only in
/// case would silently overwrite each other there. Elsewhere they are two files.
const CASE_INSENSITIVE_NAMES: bool = cfg!(any(windows, target_os = "macos"));

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(super) enum MemberKind {
    File,
    Directory,
}

/// One member as the container describes it. Every field is untrusted.
#[derive(Debug, Clone)]
pub(super) struct Member {
    /// `/`-separated; without a trailing separator once validated.
    pub(super) name: String,
    pub(super) kind: MemberKind,
    pub(super) size: u64,
    pub(super) unix_mode: Option<u32>,
}

/// A member list that passed [`ValidatedMembers::check`]. The field is private, so the
/// writers cannot be handed a list nothing has looked at.
#[derive(Debug)]
pub(super) struct ValidatedMembers(Vec<Member>);

impl ValidatedMembers {
    /// Refuses the whole archive on the first bad member: a bundle carrying one hostile
    /// entry is not a bundle whose other entries deserve the benefit of the doubt.
    pub(super) fn check(
        archive: &Path,
        mut members: Vec<Member>,
        limits: ExtractLimits,
    ) -> Result<Self> {
        if members.len() > limits.max_entries {
            return Err(ExtractLimits::exceeded(
                archive,
                "member-count",
                limits.max_entries.to_string(),
            ));
        }

        let mut files = HashSet::new();
        let mut directories = HashSet::new();
        let mut parents = HashSet::new();
        let mut declared_total = 0u64;
        for member in &mut members {
            if member.kind == MemberKind::Directory && member.name.ends_with('/') {
                member.name.pop();
            }
            check_name(&member.name)?;
            limits.check_depth(archive, &member.name)?;
            limits.check_entry_bytes(archive, member.size)?;
            declared_total = declared_total.saturating_add(member.size);

            let key = collision_key(&member.name);
            for (index, _) in key.match_indices('/') {
                parents.insert(key[..index].to_string());
            }
            let fresh = match member.kind {
                MemberKind::File => files.insert(key),
                MemberKind::Directory => directories.insert(key),
            };
            if !fresh {
                return Err(forbidden(&member.name, "the name is listed more than once"));
            }
        }
        if declared_total > limits.max_total_bytes {
            return Err(ExtractLimits::exceeded(
                archive,
                "total-size",
                limits.max_total_bytes.to_string(),
            ));
        }
        if let Some(clash) = files
            .iter()
            .find(|file| directories.contains(*file) || parents.contains(*file))
        {
            return Err(forbidden(clash, "the name is both a file and a folder"));
        }
        Ok(Self(members))
    }

    pub(super) fn as_slice(&self) -> &[Member] {
        &self.0
    }

    /// Where `member` lands under `root`.
    pub(super) fn target(root: &Path, member: &Member) -> Result<PathBuf> {
        safe_member_target(root, &member.name)
    }
}

pub(super) fn forbidden(member: &str, reason: &'static str) -> ArchiveError {
    ArchiveError::ForbiddenMember {
        member: member.to_string(),
        reason,
    }
}

fn collision_key(name: &str) -> String {
    if CASE_INSENSITIVE_NAMES {
        name.to_lowercase()
    } else {
        name.to_string()
    }
}

/// Stricter than [`safe_member_target`] alone, which answers only "does this escape".
/// `Path::components` also quietly normalises `a//b` and `a/./b`, and splits on a
/// backslash on Windows only; here each of those is refused on every platform, so two
/// spellings can never name one file.
fn check_name(name: &str) -> Result<()> {
    let unsafe_path = || ArchiveError::UnsafeMemberPath {
        member: name.to_string(),
    };
    if name.is_empty() || name.starts_with('/') || name.contains('\\') {
        return Err(unsafe_path());
    }
    if name.chars().any(char::is_control) {
        return Err(forbidden(name, "the name contains a control character"));
    }
    let mut chars = name.chars();
    if chars
        .next()
        .is_some_and(|first| first.is_ascii_alphabetic())
        && chars.next() == Some(':')
    {
        return Err(unsafe_path());
    }
    for segment in name.split('/') {
        if matches!(segment, "" | "." | "..") {
            return Err(unsafe_path());
        }
        if cfg!(windows) {
            // `file:stream` writes an alternate data stream; a trailing dot or space is
            // dropped by Win32, which turns two distinct names into one.
            if segment.contains(':') {
                return Err(unsafe_path());
            }
            if segment.ends_with('.') || segment.ends_with(' ') {
                return Err(forbidden(name, "Windows would silently rename it"));
            }
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    fn file(name: &str, size: u64) -> Member {
        Member {
            name: name.to_string(),
            kind: MemberKind::File,
            size,
            unix_mode: None,
        }
    }

    fn directory(name: &str) -> Member {
        Member {
            kind: MemberKind::Directory,
            ..file(name, 0)
        }
    }

    fn check(members: Vec<Member>) -> Result<ValidatedMembers> {
        ValidatedMembers::check(Path::new("bundle.7z"), members, ExtractLimits::default())
    }

    #[test]
    fn an_ordinary_tree_passes_and_directory_slashes_are_dropped() {
        let checked = check(vec![
            directory("src/"),
            file("src/main.rs", 3),
            file("reports/отчёт.md", 0),
        ])
        .unwrap();
        assert_eq!(checked.as_slice()[0].name, "src");
    }

    #[test]
    fn every_escaping_or_ambiguous_spelling_is_refused() {
        for name in [
            "",
            "/etc/passwd",
            "//server/share",
            "C:/Windows/evil.dll",
            "c:evil",
            "../evil",
            "a/../../evil",
            "a/./b",
            "a//b",
            "./a",
            "a\\..\\evil",
            "a\\b",
            "a\nb",
            "a\0b",
        ] {
            assert!(check(vec![file(name, 1)]).is_err(), "{name:?} was accepted");
        }
    }

    #[cfg(windows)]
    #[test]
    fn names_windows_would_reinterpret_are_refused() {
        for name in ["a.txt:stream", "trailing.", "trailing /x", "dir./x"] {
            assert!(check(vec![file(name, 1)]).is_err(), "{name:?} was accepted");
        }
    }

    #[test]
    fn a_repeated_name_is_refused() {
        let error = check(vec![file("a", 1), file("a", 1)]).unwrap_err();
        assert!(
            matches!(error, ArchiveError::ForbiddenMember { .. }),
            "{error:?}"
        );
        assert!(check(vec![directory("d"), directory("d/")]).is_err());
    }

    #[test]
    fn names_differing_only_in_case_are_refused_where_they_would_collide() {
        let result = check(vec![file("Readme.md", 1), file("README.md", 1)]);
        assert_eq!(result.is_err(), CASE_INSENSITIVE_NAMES);
    }

    #[test]
    fn a_name_cannot_be_both_a_file_and_a_folder() {
        assert!(check(vec![file("a", 1), file("a/b", 1)]).is_err());
        assert!(check(vec![file("a/b", 1), file("a", 1)]).is_err());
        assert!(check(vec![directory("a"), file("a", 1)]).is_err());
        assert!(check(vec![file("a/b/c", 1), directory("a/b")]).is_ok());
    }

    #[test]
    fn each_declared_limit_is_enforced_before_extraction() {
        let limits = ExtractLimits {
            max_total_bytes: 10,
            max_entry_bytes: 8,
            max_entries: 3,
            max_depth: 3,
        };
        let check = |members| ValidatedMembers::check(Path::new("b.rar"), members, limits);
        assert!(check(vec![file("a", 8), file("b", 2)]).is_ok());
        for members in [
            vec![file("a", 9)],
            vec![file("a", 6), file("b", 5)],
            vec![file("a", 0), file("b", 0), file("c", 0), file("d", 0)],
            vec![file("a/b/c/d", 0)],
        ] {
            let error = check(members).unwrap_err();
            assert!(
                matches!(error, ArchiveError::ExtractionTooLarge { .. }),
                "{error:?}"
            );
        }
    }
}
