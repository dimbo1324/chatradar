//! Switching a per-user Windows startup entry the way Task Manager does: a 12-byte record
//! under `Explorer\StartupApproved` that Explorer reads when it starts the entry. The
//! entry itself, in the `Run` key or the Startup folder, is never edited or removed.

use std::time::{SystemTime, UNIX_EPOCH};

use super::{AutostartEntry, AutostartError, SCOPE_USER, ToggleBlock};

pub(crate) const SUBKEY_RUN: &str = "Run";
pub(crate) const SUBKEY_STARTUP_FOLDER: &str = "StartupFolder";
const SOURCE_RUN: &str = "registry_run";
const SOURCE_STARTUP_FOLDER: &str = "startup_folder";
const USER_RUN_LOCATION: &str = r"HKCU\Software\Microsoft\Windows\CurrentVersion\Run";
const RECORD_LEN: usize = 12;
const ENABLED_FLAGS: u8 = 0x02;
const DISABLED_BIT: u8 = 0x01;
/// 100 ns ticks between 1601-01-01 and 1970-01-01.
const FILETIME_UNIX_EPOCH: u64 = 116_444_736_000_000_000;
const TICKS_PER_SECOND: u64 = 10_000_000;

/// Where the approval records live. The real one is the registry; tests use a map.
pub(crate) trait ApprovalStore {
    fn read(&self, subkey: &str, name: &str) -> Result<Option<Vec<u8>>, AutostartError>;
    fn write(&self, subkey: &str, name: &str, record: &[u8]) -> Result<(), AutostartError>;
}

/// The current time as a `FILETIME`.
pub(crate) fn filetime_now() -> u64 {
    let since_unix = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_or(0, |elapsed| elapsed.as_secs());
    FILETIME_UNIX_EPOCH.saturating_add(since_unix.saturating_mul(TICKS_PER_SECOND))
}

/// The record for the new state. Flag bits other than the low one are kept from the
/// record being replaced; a disabled record carries the time of the change and an
/// enabled one carries zeros, as Task Manager writes them.
pub(crate) fn approval_record(
    previous: Option<&[u8]>,
    enabled: bool,
    filetime: u64,
) -> [u8; RECORD_LEN] {
    let flags = previous
        .and_then(|bytes| bytes.first().copied())
        .unwrap_or(ENABLED_FLAGS);
    let mut record = [0u8; RECORD_LEN];
    if enabled {
        record[0] = flags & !DISABLED_BIT;
    } else {
        record[0] = flags | DISABLED_BIT;
        record[4..].copy_from_slice(&filetime.to_le_bytes());
    }
    record
}

fn file_name(location: &str) -> Option<&str> {
    location
        .rsplit(['/', '\\'])
        .next()
        .filter(|name| !name.is_empty())
}

/// The approval subkey and value name of an entry that may be switched.
fn approval_target(entry: &AutostartEntry) -> Result<(&'static str, &str), AutostartError> {
    let refused = AutostartError::NotToggleable(ToggleBlock::Unsupported);
    if entry.scope != SCOPE_USER {
        return Err(AutostartError::NotToggleable(ToggleBlock::MachineWide));
    }
    match entry.source.as_str() {
        SOURCE_RUN if entry.location == USER_RUN_LOCATION && !entry.name.is_empty() => {
            Ok((SUBKEY_RUN, entry.name.as_str()))
        }
        SOURCE_STARTUP_FOLDER => file_name(&entry.location)
            .map(|name| (SUBKEY_STARTUP_FOLDER, name))
            .ok_or(refused),
        _ => Err(refused),
    }
}

pub(crate) fn set_enabled(
    store: &dyn ApprovalStore,
    entry: &AutostartEntry,
    enabled: bool,
    filetime: u64,
) -> Result<(), AutostartError> {
    let (subkey, name) = approval_target(entry)?;
    let previous = store.read(subkey, name)?;
    store.write(
        subkey,
        name,
        &approval_record(previous.as_deref(), enabled, filetime),
    )
}

#[cfg(test)]
mod tests {
    use std::cell::RefCell;
    use std::collections::HashMap;

    use super::*;
    use crate::autostart::windows_values::startup_approved;

    #[derive(Default)]
    struct Fake(RefCell<HashMap<(String, String), Vec<u8>>>);

    impl ApprovalStore for Fake {
        fn read(&self, subkey: &str, name: &str) -> Result<Option<Vec<u8>>, AutostartError> {
            let key = (subkey.to_owned(), name.to_owned());
            Ok(self.0.borrow().get(&key).cloned())
        }

