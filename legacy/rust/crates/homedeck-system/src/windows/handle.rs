//! Kernel handle ownership and the string forms Win32 takes and returns.
#![allow(unsafe_code)]

use std::io;

use windows_sys::Win32::Foundation::{CloseHandle, HANDLE, INVALID_HANDLE_VALUE};

/// Owns a kernel handle and closes it exactly once.
pub(super) struct OwnedHandle(HANDLE);

impl OwnedHandle {
    /// `None` for the two values Win32 uses to report failure. The caller passes a
    /// handle it was just given and nobody else will close.
    pub(super) fn new(handle: HANDLE) -> Option<Self> {
        // The guard must not even be constructed for a failure value: dropping it would
        // call `CloseHandle` and overwrite the error the failed call left behind.
        if handle.is_null() || handle == INVALID_HANDLE_VALUE {
            None
        } else {
            Some(Self(handle))
        }
    }

    pub(super) fn raw(&self) -> HANDLE {
        self.0
    }
}

impl Drop for OwnedHandle {
    fn drop(&mut self) {
        // SAFETY: `self.0` is a valid handle (checked in `new`) that this guard owns
        // exclusively and has not closed before.
        unsafe {
            CloseHandle(self.0);
        }
    }
}

/// The `GetLastError` code of the call that just failed on this thread.
pub(super) fn last_error_code() -> u32 {
    io::Error::last_os_error()
        .raw_os_error()
        .and_then(|code| u32::try_from(code).ok())
        .unwrap_or_default()
}

pub(super) fn os_error(code: u32) -> io::Error {
    io::Error::from_raw_os_error(code as i32)
}

pub(super) fn utf16_until_nul(units: &[u16]) -> String {
    let end = units
        .iter()
        .position(|&unit| unit == 0)
        .unwrap_or(units.len());
    String::from_utf16_lossy(&units[..end])
}

/// A NUL-terminated UTF-16 copy of `text`.
pub(super) fn wide(text: &str) -> Vec<u16> {
    text.encode_utf16().chain(std::iter::once(0)).collect()
}

/// `size_of::<T>()` for the `cbSize`-style fields; every structure used is tiny.
pub(super) fn struct_size<T>() -> u32 {
    u32::try_from(size_of::<T>()).unwrap_or(u32::MAX)
}

#[cfg(test)]
mod tests {
    use windows_sys::Win32::Foundation::{ERROR_ACCESS_DENIED, SetLastError};

    use super::*;

    #[test]
    fn wide_strings_round_trip() {
        let encoded = wide("C:\\тест");
        assert_eq!(encoded.last(), Some(&0));
        assert_eq!(utf16_until_nul(&encoded), "C:\\тест");
        assert_eq!(utf16_until_nul(&[0x41, 0x42]), "AB");
    }

    #[test]
    fn failure_values_are_not_handles_and_keep_the_last_error() {
        for failure in [std::ptr::null_mut(), INVALID_HANDLE_VALUE] {
            // SAFETY: sets this thread's last-error value and nothing else.
            unsafe { SetLastError(ERROR_ACCESS_DENIED) };
            assert!(OwnedHandle::new(failure).is_none());
            assert_eq!(last_error_code(), ERROR_ACCESS_DENIED);
        }
    }
}
