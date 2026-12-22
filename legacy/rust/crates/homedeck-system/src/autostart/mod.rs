//! What the system starts on its own, and the one change allowed to it: switching an
//! entry of the current user off or on ([`verify_autostart`]). Nothing is ever deleted.

#[cfg(any(target_os = "macos", test))]
mod bplist;
#[cfg(any(target_os = "linux", test))]
mod desktop_entry;
#[cfg(any(target_os = "macos", test))]
pub(crate) mod launchd;
#[cfg(any(target_os = "macos", test))]
pub(crate) mod launchd_toggle;
#[cfg(any(target_os = "macos", test))]
mod plist;
mod toggle;
#[cfg(any(windows, test))]
pub(crate) mod windows_toggle;
#[cfg(any(windows, test))]
pub(crate) mod windows_values;
#[cfg(any(target_os = "linux", test))]
pub(crate) mod xdg;
#[cfg(any(target_os = "linux", test))]
pub(crate) mod xdg_toggle;

pub use toggle::{
    AutostartChange, AutostartError, AutostartRef, ToggleBlock, VerifiedAutostart, verify_autostart,
};

use std::fs;
use std::io;
use std::path::{Path, PathBuf};

use serde::Serialize;

use crate::model::SystemError;
use crate::platform;

pub(crate) const SCOPE_USER: &str = "user";
pub(crate) const SCOPE_MACHINE: &str = "machine";

#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub struct AutostartEntry {
    pub name: String,
    /// Exactly as configured, so it may contain secrets: redact it before showing,
    /// storing or logging it. Empty when the definition could not be read.
    pub command: String,
    /// `registry_run`, `registry_run_once`, `startup_folder`, `launch_agent`,
    /// `launch_daemon`, `xdg_autostart` or `systemd_user`.
    pub source: String,
    /// `user` or `machine`.
    pub scope: String,
    /// `None` when the system's answer is not available.
    pub enabled: Option<bool>,
    /// The registry key or the file that defines the entry.
    pub location: String,
    /// Whether [`verify_autostart`] would accept this entry; see `toggle_blocked`.
    pub can_toggle: bool,
    /// Why `can_toggle` is `false`.
    pub toggle_blocked: Option<ToggleBlock>,
    /// Identifies what was read (name, location and command), so that a later change of
    /// the entry is noticed. Not a secret-free value: never log it next to a command.
    pub fingerprint: String,
}

impl AutostartEntry {
    pub(crate) fn new(
        name: String,
        command: String,
        source: &str,
        scope: &str,
        enabled: Option<bool>,
        location: String,
    ) -> Self {
        Self {
            name,
            command,
            source: source.to_owned(),
            scope: scope.to_owned(),
            enabled,
            location,
            can_toggle: true,
            toggle_blocked: None,
            fingerprint: String::new(),
        }
    }
}

/// Every autostart entry visible to the current user, sorted by scope, source, name and
/// location.
pub fn list_autostart() -> Result<Vec<AutostartEntry>, SystemError> {
    list_with(crate::is_elevated())
}

/// [`list_autostart`] with the elevation rule given rather than asked for.
pub(crate) fn list_with(elevated: bool) -> Result<Vec<AutostartEntry>, SystemError> {
    let mut entries = platform::autostart()?;
    toggle::finish(&mut entries, elevated);
    sort(&mut entries);
    Ok(entries)
}

fn sort(entries: &mut [AutostartEntry]) {
    entries.sort_by(|left, right| {
        (&left.scope, &left.source, &left.name, &left.location).cmp(&(
            &right.scope,
            &right.source,
            &right.name,
            &right.location,
        ))
    });
}

/// The entries of a directory, sorted by name; a directory that does not exist is empty.
pub(crate) fn directory_entries(directory: &Path) -> Result<Vec<PathBuf>, SystemError> {
    let error = |source| SystemError::Io {
        path: directory.display().to_string(),
        source,
    };
    let reader = match fs::read_dir(directory) {
        Ok(reader) => reader,
        Err(missing)
            if matches!(
                missing.kind(),
                io::ErrorKind::NotFound | io::ErrorKind::NotADirectory
            ) =>
        {
            return Ok(Vec::new());
        }
        Err(source) => return Err(error(source)),
    };
    let mut paths = reader
        .map(|entry| entry.map(|entry| entry.path()))
        .collect::<io::Result<Vec<_>>>()
        .map_err(error)?;
    paths.sort();
    Ok(paths)
}

