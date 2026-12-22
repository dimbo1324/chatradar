//! Crate-wide error type and `Result` alias.

use std::path::PathBuf;

#[derive(Debug, thiserror::Error)]
pub enum ArchiveError {
    #[error("cannot read {path}: {source}")]
    Read {
        path: PathBuf,
        #[source]
        source: std::io::Error,
    },

    #[error("cannot write {path}: {source}")]
    Write {
        path: PathBuf,
        #[source]
        source: std::io::Error,
    },

    #[error("cannot walk {path}: {source}")]
    Walk {
        path: PathBuf,
        #[source]
        source: walkdir::Error,
    },

    #[error("zip error for {path}: {source}")]
    Zip {
        path: PathBuf,
        #[source]
        source: zip::result::ZipError,
    },

    #[error("cannot serialize archive report: {0}")]
    Serialize(#[from] serde_json::Error),

    #[error("7z error for {path}: {source}")]
    SevenZip {
        path: PathBuf,
        #[source]
        source: sevenz_rust2::Error,
    },

    /// RAR was asked for and no RAR tool is installed. The message says how to get one,
    /// because RAR can be neither written nor read without it (see `crate::rar`).
    #[error(
        "RAR needs a RARLAB command-line tool: install WinRAR on Windows or rar/unrar \
         on Linux/macOS, or point HOMEDECK_RAR at the executable. Zip and 7z need nothing."
    )]
    RarToolMissing,

    #[error("cannot run the RAR tool {tool}: {source}")]
    RarLaunch {
        tool: PathBuf,
        #[source]
        source: std::io::Error,
    },

    #[error("the RAR tool failed (exit code {code:?}): {stderr}")]
    RarFailed { code: Option<i32>, stderr: String },

    #[error("unsafe archive member path: {member}")]
    UnsafeMemberPath { member: String },

    /// The archive expands past what a caller allowed. A distinct variant, and one that
    /// names the ceiling: a refusal a user cannot act on is barely better than the
    /// failure it prevented.
    #[error(
        "{archive} expands past the {limit} limit of {allowed}; extraction stopped. \
         A bundle this large is either not a homedeck bundle or is deliberately \
         oversized."
    )]
    ExtractionTooLarge {
        archive: PathBuf,
        limit: &'static str,
        allowed: String,
    },

    /// The caller cancelled mid-archive. A distinct variant rather than a generic
    /// failure because the caller must be able to tell "you stopped this" from
    /// "something broke", and report it as neither an error nor a success.
    #[error("archiving was cancelled")]
    Cancelled,

    /// A member refused for what it is rather than for where it points: a link, a
    /// duplicate or ambiguous name, a stream attached to another file.
    #[error("refusing archive member {member}: {reason}")]
    ForbiddenMember {
        member: String,
        reason: &'static str,
    },

    #[error("{archive} is encrypted; homedeck does not ask for archive passwords")]
    Encrypted { archive: PathBuf },

    /// Malformed, truncated, or built with a feature this build does not read.
    #[error("cannot read {archive}: {reason}")]
    Unreadable { archive: PathBuf, reason: String },
}

pub type Result<T> = std::result::Result<T, ArchiveError>;
