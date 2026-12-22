use std::path::Path;

use crate::error::{ArchiveError, Result};

const GIB: u64 = 1024 * 1024 * 1024;
const DEFAULT_MAX_TOTAL_BYTES: u64 = 8 * GIB;
const DEFAULT_MAX_ENTRY_BYTES: u64 = 2 * GIB;
const DEFAULT_MAX_ENTRIES: usize = 200_000;
/// Deeper than any real project: the deepest thing a bundle legitimately carries is a
/// `node_modules` tree, and those are tens of levels, not hundreds.
const DEFAULT_MAX_DEPTH: usize = 64;

/// What an archive is allowed to expand into.
///
/// ## Why this exists
///
/// `homedeck verify` is the one command whose input is untrusted by design — it re-scans
/// a bundle its user *received*. Extraction streamed every member with no ceiling, so an
/// archive of a few kilobytes could expand to fill the disk. Path traversal was already
/// handled; sheer volume was not.
///
/// ## Why the declared size is not the check
///
/// A zip's header states each member's uncompressed size, and that number is written by
/// whoever built the archive — that is, by the attacker. It is used below only as a
/// cheap early refusal. The ceiling that matters is enforced on the bytes actually
/// written, by reading each member through a limited reader.
///
/// The defaults are deliberately generous: a real bundle carries a copy of a project and
/// a full text dump of it, and refusing a legitimate export would be a worse failure
/// than the one being prevented. A caller with a different tolerance passes its own.
#[derive(Debug, Clone, Copy)]
pub struct ExtractLimits {
    /// Across the whole archive.
    pub max_total_bytes: u64,
    /// For any single member.
    pub max_entry_bytes: u64,
    /// Members, of any size. Guards the other shape of the same attack: millions of
    /// empty files, which costs inodes and time rather than bytes.
    pub max_entries: usize,
    /// Path segments in one member's name. A member called `a/a/…/a/f.txt` costs almost
    /// nothing to send and creates an arbitrarily deep tree on disk, which is a stack
    /// overflow in whatever walks it afterwards — `homedeck verify` walks it immediately.
    /// Bytes and member counts do not see this shape at all.
    pub max_depth: usize,
}

impl Default for ExtractLimits {
    fn default() -> Self {
        Self {
            max_total_bytes: DEFAULT_MAX_TOTAL_BYTES,
            max_entry_bytes: DEFAULT_MAX_ENTRY_BYTES,
            max_entries: DEFAULT_MAX_ENTRIES,
            max_depth: DEFAULT_MAX_DEPTH,
        }
    }
}

impl ExtractLimits {
    pub(super) fn exceeded(archive: &Path, limit: &'static str, allowed: String) -> ArchiveError {
        ArchiveError::ExtractionTooLarge {
            archive: archive.to_path_buf(),
            limit,
            allowed,
        }
    }

    pub(super) fn budget(self) -> ExtractBudget {
        ExtractBudget {
            limits: self,
            spent_bytes: 0,
            spent_entries: 0,
        }
    }

    /// How many bytes to read from one member: one past the ceiling, so a member that
    /// yields it is over the limit however its header described itself.
    pub(super) fn entry_allowance(self) -> u64 {
        self.max_entry_bytes.saturating_add(1)
    }

    pub(super) fn check_entry_bytes(self, archive: &Path, bytes: u64) -> Result<()> {
        if bytes > self.max_entry_bytes {
            return Err(Self::exceeded(
                archive,
                "per-member",
                self.max_entry_bytes.to_string(),
            ));
        }
        Ok(())
    }

    pub(super) fn check_depth(self, archive: &Path, member_name: &str) -> Result<()> {
        if Path::new(member_name).components().count() > self.max_depth {
            return Err(Self::exceeded(
                archive,
                "member-depth",
                self.max_depth.to_string(),
            ));
        }
        Ok(())
    }
}

/// What an [`ExtractLimits`] has left, carried **across** archives.
///
/// A split bundle is one logical archive delivered as many files, so its budget has to
/// be one too. Extracting each part with a fresh `ExtractLimits::default()` meant a
/// 50-part set could expand to 400 GiB with every individual call comfortably "within
/// budget" — the zip-bomb ceiling simply did not apply to the composite form.
#[derive(Debug)]
pub(super) struct ExtractBudget {
    pub(super) limits: ExtractLimits,
    spent_bytes: u64,
    spent_entries: usize,
}

impl ExtractBudget {
    /// Claims `count` members up front, before anything is read.
    pub(super) fn take_entries(&mut self, archive: &Path, count: usize) -> Result<()> {
        self.spent_entries = self.spent_entries.saturating_add(count);
        if self.spent_entries > self.limits.max_entries {
            return Err(ExtractLimits::exceeded(
                archive,
                "member-count",
                self.limits.max_entries.to_string(),
            ));
        }
        Ok(())
    }

    /// Charges bytes actually written to disk — never a size a header claimed.
    pub(super) fn take_bytes(&mut self, archive: &Path, written: u64) -> Result<()> {
        self.spent_bytes = self.spent_bytes.saturating_add(written);
        if self.spent_bytes > self.limits.max_total_bytes {
            return Err(ExtractLimits::exceeded(
                archive,
                "total-size",
                self.limits.max_total_bytes.to_string(),
            ));
        }
        Ok(())
    }
}