/// Autostart definitions are a few kilobytes; anything larger is not one worth reading.
#[cfg(any(unix, test))]
const MAX_DEFINITION_BYTES: u64 = 1024 * 1024;

/// The content of a regular file of reasonable size. `None` for anything else, symbolic
/// links included, which are never followed.
#[cfg(any(unix, test))]
pub(crate) fn read_definition(path: &Path) -> Option<Vec<u8>> {
    use std::io::Read;

    let metadata = fs::symlink_metadata(path).ok()?;
    if !metadata.is_file() || metadata.len() > MAX_DEFINITION_BYTES {
        return None;
    }
    let mut content = Vec::new();
    fs::File::open(path)
        .ok()?
        .take(MAX_DEFINITION_BYTES)
        .read_to_end(&mut content)
        .ok()?;
    Some(content)
}

#[cfg(test)]
mod tests {
    use super::*;

    const SOURCES: [&str; 7] = [
        "registry_run",
        "registry_run_once",
        "startup_folder",
        "launch_agent",
        "launch_daemon",
        "xdg_autostart",
        "systemd_user",
    ];

    fn entry(scope: &str, source: &str, name: &str) -> AutostartEntry {
        AutostartEntry::new(
            name.to_owned(),
            String::new(),
            source,
            scope,
            None,
            String::new(),
        )
    }

    #[test]
    fn entries_sort_by_scope_source_and_name() {
        let mut entries = vec![
            entry(SCOPE_USER, "xdg_autostart", "b"),
            entry(SCOPE_MACHINE, "xdg_autostart", "z"),
            entry(SCOPE_USER, "xdg_autostart", "a"),
            entry(SCOPE_USER, "systemd_user", "c"),
        ];
        sort(&mut entries);
        let names: Vec<_> = entries.iter().map(|e| e.name.as_str()).collect();
        assert_eq!(names, ["z", "c", "a", "b"]);
    }

    #[test]
    fn a_missing_directory_is_empty_and_only_small_regular_files_are_read() {
        let directory = tempfile::tempdir().unwrap();
        let missing = directory.path().join("missing");
        assert!(directory_entries(&missing).unwrap().is_empty());

        let small = directory.path().join("small");
        fs::write(&small, b"abc").unwrap();
        let large = directory.path().join("large");
        fs::write(&large, vec![0u8; MAX_DEFINITION_BYTES as usize + 1]).unwrap();
        assert_eq!(read_definition(&small).as_deref(), Some(&b"abc"[..]));
        assert_eq!(read_definition(&large), None);
        assert_eq!(read_definition(directory.path()), None);
        assert_eq!(read_definition(&missing), None);
        assert_eq!(directory_entries(directory.path()).unwrap(), [large, small]);
    }

    #[cfg(unix)]
    #[test]
    fn a_symlinked_definition_is_not_followed() {
        let directory = tempfile::tempdir().unwrap();
        let target = directory.path().join("target");
        fs::write(&target, b"abc").unwrap();
        let link = directory.path().join("link");
        std::os::unix::fs::symlink(&target, &link).unwrap();
        assert_eq!(read_definition(&link), None);
    }

    #[test]
    fn an_entry_serializes_with_the_contract_field_names() {
        let json = serde_json::to_value(entry(SCOPE_USER, "registry_run", "n")).unwrap();
        let mut keys: Vec<_> = json.as_object().unwrap().keys().cloned().collect();
        keys.sort();
        assert_eq!(
            keys,
            [
                "can_toggle",
                "command",
                "enabled",
                "fingerprint",
                "location",
                "name",
                "scope",
                "source",
                "toggle_blocked"
            ]
        );
    }

    #[test]
    fn the_host_listing_succeeds_and_uses_only_contract_values() {
        for entry in list_autostart().unwrap() {
            assert!(SOURCES.contains(&entry.source.as_str()), "{}", entry.source);
            assert!([SCOPE_USER, SCOPE_MACHINE].contains(&entry.scope.as_str()));
            assert!(!entry.location.is_empty());
        }
    }
}
