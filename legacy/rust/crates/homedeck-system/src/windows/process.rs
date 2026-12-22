//! The Toolhelp32 process list, and per process: path, memory, times, I/O counters,
//! owner and the OS's critical-process mark.
#![allow(unsafe_code)]

use std::ffi::c_void;

use windows_sys::Win32::Foundation::{FALSE, FILETIME, HANDLE};
use windows_sys::Win32::Security::{
    EqualSid, GetTokenInformation, PSID, TOKEN_QUERY, TOKEN_USER, TokenUser,
};
use windows_sys::Win32::System::Diagnostics::ToolHelp::{
    CreateToolhelp32Snapshot, PROCESSENTRY32W, Process32FirstW, Process32NextW, TH32CS_SNAPPROCESS,
};
use windows_sys::Win32::System::ProcessStatus::{K32GetProcessMemoryInfo, PROCESS_MEMORY_COUNTERS};
use windows_sys::Win32::System::Threading::{
    GetCurrentProcess, GetProcessIoCounters, GetProcessTimes, IO_COUNTERS, IsProcessCritical,
    OpenProcess, OpenProcessToken, PROCESS_NAME_WIN32, PROCESS_QUERY_LIMITED_INFORMATION,
    QueryFullProcessImageNameW,
};

use super::handle::{OwnedHandle, last_error_code, os_error, struct_size, utf16_until_nul};
use crate::model::{ProcessInfo, SystemError};
use crate::protection::{Owner, RawProcess};

/// The longest path `QueryFullProcessImageNameW` can return (the `\\?\` limit, in UTF-16
/// units).
const IMAGE_PATH_CAPACITY: usize = 32_768;
/// `FILETIME` counts 100 ns intervals.
const FILETIME_TICKS_PER_MS: u64 = 10_000;
/// Milliseconds from 1601-01-01, the `FILETIME` epoch, to 1970-01-01.
const UNIX_EPOCH_AFTER_1601_MS: u64 = 11_644_473_600_000;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(super) struct Times {
    pub(super) started_at_ms: u64,
    pub(super) cpu_time_ms: u64,
}

fn filetime_ticks(time: FILETIME) -> u64 {
    (u64::from(time.dwHighDateTime) << u32::BITS) | u64::from(time.dwLowDateTime)
}

/// `None` for a creation time before 1970, which no running process has.
fn unix_millis(creation: FILETIME) -> Option<u64> {
    (filetime_ticks(creation) / FILETIME_TICKS_PER_MS).checked_sub(UNIX_EPOCH_AFTER_1601_MS)
}

/// Start and CPU time through a handle with `PROCESS_QUERY_LIMITED_INFORMATION`.
pub(super) fn times(process: &OwnedHandle) -> Option<Times> {
    let mut creation = FILETIME::default();
    let mut exit = FILETIME::default();
    let mut kernel = FILETIME::default();
    let mut user = FILETIME::default();
    // SAFETY: `process` is a live process handle and all four pointers are valid,
    // writable FILETIMEs.
    let read = unsafe {
        GetProcessTimes(
            process.raw(),
            &mut creation,
            &mut exit,
            &mut kernel,
            &mut user,
        )
    } != FALSE;
    if !read {
        return None;
    }
    let cpu = filetime_ticks(kernel).saturating_add(filetime_ticks(user));
    Some(Times {
        started_at_ms: unix_millis(creation)?,
        cpu_time_ms: cpu / FILETIME_TICKS_PER_MS,
    })
}

fn io_counters(process: &OwnedHandle) -> Option<IO_COUNTERS> {
    let mut counters = IO_COUNTERS::default();
    // SAFETY: `process` is a live process handle and `counters` a valid, writable
    // IO_COUNTERS.
    let read = unsafe { GetProcessIoCounters(process.raw(), &mut counters) } != FALSE;
    read.then_some(counters)
}

