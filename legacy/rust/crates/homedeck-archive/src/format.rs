//! [`ArchiveFormat`]: which container an archive is written as.
//!
//! Added 2026-07-30 (owner decision). **ZIP is the default everywhere**, so a config
//! that predates this choice keeps producing byte-for-byte what it produced before —
//! the split-set contract (invariant I5) is a ZIP contract and stays one unless a user
//! explicitly asks for something else.
//!
//! `rar` is written through an installed RAR tool (see [`crate::rar`]); without one it
//! is refused with instructions rather than silently replaced by another container.

use std::path::{Path, PathBuf};

use crate::error::{ArchiveError, Result};

#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum ArchiveFormat {
    #[default]
    Zip,
    SevenZip,
    /// Written by an installed RAR tool; see [`crate::rar`].
    Rar,
}

impl ArchiveFormat {
    /// Parses a `Config::archive_format` value. Anything unrecognised is [`Self::Zip`],
    /// matching how every other string field in `Config` normalizes.
    #[must_use]
    pub fn from_config_value(value: &str) -> Self {
        match value.trim().to_lowercase().as_str() {
            "7z" | "sevenzip" | "seven_zip" => Self::SevenZip,
            "rar" => Self::Rar,
            _ => Self::Zip,
        }
    }

    /// Guesses from a file name, for the places where the user names the file rather
    /// than the format (`homedeck sanitize --archive out.7z`). `None` when the
    /// extension says nothing, so the caller can fall back to its own default rather
    /// than have one chosen for it.
    #[must_use]
    pub fn from_path(path: &Path) -> Option<Self> {
        let extension = path.extension()?.to_string_lossy().to_lowercase();
        match extension.as_str() {
            "zip" => Some(Self::Zip),
            "7z" => Some(Self::SevenZip),
            "rar" => Some(Self::Rar),
            _ => None,
        }
    }

    /// The value as it appears in `Config`, in `--json` output and on the command line.
    #[must_use]
    pub fn as_str(self) -> &'static str {
        match self {
            Self::Zip => "zip",
            Self::SevenZip => "7z",
            Self::Rar => "rar",
        }
    }

    /// File extension, without the dot. Same string as [`Self::as_str`] today, kept as
    /// its own method so a format whose name and extension differ does not have to
    /// change every call site.
    #[must_use]
    pub fn extension(self) -> &'static str {
        self.as_str()
    }

    /// The check every writer runs before touching the filesystem. Returns the RAR
    /// tool for [`Self::Rar`], `None` for the built-in containers.
    pub fn ensure_available(self) -> Result<Option<PathBuf>> {
        match self {
            Self::Zip | Self::SevenZip => Ok(None),
            Self::Rar => crate::rar::RarAvailability::detect()
                .tool
                .map(Some)
                .ok_or(ArchiveError::RarToolMissing),
        }
    }

    /// The check a bundle-opening consumer can run before preparing anywhere to
    /// extract to: `.rar` is the one container whose reading needs an installed tool.
    /// ZIP, 7z and unrecognised extensions pass; reading them says the rest.
    pub fn ensure_readable(path: &Path) -> Result<()> {
        match Self::from_path(path) {
            Some(Self::Rar) if crate::rar::locate_reader_tool().is_none() => {
                Err(ArchiveError::RarToolMissing)
            }
            _ => Ok(()),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn config_values_round_trip() {
        for format in [
            ArchiveFormat::Zip,
            ArchiveFormat::SevenZip,
            ArchiveFormat::Rar,
        ] {
            assert_eq!(ArchiveFormat::from_config_value(format.as_str()), format);
        }
    }

    #[test]
    fn an_unrecognised_config_value_is_zip_not_a_failure() {
        // Same rule as every other string field in `Config`: normalize, do not reject.
        assert_eq!(
            ArchiveFormat::from_config_value("tar.gz"),
            ArchiveFormat::Zip
        );
        assert_eq!(ArchiveFormat::from_config_value(""), ArchiveFormat::Zip);
        assert_eq!(ArchiveFormat::default(), ArchiveFormat::Zip);
    }

    #[test]
    fn parsing_is_case_and_whitespace_insensitive() {
        assert_eq!(
            ArchiveFormat::from_config_value(" 7Z "),
            ArchiveFormat::SevenZip
        );
        assert_eq!(ArchiveFormat::from_config_value("RAR"), ArchiveFormat::Rar);
    }

    #[test]
    fn a_file_name_decides_the_format_when_it_says_anything() {
        assert_eq!(
            ArchiveFormat::from_path(Path::new("out.7z")),
            Some(ArchiveFormat::SevenZip)
        );
        assert_eq!(
            ArchiveFormat::from_path(Path::new("out.ZIP")),
            Some(ArchiveFormat::Zip)
        );
        assert_eq!(
            ArchiveFormat::from_path(Path::new("out.rar")),
            Some(ArchiveFormat::Rar)
        );
        // Says nothing — the caller keeps its own default rather than being given one.
        assert_eq!(ArchiveFormat::from_path(Path::new("out")), None);
        assert_eq!(ArchiveFormat::from_path(Path::new("out.tar")), None);
    }

    #[test]
    fn the_built_in_formats_need_no_tool() {
        assert_eq!(ArchiveFormat::Zip.ensure_available().unwrap(), None);
        assert_eq!(ArchiveFormat::SevenZip.ensure_available().unwrap(), None);
    }

    #[test]
    fn a_rar_bundle_is_readable_exactly_when_a_tool_is_installed() {
        let result = ArchiveFormat::ensure_readable(Path::new("bundle.rar"));
        assert_eq!(result.is_ok(), crate::rar::locate_reader_tool().is_some());
        if let Err(error) = result {
            assert!(matches!(error, ArchiveError::RarToolMissing), "{error:?}");
        }
    }

    #[test]
    fn the_other_containers_need_nothing_to_be_read() {
        for name in ["bundle.zip", "bundle.7z", "bundle", "bundle.bin"] {
            ArchiveFormat::ensure_readable(Path::new(name)).unwrap();
        }
    }

    /// The core's list must agree with this type, or the UI would offer a format the
    /// archiver cannot parse, or hide one it supports.
    #[test]
    fn the_core_valid_set_matches_this_type() {
        use homedeck_core::config::ARCHIVE_FORMATS;

        for name in ARCHIVE_FORMATS {
            assert_eq!(ArchiveFormat::from_config_value(name).as_str(), *name);
        }
    }
}
