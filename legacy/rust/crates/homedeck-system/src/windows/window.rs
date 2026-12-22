//! Asking a process to close: `WM_CLOSE` to each of its visible top-level windows.
#![allow(unsafe_code)]

use windows_sys::Win32::Foundation::{ERROR_ACCESS_DENIED, FALSE, HWND, LPARAM, TRUE};
use windows_sys::Win32::UI::WindowsAndMessaging::{
    EnumWindows, GetWindowThreadProcessId, IsWindowVisible, PostMessageW, WM_CLOSE,
};
use windows_sys::core::BOOL;

use super::handle::{last_error_code, os_error};
use crate::action::ActionError;

struct Search {
    pid: u32,
    windows: Vec<HWND>,
}

fn owner_of(window: HWND) -> u32 {
    let mut pid = 0;
    // SAFETY: `pid` is a valid out pointer; an invalid window handle only makes the
    // call fail, leaving it zero.
    unsafe {
        GetWindowThreadProcessId(window, &mut pid);
    }
    pid
}

/// The `EnumWindows` callback. `lparam` is the `Search` of the enumeration in progress.
unsafe extern "system" fn collect(window: HWND, lparam: LPARAM) -> BOOL {
    // SAFETY: `lparam` was made from an exclusive reference to a `Search` that outlives
    // the `EnumWindows` call, which runs this callback on the same thread, one window at
    // a time.
    let search = unsafe { &mut *(lparam as *mut Search) };
    // SAFETY: `window` is the handle the system passed in.
    if owner_of(window) == search.pid && unsafe { IsWindowVisible(window) } != FALSE {
        search.windows.push(window);
    }
    TRUE
}

fn visible_windows(pid: u32) -> Result<Vec<HWND>, ActionError> {
    let mut search = Search {
        pid,
        windows: Vec::new(),
    };
    // SAFETY: `collect` matches the callback signature and `search` stays alive and
    // otherwise untouched until the call returns.
    let enumerated = unsafe { EnumWindows(Some(collect), (&raw mut search) as LPARAM) };
    if enumerated == FALSE {
        return Err(ActionError::Os {
            call: "EnumWindows",
            source: os_error(last_error_code()),
        });
    }
    Ok(search.windows)
}

/// Succeeds if at least one window took the message. The caller holds a handle to the
/// process, so `pid` still means the process that was checked.
pub(super) fn request_close(pid: u32) -> Result<(), ActionError> {
    let mut posted = false;
    let mut refusal = None;
    for window in visible_windows(pid)? {
        // A window destroyed since the enumeration may have had its handle reused.
        if owner_of(window) != pid {
            continue;
        }
        // SAFETY: posting a message with no pointer payload; a stale handle only makes
        // the call fail.
        if unsafe { PostMessageW(window, WM_CLOSE, 0, 0) } == FALSE {
            refusal = Some(last_error_code());
        } else {
            posted = true;
        }
    }
    match refusal {
        _ if posted => Ok(()),
        // Windows of an elevated process refuse messages from a non-elevated one.
        Some(ERROR_ACCESS_DENIED) => Err(ActionError::AccessDenied { pid }),
        Some(code) => Err(ActionError::Os {
            call: "PostMessageW",
            source: os_error(code),
        }),
        None => Err(ActionError::NoWindow { pid }),
    }
}
