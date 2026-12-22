//! Whether homedeck itself runs with administrator rights. Process actions are refused
//! then: an elevated homedeck could otherwise act on most of the machine.
#![allow(unsafe_code)]

use std::sync::OnceLock;

/// Whether this process runs as root or an elevated administrator, which makes every
/// process action refuse with [`crate::ActionError::Elevated`]. Cannot change while the
/// process runs, so it is asked once.
pub fn is_elevated() -> bool {
    static ELEVATED: OnceLock<bool> = OnceLock::new();
    *ELEVATED.get_or_init(read)
}

#[cfg(any(target_os = "linux", target_os = "macos"))]
fn read() -> bool {
    // SAFETY: takes no arguments and cannot fail.
    unsafe { libc::geteuid() == 0 }
}

#[cfg(windows)]
fn read() -> bool {
    use std::mem::size_of;

    use windows_sys::Win32::Foundation::{CloseHandle, HANDLE};
    use windows_sys::Win32::Security::{
        GetTokenInformation, TOKEN_ELEVATION, TOKEN_QUERY, TokenElevation,
    };
    use windows_sys::Win32::System::Threading::{GetCurrentProcess, OpenProcessToken};

    let mut token: HANDLE = std::ptr::null_mut();
    // SAFETY: `GetCurrentProcess` returns a pseudo-handle that needs no closing, and
    // `token` is a valid out-pointer for the call.
    if unsafe { OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &mut token) } == 0 {
        return false;
    }
    let mut elevation = TOKEN_ELEVATION { TokenIsElevated: 0 };
    let mut returned = 0u32;
    // SAFETY: `token` was opened above with `TOKEN_QUERY`; the buffer is a
    // `TOKEN_ELEVATION` and the length passed is its size.
    let read = unsafe {
        GetTokenInformation(
            token,
            TokenElevation,
            (&raw mut elevation).cast(),
            size_of::<TOKEN_ELEVATION>() as u32,
            &mut returned,
        )
    };
    // SAFETY: `token` is a handle this function opened and has not closed.
    unsafe { CloseHandle(token) };
    read != 0 && elevation.TokenIsElevated != 0
}

#[cfg(not(any(target_os = "linux", target_os = "macos", windows)))]
fn read() -> bool {
    false
}