fn is_critical(process: &OwnedHandle) -> bool {
    let mut critical = FALSE;
    // SAFETY: `process` is a live process handle and `critical` a valid, writable BOOL.
    let read = unsafe { IsProcessCritical(process.raw(), &mut critical) } != FALSE;
    read && critical != FALSE
}

/// The user a process token belongs to: an aligned copy of its `TOKEN_USER`, whose SID
/// pointer points back into the same buffer.
struct TokenOwner(Vec<u64>);

impl TokenOwner {
    /// `process` is a live handle (or the current-process pseudo handle) with query
    /// access.
    fn of(process: HANDLE) -> Option<Self> {
        let mut raw: HANDLE = std::ptr::null_mut();
        // SAFETY: `raw` is a valid out pointer; the token handle it receives is owned by
        // the guard below.
        let opened = unsafe { OpenProcessToken(process, TOKEN_QUERY, &mut raw) } != FALSE;
        let token = opened.then(|| OwnedHandle::new(raw)).flatten()?;
        let mut needed = 0u32;
        // SAFETY: a null buffer of length zero asks only for the required size.
        unsafe {
            GetTokenInformation(token.raw(), TokenUser, std::ptr::null_mut(), 0, &mut needed);
        }
        if (needed as usize) < size_of::<TOKEN_USER>() {
            return None;
        }
        let mut buffer = vec![0u64; (needed as usize).div_ceil(size_of::<u64>())];
        // SAFETY: `buffer` holds at least `needed` writable bytes, aligned for
        // TOKEN_USER, and `needed` is a valid out pointer.
        let read = unsafe {
            GetTokenInformation(
                token.raw(),
                TokenUser,
                buffer.as_mut_ptr().cast::<c_void>(),
                needed,
                &mut needed,
            )
        } != FALSE;
        read.then_some(Self(buffer))
    }

    fn sid(&self) -> PSID {
        // SAFETY: `of` only builds a `TokenOwner` after the kernel filled the buffer,
        // which is large and aligned enough, with a TOKEN_USER.
        unsafe { (*self.0.as_ptr().cast::<TOKEN_USER>()).User.Sid }
    }

    fn same_user(&self, other: &Self) -> bool {
        // SAFETY: both SIDs point into buffers that are alive for the call and were
        // written by `GetTokenInformation`.
        unsafe { EqualSid(self.sid(), other.sid()) != FALSE }
    }
}

fn current_user() -> Option<TokenOwner> {
    // SAFETY: returns a pseudo handle that needs no closing.
    TokenOwner::of(unsafe { GetCurrentProcess() })
}

fn image_path(process: &OwnedHandle, buffer: &mut [u16]) -> Option<String> {
    let mut length = u32::try_from(buffer.len()).unwrap_or(u32::MAX);
    // SAFETY: `buffer` holds `length` writable UTF-16 units and `length` is a valid
    // in/out pointer; on success the call stores the written length (without the
    // terminator) back into it.
    let named = unsafe {
        QueryFullProcessImageNameW(
            process.raw(),
            PROCESS_NAME_WIN32,
            buffer.as_mut_ptr(),
            &mut length,
        )
    } != FALSE;
    named
        .then(|| buffer.get(..length as usize))
        .flatten()
        .map(String::from_utf16_lossy)
}

fn working_set(process: &OwnedHandle) -> Option<u64> {
    let mut counters = PROCESS_MEMORY_COUNTERS::default();
    // SAFETY: `counters` is a valid, writable PROCESS_MEMORY_COUNTERS of exactly the
    // size passed.
    let measured = unsafe {
        K32GetProcessMemoryInfo(
            process.raw(),
            &mut counters,
            struct_size::<PROCESS_MEMORY_COUNTERS>(),
        )
    } != FALSE;
    measured.then_some(counters.WorkingSetSize as u64)
}