        fn write(&self, subkey: &str, name: &str, record: &[u8]) -> Result<(), AutostartError> {
            let key = (subkey.to_owned(), name.to_owned());
            self.0.borrow_mut().insert(key, record.to_vec());
            Ok(())
        }
    }

    fn entry(source: &str, scope: &str, name: &str, location: &str) -> AutostartEntry {
        AutostartEntry::new(
            name.to_owned(),
            "app.exe".to_owned(),
            source,
            scope,
            Some(true),
            location.to_owned(),
        )
    }

    fn run_entry(name: &str) -> AutostartEntry {
        entry("registry_run", "user", name, USER_RUN_LOCATION)
    }

    #[test]
    fn records_match_what_task_manager_writes() {
        assert_eq!(
            approval_record(None, true, 0),
            [2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0]
        );
        let time = 0x01DD_4217_F8F4_1180u64;
        assert_eq!(
            approval_record(None, false, time),
            [3, 0, 0, 0, 0x80, 0x11, 0xF4, 0xF8, 0x17, 0x42, 0xDD, 0x01]
        );
        assert_eq!(approval_record(Some(&[7, 9, 9, 9]), true, time)[0], 6);
        assert_eq!(approval_record(Some(&[6]), false, time)[0], 7);
        assert_eq!(
            startup_approved(&approval_record(None, false, time)),
            Some(false)
        );
        assert_eq!(
            startup_approved(&approval_record(None, true, time)),
            Some(true)
        );
    }

    #[test]
    fn the_clock_is_a_filetime_after_2020() {
        assert!(filetime_now() > 132_223_104_000_000_000);
    }

    #[test]
    fn a_run_entry_round_trips_through_its_record() {
        let store = Fake::default();
        let entry = run_entry("Updater");
        set_enabled(&store, &entry, false, 42).unwrap();
        let record = store.read("Run", "Updater").unwrap().unwrap();
        assert_eq!(startup_approved(&record), Some(false));
        assert_eq!(record.len(), 12);
        set_enabled(&store, &entry, true, 43).unwrap();
        let record = store.read("Run", "Updater").unwrap().unwrap();
        assert_eq!(startup_approved(&record), Some(true));
        assert_eq!(&record[4..], [0; 8]);
    }

    #[test]
    fn a_startup_folder_entry_is_keyed_by_its_file_name() {
        let store = Fake::default();
        let location =
            r"C:\Users\me\AppData\Roaming\Microsoft\Windows\Start Menu\Programs\Startup\Tool.lnk";
        let entry = entry("startup_folder", "user", "Tool", location);
        set_enabled(&store, &entry, false, 1).unwrap();
        assert!(store.read("StartupFolder", "Tool.lnk").unwrap().is_some());
        assert!(store.read("Run", "Tool").unwrap().is_none());
    }

    #[test]
    fn nothing_outside_the_user_run_key_and_folder_is_written() {
        let store = Fake::default();
        let refused = [
            entry(
                "registry_run",
                "machine",
                "A",
                r"HKLM\Software\Microsoft\Windows\CurrentVersion\Run",
            ),
            entry("registry_run", "user", "A", r"HKCU\Software\Elsewhere\Run"),
            entry(
                "registry_run_once",
                "user",
                "A",
                r"HKCU\Software\Microsoft\Windows\CurrentVersion\RunOnce",
            ),
            entry("registry_run", "user", "", USER_RUN_LOCATION),
            entry(
                "startup_folder",
                "machine",
                "A",
                r"C:\ProgramData\Startup\a.lnk",
            ),
            entry("systemd_user", "user", "a", "x"),
        ];
        for entry in &refused {
            let error = set_enabled(&store, entry, false, 1).unwrap_err();
            assert_eq!(error.code(), "not_toggleable", "{entry:?}");
        }
        assert!(store.0.borrow().is_empty());
    }

    #[test]
    fn an_existing_variant_flag_survives_the_round_trip() {
        let store = Fake::default();
        store
            .write("Run", "Odd", &[6, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0])
            .unwrap();
        let entry = run_entry("Odd");
        set_enabled(&store, &entry, false, 9).unwrap();
        assert_eq!(store.read("Run", "Odd").unwrap().unwrap()[0], 7);
        set_enabled(&store, &entry, true, 9).unwrap();
        assert_eq!(store.read("Run", "Odd").unwrap().unwrap()[0], 6);
    }
}
