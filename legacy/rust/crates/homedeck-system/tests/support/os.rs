//! Observing what an action did, through the OS rather than through the crate under
//! test; on Windows also the helper that owns a window.
#![allow(unsafe_code)]

/// The Windows priority class of a process.
#[cfg(windows)]
pub(crate) fn priority_class(pid: u32) -> u32 {
    use windows_sys::Win32::Foundation::{CloseHandle, FALSE};
    use windows_sys::Win32::System::Threading::{
        GetPriorityClass, OpenProcess, PROCESS_QUERY_LIMITED_INFORMATION,
    };

    // SAFETY: no pointer arguments; the handle is checked and closed below.
    let handle = unsafe { OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, FALSE, pid) };
    assert!(!handle.is_null(), "cannot open {pid}");
    // SAFETY: `handle` is a live process handle.
    let class = unsafe { GetPriorityClass(handle) };
    // SAFETY: `handle` is owned here and closed once.
    unsafe { CloseHandle(handle) };
    assert_ne!(class, 0, "no priority class for {pid}");
    class
}

/// Sets the Windows priority class of a process, as somebody other than homedeck.
#[cfg(windows)]
pub(crate) fn set_priority_class(pid: u32, class: u32) {
    use windows_sys::Win32::Foundation::{CloseHandle, FALSE};
    use windows_sys::Win32::System::Threading::{
        OpenProcess, PROCESS_SET_INFORMATION, SetPriorityClass,
    };

    // SAFETY: no pointer arguments; the handle is checked and closed below.
    let handle = unsafe { OpenProcess(PROCESS_SET_INFORMATION, FALSE, pid) };
    assert!(!handle.is_null(), "cannot open {pid}");
    // SAFETY: `handle` is a live process handle opened with PROCESS_SET_INFORMATION.
    let set = unsafe { SetPriorityClass(handle, class) };
    // SAFETY: `handle` is owned here and closed once.
    unsafe { CloseHandle(handle) };
    assert_ne!(set, 0, "cannot set the priority class of {pid}");
}

/// Owns a one-pixel window far off screen until it is closed, then reports `closed`.
#[cfg(windows)]
pub(crate) fn run_window(visible: bool, keep: impl Fn() -> bool, ready: impl FnOnce()) -> ! {
    use std::ptr::{null, null_mut};
    use std::time::Duration;

    use windows_sys::Win32::Foundation::FALSE;
    use windows_sys::Win32::UI::WindowsAndMessaging::{
        CreateWindowExW, DispatchMessageW, IsWindow, MSG, PM_REMOVE, PeekMessageW,
        WS_EX_NOACTIVATE, WS_EX_TOOLWINDOW, WS_POPUP, WS_VISIBLE,
    };

    const OFF_SCREEN: i32 = -32_000;

    let wide = |text: &str| -> Vec<u16> { text.encode_utf16().chain([0]).collect() };
    let class = wide("STATIC");
    let title = wide("homedeck-system test window");
    let style = WS_POPUP | if visible { WS_VISIBLE } else { 0 };
    // SAFETY: the class and title are NUL-terminated strings that outlive the call,
    // `STATIC` is a predefined class, and the remaining handles may be null.
    let window = unsafe {
        CreateWindowExW(
            WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE,
            class.as_ptr(),
            title.as_ptr(),
            style,
            OFF_SCREEN,
            OFF_SCREEN,
            1,
            1,
            null_mut(),
            null_mut(),
            null_mut(),
            null(),
        )
    };
    assert!(!window.is_null(), "no window");
    ready();
    let mut message = MSG::default();
    while keep() {
        // SAFETY: `message` is a valid, writable MSG, and the message dispatched is the
        // one just retrieved on this thread.
        while unsafe { PeekMessageW(&mut message, null_mut(), 0, 0, PM_REMOVE) } != FALSE {
            // SAFETY: as above.
            unsafe { DispatchMessageW(&message) };
        }
        // SAFETY: any value may be asked about.
        if unsafe { IsWindow(window) } == FALSE {
            super::helper::report("closed");
            break;
        }
        std::thread::sleep(Duration::from_millis(10));
    }
    std::process::exit(0);
}

/// The nice value of every thread of a process.
#[cfg(target_os = "linux")]
pub(crate) fn nice_values(pid: u32) -> Vec<i32> {
    // Field 19 of proc(5), counted from the state field after the command name.
    const NICE_AFTER_NAME: usize = 16;
    std::fs::read_dir(format!("/proc/{pid}/task"))
        .unwrap()
        .map(|task| {
            let stat = std::fs::read_to_string(task.unwrap().path().join("stat")).unwrap();
            let after_name = &stat[stat.rfind(')').unwrap() + 1..];
            after_name
                .split_whitespace()
                .nth(NICE_AFTER_NAME)
                .unwrap()
                .parse()
                .unwrap()
        })
        .collect()
}

/// The nice value of a process.
#[cfg(target_os = "macos")]
pub(crate) fn nice_values(pid: u32) -> Vec<i32> {
    // SAFETY: `getpriority` takes only integers. The process exists, so -1 would be its
    // real value rather than an error.
    vec![unsafe { libc::getpriority(libc::PRIO_PROCESS, pid) }]
}