/// Fills in what the OS will tell about one process. Nothing is available where access
/// is denied, which is normal for protected and other users' processes.
fn describe(process: &mut RawProcess, me: Option<&TokenOwner>, image_buffer: &mut [u16]) {
    // SAFETY: no pointer arguments; the returned handle is checked and owned below.
    let raw = unsafe { OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, FALSE, process.info.pid) };
    let Some(handle) = OwnedHandle::new(raw) else {
        return;
    };
    let info = &mut process.info;
    info.exe_path = image_path(&handle, image_buffer);
    info.memory_bytes = working_set(&handle);
    if let Some(times) = times(&handle) {
        info.started_at_ms = Some(times.started_at_ms);
        info.cpu_time_ms = Some(times.cpu_time_ms);
    }
    if let Some(counters) = io_counters(&handle) {
        info.disk_read_bytes = Some(counters.ReadTransferCount);
        info.disk_written_bytes = Some(counters.WriteTransferCount);
    }
    process.os_critical = is_critical(&handle);
    if let (Some(me), Some(owner)) = (me, TokenOwner::of(handle.raw())) {
        process.owner = if me.same_user(&owner) {
            Owner::Current
        } else {
            Owner::Other
        };
    }
}

pub(crate) fn processes() -> Result<Vec<RawProcess>, SystemError> {
    // SAFETY: no pointer arguments; the returned handle is checked and owned below.
    let raw = unsafe { CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0) };
    let snapshot = OwnedHandle::new(raw).ok_or_else(|| SystemError::Os {
        call: "CreateToolhelp32Snapshot",
        source: os_error(last_error_code()),
    })?;
    let mut entry = PROCESSENTRY32W {
        dwSize: struct_size::<PROCESSENTRY32W>(),
        ..Default::default()
    };
    let me = current_user();
    let mut image_buffer = vec![0u16; IMAGE_PATH_CAPACITY];
    let mut processes = Vec::new();
    // SAFETY: `snapshot` is a live Toolhelp snapshot handle, and `entry` is a valid
    // PROCESSENTRY32W whose `dwSize` is set as the call requires.
    let mut more = unsafe { Process32FirstW(snapshot.raw(), &mut entry) } != FALSE;
    while more {
        let mut info = ProcessInfo::bare(entry.th32ProcessID, utf16_until_nul(&entry.szExeFile));
        info.parent_pid = Some(entry.th32ParentProcessID).filter(|&parent| parent != 0);
        info.threads = Some(entry.cntThreads);
        let mut process = RawProcess {
            info,
            owner: Owner::Unknown,
            os_critical: false,
        };
        describe(&mut process, me.as_ref(), &mut image_buffer);
        processes.push(process);
        // SAFETY: same handle and entry as above; the entry was fully written by the
        // previous successful call.
        more = unsafe { Process32NextW(snapshot.raw(), &mut entry) } != FALSE;
    }
    Ok(processes)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn filetime(ticks: u64) -> FILETIME {
        FILETIME {
            dwLowDateTime: ticks as u32,
            dwHighDateTime: (ticks >> 32) as u32,
        }
    }

    #[test]
    fn filetimes_convert_to_unix_milliseconds() {
        let epoch = UNIX_EPOCH_AFTER_1601_MS * FILETIME_TICKS_PER_MS;
        assert_eq!(unix_millis(filetime(epoch)), Some(0));
        assert_eq!(unix_millis(filetime(epoch + 15_000_999)), Some(1_500));
        assert_eq!(unix_millis(filetime(epoch - FILETIME_TICKS_PER_MS)), None);
        assert_eq!(unix_millis(FILETIME::default()), None);
    }

    #[test]
    fn the_current_process_belongs_to_the_current_user() {
        let processes = processes().unwrap();
        let me = processes
            .iter()
            .find(|process| process.info.pid == std::process::id())
            .unwrap();
        assert_eq!(me.owner, Owner::Current);
        assert!(!me.os_critical);
    }
}
