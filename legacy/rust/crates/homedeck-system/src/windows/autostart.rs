//! The `Run` and `RunOnce` registry keys of the user and the machine, and the two
//! Startup folders, read only; and switching an entry of the user through the
//! `StartupApproved` records ([`approvals`]), the single place this module writes.
#![allow(unsafe_code)]

mod approvals;
mod registry;

use std::ffi::OsString;
use std::os::windows::ffi::OsStringExt;
use std::path::PathBuf;

use windows_sys::Win32::System::Com::CoTaskMemFree;
use windows_sys::Win32::System::Registry::{
    HKEY, HKEY_CURRENT_USER, HKEY_LOCAL_MACHINE, KEY_WOW64_32KEY, KEY_WOW64_64KEY, REG_EXPAND_SZ,
    REG_SAM_FLAGS, REG_SZ,
};
use windows_sys::Win32::UI::Shell::{
    FOLDERID_CommonStartup, FOLDERID_Startup, KF_FLAG_DONT_VERIFY, SHGetKnownFolderPath,
};
use windows_sys::core::GUID;

use self::registry::{Value, values};
use super::handle::os_error;
use crate::autostart::windows_toggle::{filetime_now, set_enabled};
use crate::autostart::windows_values::{registry_string, startup_approved};
use crate::autostart::{
    AutostartEntry, AutostartError, SCOPE_MACHINE, SCOPE_USER, ToggleBlock, directory_entries,
};
use crate::model::SystemError;

const SOURCE_RUN: &str = "registry_run";
const SOURCE_RUN_ONCE: &str = "registry_run_once";
const SOURCE_STARTUP_FOLDER: &str = "startup_folder";

const RUN_KEY: &str = r"Software\Microsoft\Windows\CurrentVersion\Run";
const RUN_ONCE_KEY: &str = r"Software\Microsoft\Windows\CurrentVersion\RunOnce";
const RUN_KEY_32: &str = r"Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Run";
const RUN_ONCE_KEY_32: &str = r"Software\WOW6432Node\Microsoft\Windows\CurrentVersion\RunOnce";
/// Where Task Manager and Settings record what the user switched off.
const APPROVED_KEY: &str = r"Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved";
const APPROVED_RUN: &str = "Run";
const APPROVED_RUN_32: &str = "Run32";
const APPROVED_FOLDER: &str = "StartupFolder";
const FOLDER_METADATA_FILE: &str = "desktop.ini";
const DEFAULT_VALUE_NAME: &str = "(Default)";

#[derive(Clone, Copy)]
struct Hive {
    key: HKEY,
    label: &'static str,
    scope: &'static str,
}

const USER: Hive = Hive {
    key: HKEY_CURRENT_USER,
    label: "HKCU",
    scope: SCOPE_USER,
};
const MACHINE: Hive = Hive {
    key: HKEY_LOCAL_MACHINE,
    label: "HKLM",
    scope: SCOPE_MACHINE,
};

struct RunKey {
    hive: Hive,
    path: &'static str,
    view: REG_SAM_FLAGS,
    /// The path as it is shown, which names the 32-bit branch explicitly.
    shown: &'static str,
    source: &'static str,
    /// The `StartupApproved` subkey that can disable these entries. `RunOnce` entries
    /// cannot be disabled.
    approval: Option<&'static str>,
}

const fn run(
    hive: Hive,
    view: REG_SAM_FLAGS,
    shown: &'static str,
    approval: &'static str,
) -> RunKey {
    RunKey {
        hive,
        path: RUN_KEY,
        view,
        shown,
        source: SOURCE_RUN,
        approval: Some(approval),
    }
}

const fn run_once(hive: Hive, view: REG_SAM_FLAGS, shown: &'static str) -> RunKey {
    RunKey {
        hive,
        path: RUN_ONCE_KEY,
        view,
        shown,
        source: SOURCE_RUN_ONCE,
        approval: None,
    }
}

/// `HKCU\Software` is shared between the 32 and 64-bit views; `HKLM\Software` is not.
const RUN_KEYS: [RunKey; 6] = [
    run(USER, KEY_WOW64_64KEY, RUN_KEY, APPROVED_RUN),
    run_once(USER, KEY_WOW64_64KEY, RUN_ONCE_KEY),
    run(MACHINE, KEY_WOW64_64KEY, RUN_KEY, APPROVED_RUN),
    run(MACHINE, KEY_WOW64_32KEY, RUN_KEY_32, APPROVED_RUN_32),
    run_once(MACHINE, KEY_WOW64_64KEY, RUN_ONCE_KEY),
    run_once(MACHINE, KEY_WOW64_32KEY, RUN_ONCE_KEY_32),
];

/// What the approval subkey says about each name; `None` if it cannot be read.
struct Approvals(Option<Vec<Value>>);

impl Approvals {
    fn read(hive: Hive, subkey: &str) -> Self {
        let path = format!("{APPROVED_KEY}\\{subkey}");
        // The entries are still worth listing when only their state is unreadable.
        Self(values(hive.key, &path, KEY_WOW64_64KEY).ok())
    }

