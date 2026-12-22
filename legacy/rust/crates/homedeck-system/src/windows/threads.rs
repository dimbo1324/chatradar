//! The threads of one process, for `freeze`. The caller holds a handle to the process,
//! so its pid cannot move to another process meanwhile.
#![allow(unsafe_code)]

use windows_sys::Win32::Foundation::{
    ERROR_ACCESS_DENIED, ERROR_INVALID_PARAMETER, FALSE, WAIT_OBJECT_0,
};
use windows_sys::Win32::System::Diagnostics::ToolHelp::{
    CreateToolhelp32Snapshot, TH32CS_SNAPTHREAD, THREADENTRY32, Thread32First, Thread32Next,
};
use windows_sys::Win32::System::Threading::{
    GetProcessIdOfThread, OpenThread, ResumeThread, SuspendThread,
    THREAD_QUERY_LIMITED_INFORMATION, THREAD_SUSPEND_RESUME, THREAD_SYNCHRONIZE,
    WaitForSingleObject,
};

use super::handle::{OwnedHandle, last_error_code, os_error, struct_size};
use crate::action::ActionError;
use crate::freeze::ThreadControl;

/// What `SuspendThread` and `ResumeThread` return on failure.
const SUSPEND_COUNT_FAILED: u32 = u32::MAX;

pub(super) struct Threads {
    pid: u32,
}

impl Threads {
    pub(super) fn of(pid: u32) -> Self {
        Self { pid }
    }

    /// The outcome of a suspend or resume call that returned the previous count.
    fn counted(
        &self,
        call: &'static str,
        thread: &OwnedHandle,
        previous: u32,
    ) -> Result<bool, ActionError> {
        if previous != SUSPEND_COUNT_FAILED {
            return Ok(true);
        }
        let code = last_error_code();
        // SAFETY: `thread` is a live handle opened with THREAD_SYNCHRONIZE; a zero
        // timeout only polls its state.
        if unsafe { WaitForSingleObject(thread.raw(), 0) } == WAIT_OBJECT_0 {
            return Ok(false);
        }
        Err(ActionError::Os {
            call,
            source: os_error(code),
        })
    }
}

impl ThreadControl for Threads {
    type Thread = OwnedHandle;

    fn list(&self) -> Result<Vec<u32>, ActionError> {
        // SAFETY: no pointer arguments; the returned handle is checked and owned below.
        let raw = unsafe { CreateToolhelp32Snapshot(TH32CS_SNAPTHREAD, 0) };
        let snapshot = OwnedHandle::new(raw).ok_or_else(|| ActionError::Os {
            call: "CreateToolhelp32Snapshot",
            source: os_error(last_error_code()),
        })?;
        let mut entry = THREADENTRY32 {
            dwSize: struct_size::<THREADENTRY32>(),
            ..Default::default()
        };
        let mut ids = Vec::new();
        // SAFETY: `snapshot` is a live Toolhelp snapshot handle, and `entry` is a valid
        // THREADENTRY32 whose `dwSize` is set as the call requires.
        let mut more = unsafe { Thread32First(snapshot.raw(), &mut entry) } != FALSE;
        while more {
            if entry.th32OwnerProcessID == self.pid {
                ids.push(entry.th32ThreadID);
            }
            // SAFETY: same handle and entry as above.
            more = unsafe { Thread32Next(snapshot.raw(), &mut entry) } != FALSE;
        }
        Ok(ids)
    }

    fn open(&self, id: u32) -> Result<Option<OwnedHandle>, ActionError> {
        let rights = THREAD_SUSPEND_RESUME | THREAD_QUERY_LIMITED_INFORMATION | THREAD_SYNCHRONIZE;
        // SAFETY: no pointer arguments; the returned handle is checked and owned below.
        let raw = unsafe { OpenThread(rights, FALSE, id) };
        let Some(thread) = OwnedHandle::new(raw) else {
            return match last_error_code() {
                ERROR_INVALID_PARAMETER => Ok(None),
                ERROR_ACCESS_DENIED => Err(ActionError::AccessDenied { pid: self.pid }),
                code => Err(ActionError::Os {
                    call: "OpenThread",
                    source: os_error(code),
                }),
            };
        };
        // The id was read from a snapshot; if that thread has since exited, the id may
        // now name a thread of some other process.
        // SAFETY: `thread` is a live handle with query access.
        let owner = unsafe { GetProcessIdOfThread(thread.raw()) };
        Ok((owner == self.pid).then_some(thread))
    }

    fn suspend(&self, thread: &OwnedHandle) -> Result<bool, ActionError> {
        // SAFETY: `thread` is a live handle opened with THREAD_SUSPEND_RESUME.
        let previous = unsafe { SuspendThread(thread.raw()) };
        self.counted("SuspendThread", thread, previous)
    }

    fn resume(&self, thread: &OwnedHandle) -> Result<bool, ActionError> {
        // SAFETY: `thread` is a live handle opened with THREAD_SUSPEND_RESUME.
        let previous = unsafe { ResumeThread(thread.raw()) };
        self.counted("ResumeThread", thread, previous)
    }
}
