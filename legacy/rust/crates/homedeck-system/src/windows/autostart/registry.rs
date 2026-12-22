//! Enumerating the values of one registry key, with read access only.
#![allow(unsafe_code)]

use windows_sys::Win32::Foundation::{
    ERROR_FILE_NOT_FOUND, ERROR_MORE_DATA, ERROR_NO_MORE_ITEMS, ERROR_SUCCESS,
};
use windows_sys::Win32::System::Registry::{
    HKEY, KEY_READ, REG_SAM_FLAGS, RegCloseKey, RegEnumValueW, RegOpenKeyExW,
};

use crate::model::SystemError;
use crate::windows::handle::{os_error, wide};

/// The longest value name the registry allows, plus its terminator.
const NAME_CAPACITY: usize = 16_384;
const INITIAL_DATA_BYTES: usize = 4 * 1024;
/// No autostart command comes near this; a larger value is listed without its data.
const MAX_DATA_BYTES: usize = 1024 * 1024;

#[derive(Debug, Clone, PartialEq, Eq)]
pub(super) struct Value {
    pub(super) name: String,
    pub(super) kind: u32,
    pub(super) data: Vec<u8>,
}

struct OpenKey(HKEY);

impl Drop for OpenKey {
    fn drop(&mut self) {
        // SAFETY: `self.0` was returned by a successful `RegOpenKeyExW` and is closed
        // only here.
        unsafe {
            RegCloseKey(self.0);
        }
    }
}

fn error(call: &'static str, code: u32) -> SystemError {
    SystemError::Os {
        call,
        source: os_error(code),
    }
}

/// `None` if the key does not exist.
fn open(root: HKEY, path: &str, view: REG_SAM_FLAGS) -> Result<Option<OpenKey>, SystemError> {
    let path = wide(path);
    let mut key: HKEY = std::ptr::null_mut();
    // SAFETY: `root` is a predefined key, `path` is NUL-terminated and `key` is a valid
    // out pointer.
    let status = unsafe { RegOpenKeyExW(root, path.as_ptr(), 0, KEY_READ | view, &mut key) };
    match status {
        ERROR_SUCCESS => Ok(Some(OpenKey(key))),
        ERROR_FILE_NOT_FOUND => Ok(None),
        code => Err(error("RegOpenKeyExW", code)),
    }
}

/// The values of a key; a missing key has none.
pub(super) fn values(
    root: HKEY,
    path: &str,
    view: REG_SAM_FLAGS,
) -> Result<Vec<Value>, SystemError> {
    let Some(key) = open(root, path, view)? else {
        return Ok(Vec::new());
    };
    let mut name = vec![0u16; NAME_CAPACITY];
    let mut data = vec![0u8; INITIAL_DATA_BYTES];
    let mut values = Vec::new();
    let mut index = 0;
    loop {
        let mut name_length = NAME_CAPACITY as u32;
        let mut data_length = u32::try_from(data.len()).unwrap_or(u32::MAX);
        let mut kind = 0;
        // SAFETY: `key` is open; `name` and `data` hold the number of units and bytes
        // passed in the in/out lengths; the reserved pointer is null as required.
        let status = unsafe {
            RegEnumValueW(
                key.0,
                index,
                name.as_mut_ptr(),
                &mut name_length,
                std::ptr::null(),
                &mut kind,
                data.as_mut_ptr(),
                &mut data_length,
            )
        };
        match status {
            ERROR_SUCCESS => values.push(Value {
                name: String::from_utf16_lossy(
                    name.get(..name_length as usize).unwrap_or_default(),
                ),
                kind,
                data: data
                    .get(..data_length as usize)
                    .unwrap_or_default()
                    .to_vec(),
            }),
            ERROR_NO_MORE_ITEMS => return Ok(values),
            // The buffer grows to what this value needs and the same index is retried.
            ERROR_MORE_DATA
                if data_length as usize > data.len() && data_length as usize <= MAX_DATA_BYTES =>
            {
                data.resize(data_length as usize, 0);
                continue;
            }
            // Too large to be a command: skip this value.
            ERROR_MORE_DATA if data_length as usize > MAX_DATA_BYTES => {}
            code => return Err(error("RegEnumValueW", code)),
        }
        index += 1;
    }
}

#[cfg(test)]
mod tests {
    use windows_sys::Win32::System::Registry::{HKEY_LOCAL_MACHINE, KEY_WOW64_64KEY};

    use super::*;
    use crate::autostart::windows_values::registry_string;

    #[test]
    fn a_standard_key_is_enumerated_and_a_missing_one_is_empty() {
        let current_version = r"Software\Microsoft\Windows NT\CurrentVersion";
        let found = values(HKEY_LOCAL_MACHINE, current_version, KEY_WOW64_64KEY).unwrap();
        let product = found
            .iter()
            .find(|value| value.name == "ProductName")
            .unwrap();
        assert!(registry_string(&product.data).contains("Windows"));

        let missing = r"Software\homedeck-test-key-that-does-not-exist";
        assert!(
            values(HKEY_LOCAL_MACHINE, missing, KEY_WOW64_64KEY)
                .unwrap()
                .is_empty()
        );
    }
}