    /// An entry without a record has never been switched off.
    fn enabled(&self, name: &str) -> Option<bool> {
        let records = self.0.as_ref()?;
        records
            .iter()
            .find(|record| record.name.eq_ignore_ascii_case(name))
            .map_or(Some(true), |record| startup_approved(&record.data))
    }
}

fn registry_entries(key: &RunKey) -> Result<Vec<AutostartEntry>, SystemError> {
    let approvals = key.approval.map(|subkey| Approvals::read(key.hive, subkey));
    let location = format!("{}\\{}", key.hive.label, key.shown);
    Ok(values(key.hive.key, key.path, key.view)?
        .into_iter()
        .filter(|value| matches!(value.kind, REG_SZ | REG_EXPAND_SZ))
        .filter_map(|value| {
            let command = registry_string(&value.data);
            let unnamed = value.name.is_empty();
            if unnamed && command.is_empty() {
                return None;
            }
            let enabled = approvals
                .as_ref()
                .map_or(Some(true), |approvals| approvals.enabled(&value.name));
            let mut entry = AutostartEntry::new(
                if unnamed {
                    DEFAULT_VALUE_NAME.to_owned()
                } else {
                    value.name
                },
                command,
                key.source,
                key.hive.scope,
                enabled,
                location.clone(),
            );
            if unnamed {
                entry.toggle_blocked = Some(ToggleBlock::Unsupported);
            }
            Some(entry)
        })
        .collect())
}

fn known_folder(id: &GUID) -> Result<PathBuf, SystemError> {
    let mut raw: *mut u16 = std::ptr::null_mut();
    // SAFETY: `id` is a valid GUID, a null token means the current user, and `raw` is a
    // valid out pointer.
    let status = unsafe {
        SHGetKnownFolderPath(
            id,
            KF_FLAG_DONT_VERIFY as u32,
            std::ptr::null_mut(),
            &mut raw,
        )
    };
    let path = (status >= 0 && !raw.is_null()).then(|| {
        let mut length = 0;
        // SAFETY: on success `raw` is a NUL-terminated UTF-16 string, so every unit up
        // to and including the terminator is readable.
        while unsafe { *raw.add(length) } != 0 {
            length += 1;
        }
        // SAFETY: the `length` units before the terminator were just read.
        let units = unsafe { std::slice::from_raw_parts(raw, length) };
        PathBuf::from(OsString::from_wide(units))
    });
    // SAFETY: the buffer must be freed whether or not the call succeeded; freeing null
    // is allowed.
    unsafe { CoTaskMemFree(raw.cast_const().cast()) };
    path.ok_or_else(|| SystemError::Os {
        call: "SHGetKnownFolderPath",
        source: os_error(status as u32),
    })
}

fn folder_entries(hive: Hive, folder: &GUID) -> Result<Vec<AutostartEntry>, SystemError> {
    let approvals = Approvals::read(hive, APPROVED_FOLDER);
    Ok(directory_entries(&known_folder(folder)?)?
        .into_iter()
        // The entry's own metadata: a link is listed as itself, never followed.
        .filter(|path| !path.symlink_metadata().is_ok_and(|entry| entry.is_dir()))
        .filter_map(|path| {
            let file = path.file_name()?.to_string_lossy().into_owned();
            if file.eq_ignore_ascii_case(FOLDER_METADATA_FILE) {
                return None;
            }
            let location = path.display().to_string();
            Some(AutostartEntry::new(
                path.file_stem()?.to_string_lossy().into_owned(),
                location.clone(),
                SOURCE_STARTUP_FOLDER,
                hive.scope,
                approvals.enabled(&file),
                location,
            ))
        })
        .collect())
}

pub(crate) fn autostart() -> Result<Vec<AutostartEntry>, SystemError> {
    let mut entries = Vec::new();
    for key in &RUN_KEYS {
        entries.extend(registry_entries(key)?);
    }
    entries.extend(folder_entries(USER, &FOLDERID_Startup)?);
    entries.extend(folder_entries(MACHINE, &FOLDERID_CommonStartup)?);
    Ok(entries)
}

pub(crate) fn set_autostart_enabled(
    entry: &AutostartEntry,
    enabled: bool,
) -> Result<(), AutostartError> {
    set_enabled(
        &approvals::Registry::user(APPROVED_KEY),
        entry,
        enabled,
        filetime_now(),
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn both_startup_folders_resolve_to_absolute_paths() {
        for folder in [&FOLDERID_Startup, &FOLDERID_CommonStartup] {
            let path = known_folder(folder).unwrap();
            assert!(path.is_absolute(), "{}", path.display());
            assert!(path.ends_with("Startup"), "{}", path.display());
        }
    }

    #[test]
    fn approval_records_match_names_ignoring_case() {
        let approvals = Approvals(Some(vec![Value {
            name: "OneDrive".to_owned(),
            kind: 3,
            data: vec![3, 0, 0, 0],
        }]));
        assert_eq!(approvals.enabled("onedrive"), Some(false));
        assert_eq!(approvals.enabled("other"), Some(true));
        assert_eq!(Approvals(None).enabled("other"), None);
    }
}
