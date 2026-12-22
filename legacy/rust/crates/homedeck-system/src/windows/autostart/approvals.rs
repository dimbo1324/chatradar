//! The `StartupApproved` records of the current user: the one registry location homedeck
//! writes, one 12-byte `REG_BINARY` value at a time.
#![allow(unsafe_code)]

use windows_sys::Win32::Foundation::{ERROR_FILE_NOT_FOUND, ERROR_MORE_DATA, ERROR_SUCCESS};
use windows_sys::Win32::System::Registry::{
    HKEY, HKEY_CURRENT_USER, KEY_READ, KEY_SET_VALUE, KEY_WOW64_64KEY, REG_BINARY,
    REG_OPTION_NON_VOLATILE, RegCloseKey, RegCreateKeyExW, RegOpenKeyExW, RegQueryValueExW,
    RegSetValueExW,
};

use crate::autostart::AutostartError;
use crate::autostart::windows_toggle::ApprovalStore;
use crate::windows::handle::{os_error, wide};

/// No approval record is larger than this; a value that is must not be trusted.
const MAX_RECORD_BYTES: usize = 4096;

pub(super) struct Registry {
    root: HKEY,
    base: String,
}

impl Registry {
    pub(super) fn user(base: &str) -> Self {
        Self {
            root: HKEY_CURRENT_USER,
            base: base.to_owned(),
        }
    }

    fn path(&self, subkey: &str) -> Vec<u16> {
        wide(&format!("{}\\{subkey}", self.base))
    }
}

fn error(call: &'static str, code: u32) -> AutostartError {
    AutostartError::Os {
        call,
        source: os_error(code),
    }
}

struct Key(HKEY);

impl Drop for Key {
    fn drop(&mut self) {
        // SAFETY: `self.0` was returned by a successful open or create call and is
        // closed only here.
        unsafe {
            RegCloseKey(self.0);
        }
    }
}

impl ApprovalStore for Registry {
    fn read(&self, subkey: &str, name: &str) -> Result<Option<Vec<u8>>, AutostartError> {
        let path = self.path(subkey);
        let mut key: HKEY = std::ptr::null_mut();
        // SAFETY: `self.root` is a predefined key, `path` is NUL-terminated and `key` is
        // a valid out pointer.
        let status = unsafe {
            RegOpenKeyExW(
                self.root,
                path.as_ptr(),
                0,
                KEY_READ | KEY_WOW64_64KEY,
                &mut key,
            )
        };
        match status {
            ERROR_SUCCESS => {}
            ERROR_FILE_NOT_FOUND => return Ok(None),
            code => return Err(error("RegOpenKeyExW", code)),
        }
        let key = Key(key);
        let name = wide(name);
        let mut data = vec![0u8; 64];
        loop {
            let mut length = u32::try_from(data.len()).unwrap_or(u32::MAX);
            let mut kind = 0;
            // SAFETY: `key` is open; `name` is NUL-terminated; `data` holds `length`
            // bytes; the reserved pointer is null as required.
            let status = unsafe {
                RegQueryValueExW(
                    key.0,
                    name.as_ptr(),
                    std::ptr::null(),
                    &mut kind,
                    data.as_mut_ptr(),
                    &mut length,
                )
            };
            match status {
                ERROR_SUCCESS => {
                    data.truncate(length as usize);
                    return Ok((kind == REG_BINARY).then_some(data));
                }
                ERROR_FILE_NOT_FOUND => return Ok(None),
                ERROR_MORE_DATA if (length as usize) <= MAX_RECORD_BYTES => {
                    data.resize(length as usize, 0);
                }
                ERROR_MORE_DATA => return Ok(None),
                code => return Err(error("RegQueryValueExW", code)),
            }
        }
    }

    fn write(&self, subkey: &str, name: &str, record: &[u8]) -> Result<(), AutostartError> {
        let path = self.path(subkey);
        let mut key: HKEY = std::ptr::null_mut();
        // SAFETY: `self.root` is a predefined key, `path` is NUL-terminated, the class,
        // security attributes and disposition pointers may be null, and `key` is a valid
        // out pointer.
        let status = unsafe {
            RegCreateKeyExW(
                self.root,
                path.as_ptr(),
                0,
                std::ptr::null(),
                REG_OPTION_NON_VOLATILE,
                KEY_SET_VALUE | KEY_WOW64_64KEY,
                std::ptr::null(),
                &mut key,
                std::ptr::null_mut(),
            )
        };
        if status != ERROR_SUCCESS {
            return Err(error("RegCreateKeyExW", status));
        }
        let key = Key(key);
        let name = wide(name);
        let length = u32::try_from(record.len()).unwrap_or(u32::MAX);
        // SAFETY: `key` is open for writing values; `name` is NUL-terminated; `record`
        // is `length` readable bytes.
        let status =
            unsafe { RegSetValueExW(key.0, name.as_ptr(), 0, REG_BINARY, record.as_ptr(), length) };
        if status == ERROR_SUCCESS {
            Ok(())
        } else {
            Err(error("RegSetValueExW", status))
        }
    }
}

#[cfg(test)]
mod tests {
    use windows_sys::Win32::System::Registry::{REG_SZ, RegDeleteTreeW, RegDeleteValueW};

    use super::*;
    use crate::autostart::windows_toggle::{approval_record, filetime_now};

    struct ThrowawayKey(String);

    impl ThrowawayKey {
        fn new(tag: &str) -> Self {
            Self(format!(
                r"Software\homedeck-test-{tag}-{}",
                std::process::id()
            ))
        }
    }

    impl Drop for ThrowawayKey {
        fn drop(&mut self) {
            let path = wide(&self.0);
            // SAFETY: a predefined key and a NUL-terminated path; only the key this
            // test created is removed.
            unsafe {
                RegDeleteTreeW(HKEY_CURRENT_USER, path.as_ptr());
            }
        }
    }

    #[test]
    fn a_record_written_to_a_throwaway_key_reads_back_and_a_missing_one_is_none() {
        let throwaway = ThrowawayKey::new("approvals");
        let registry = Registry::user(&throwaway.0);
        assert_eq!(registry.read("Run", "Value").unwrap(), None);

        let record = approval_record(None, false, filetime_now());
        registry.write("Run", "Value", &record).unwrap();
        assert_eq!(
            registry.read("Run", "Value").unwrap().as_deref(),
            Some(&record[..])
        );
        assert_eq!(registry.read("Run", "Other").unwrap(), None);

        let enabled = approval_record(Some(&record), true, 0);
        registry.write("Run", "Value", &enabled).unwrap();
        assert_eq!(
            registry.read("Run", "Value").unwrap().as_deref(),
            Some(&enabled[..])
        );
    }

    /// Needs the real per-user `Run` key, so it only runs on request:
    /// `cargo test -p homedeck-system -- --ignored dummy_run_value`. It creates its own
    /// dummy value, switches it off and on through the public API, and removes
    /// everything it created, whatever happens.
    #[test]
    #[ignore = "writes to the real HKCU Run and StartupApproved keys"]
    fn a_dummy_run_value_is_switched_off_and_on_through_the_public_api() {
        use crate::{AutostartRef, list_autostart, verify_autostart};

        const RUN: &str = r"Software\Microsoft\Windows\CurrentVersion\Run";
        const APPROVED_RUN: &str =
            r"Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run";

        struct Cleanup(String);
        impl Drop for Cleanup {
            fn drop(&mut self) {
                for path in [RUN, APPROVED_RUN] {
                    let key = wide(path);
                    let name = wide(&self.0);
                    let mut handle: HKEY = std::ptr::null_mut();
                    // SAFETY: predefined key, NUL-terminated strings, valid out pointer;
                    // only the value this test created is deleted.
                    unsafe {
                        if RegOpenKeyExW(
                            HKEY_CURRENT_USER,
                            key.as_ptr(),
                            0,
                            KEY_SET_VALUE | KEY_WOW64_64KEY,
                            &mut handle,
                        ) == ERROR_SUCCESS
                        {
                            RegDeleteValueW(handle, name.as_ptr());
                            RegCloseKey(handle);
                        }
                    }
                }
            }
        }

        let name = format!("homedeck-test-dummy-{}", std::process::id());
        let _cleanup = Cleanup(name.clone());
        let command = wide(r"C:\homedeck-test\does-not-exist.exe --dummy");
        let key = wide(RUN);
        let value = wide(&name);
        let mut handle: HKEY = std::ptr::null_mut();
        // SAFETY: predefined key, NUL-terminated strings; `command` is the UTF-16 data
        // with its terminator, passed with its byte length.
        unsafe {
            assert_eq!(
                RegOpenKeyExW(
                    HKEY_CURRENT_USER,
                    key.as_ptr(),
                    0,
                    KEY_SET_VALUE | KEY_WOW64_64KEY,
                    &mut handle
                ),
                ERROR_SUCCESS
            );
            let status = RegSetValueExW(
                handle,
                value.as_ptr(),
                0,
                REG_SZ,
                command.as_ptr().cast(),
                (command.len() * 2) as u32,
            );
            RegCloseKey(handle);
            assert_eq!(status, ERROR_SUCCESS);
        }

        let find = || {
            list_autostart()
                .unwrap()
                .into_iter()
                .find(|entry| entry.name == name)
                .expect("the dummy entry is listed")
        };
        let listed = find();
        assert_eq!(listed.enabled, Some(true));
        assert!(listed.can_toggle, "{listed:?} (is this session elevated?)");

        let off = verify_autostart(&AutostartRef::from(&listed))
            .unwrap()
            .set_enabled(false)
            .unwrap();
        assert!(off.changed);
        assert_eq!(find().enabled, Some(false));

        let relisted = find();
        let on = verify_autostart(&AutostartRef::from(&relisted))
            .unwrap()
            .set_enabled(true)
            .unwrap();
        assert!(on.changed);
        assert_eq!(find().enabled, Some(true));
    }
}
