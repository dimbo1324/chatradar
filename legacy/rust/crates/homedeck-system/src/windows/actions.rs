//! Changing a process through the one handle its identity was read from. An open handle
//! keeps the pid from being reused, so every call made while it is held, by handle or by
//! pid, reaches the process that was checked.
#![allow(unsafe_code)]

use windows_sys::Win32::Foundation::{
    ERROR_ACCESS_DENIED, ERROR_INVALID_PARAMETER, FALSE, WAIT_OBJECT_0, WAIT_TIMEOUT,
};
use windows_sys::Win32::System::Threading::{
    BELOW_NORMAL_PRIORITY_CLASS, GetPriorityClass, GetProcessId, IDLE_PRIORITY_CLASS,
    NORMAL_PRIORITY_CLASS, OpenProcess, PROCESS_ACCESS_RIGHTS, PROCESS_QUERY_LIMITED_INFORMATION,
    PROCESS_SET_INFORMATION, PROCESS_SUSPEND_RESUME, PROCESS_SYNCHRONIZE, PROCESS_TERMINATE,
    SetPriorityClass, TerminateProcess, WaitForSingleObject,
};

use super::handle::{OwnedHandle, last_error_code, os_error};
use super::{process, threads, window};
use crate::action::{ActionError, PinnedProcess, PriorityLevel, ProcessAction, ProcessIdentity};
use crate::freeze;

/// The exit code of a process homedeck terminates.
const KILLED_EXIT_CODE: u32 = 1;
const BASE_RIGHTS: PROCESS_ACCESS_RIGHTS = PROCESS_QUERY_LIMITED_INFORMATION | PROCESS_SYNCHRONIZE;

pub(crate) struct Pinned {
    process: OwnedHandle,
    pid: u32,
    started_at_ms: Option<u64>,
}

fn rights(action: ProcessAction) -> PROCESS_ACCESS_RIGHTS {
    BASE_RIGHTS
        | match action {
            ProcessAction::LowerPriority | ProcessAction::RestorePriority => {
                PROCESS_SET_INFORMATION
            }
            ProcessAction::Suspend | ProcessAction::Resume => PROCESS_SUSPEND_RESUME,
            ProcessAction::RequestClose => 0,
            ProcessAction::Kill => PROCESS_TERMINATE,
        }
}

fn open(pid: u32, rights: PROCESS_ACCESS_RIGHTS) -> Result<OwnedHandle, ActionError> {
    // SAFETY: no pointer arguments; the returned handle is checked and owned below.
    let raw = unsafe { OpenProcess(rights, FALSE, pid) };
    let process = OwnedHandle::new(raw).ok_or_else(|| match last_error_code() {
        // What `OpenProcess` reports for a pid nothing is using.
        ERROR_INVALID_PARAMETER => ActionError::NotFound { pid },
        ERROR_ACCESS_DENIED => ActionError::AccessDenied { pid },
        code => ActionError::Os {
            call: "OpenProcess",
            source: os_error(code),
        },
    })?;
    // `OpenProcess` ignores the low two bits of a pid, so a number that names no
    // process can still open its neighbour.
    // SAFETY: `process` is a live handle with query access.
    if unsafe { GetProcessId(process.raw()) } != pid {
        return Err(ActionError::NotFound { pid });
    }
    Ok(process)
}

pub(crate) fn pin(pid: u32, action: ProcessAction) -> Result<Pinned, ActionError> {
    let process = open(pid, rights(action))?;
    let started_at_ms = process::times(&process).map(|times| times.started_at_ms);
    Ok(Pinned {
        process,
        pid,
        started_at_ms,
    })
}

/// `process` needs `PROCESS_SYNCHRONIZE`.
fn exited(process: &OwnedHandle) -> Result<bool, ActionError> {
    // SAFETY: `process` is a live handle; a zero timeout only polls its state.
    match unsafe { WaitForSingleObject(process.raw(), 0) } {
        WAIT_OBJECT_0 => Ok(true),
        WAIT_TIMEOUT => Ok(false),
        _ => Err(ActionError::Os {
            call: "WaitForSingleObject",
            source: os_error(last_error_code()),
        }),
    }
}

pub(crate) fn is_running(identity: ProcessIdentity) -> bool {
    open(identity.pid, BASE_RIGHTS).is_ok_and(|handle| {
        process::times(&handle).is_some_and(|times| times.started_at_ms == identity.started_at_ms)
            && matches!(exited(&handle), Ok(false))
    })
}

/// The priority class an action should set, or `None` to leave the process as it is:
/// lowering never raises an idle process, restoring never lowers a raised one.
fn priority_change(action: ProcessAction, current: u32) -> Option<u32> {
    let lowered = current == BELOW_NORMAL_PRIORITY_CLASS || current == IDLE_PRIORITY_CLASS;
    match action {
        ProcessAction::LowerPriority if !lowered => Some(BELOW_NORMAL_PRIORITY_CLASS),
        ProcessAction::RestorePriority if lowered => Some(NORMAL_PRIORITY_CLASS),
        _ => None,
    }
}

impl Pinned {
    /// The error for a call on this handle that has just failed.
    fn failure(&self, call: &'static str) -> ActionError {
        let code = last_error_code();
        let pid = self.pid;
        // A process that exited under us refuses most calls with "access denied".
        if matches!(exited(&self.process), Ok(true)) {
            ActionError::NotFound { pid }
        } else if code == ERROR_ACCESS_DENIED {
            ActionError::AccessDenied { pid }
        } else {
            ActionError::Os {
                call,
                source: os_error(code),
            }
        }
    }

    fn set_priority(&self, action: ProcessAction) -> Result<(), ActionError> {
        let current = self.current_class()?;
        let Some(class) = priority_change(action, current) else {
            return Ok(());
        };
        // SAFETY: `self.process` is a live handle opened with PROCESS_SET_INFORMATION.
        if unsafe { SetPriorityClass(self.process.raw(), class) } == FALSE {
            return Err(self.failure("SetPriorityClass"));
        }
        Ok(())
    }

    fn current_class(&self) -> Result<u32, ActionError> {
        // SAFETY: `self.process` is a live process handle.
        let class = unsafe { GetPriorityClass(self.process.raw()) };
        if class == 0 {
            return Err(self.failure("GetPriorityClass"));
        }
        Ok(class)
    }

    fn terminate(&self) -> Result<(), ActionError> {
        // SAFETY: `self.process` is a live handle opened with PROCESS_TERMINATE.
        if unsafe { TerminateProcess(self.process.raw(), KILLED_EXIT_CODE) } == FALSE {
            return Err(self.failure("TerminateProcess"));
        }
        Ok(())
    }
}

impl PinnedProcess for Pinned {
    fn started_at_ms(&self) -> Option<u64> {
        self.started_at_ms
    }

    fn has_exited(&self) -> Result<bool, ActionError> {
        exited(&self.process)
    }

    fn apply(&self, action: ProcessAction) -> Result<(), ActionError> {
        match action {
            ProcessAction::LowerPriority | ProcessAction::RestorePriority => {
                self.set_priority(action)
            }
            ProcessAction::Suspend => freeze::suspend_all(&threads::Threads::of(self.pid)),
            ProcessAction::Resume => freeze::resume_all(&threads::Threads::of(self.pid)),
            ProcessAction::RequestClose => window::request_close(self.pid),
            ProcessAction::Kill => self.terminate(),
        }
    }

    fn priority(&self) -> Result<PriorityLevel, ActionError> {
        // The classes are small bit flags, far below `i32::MAX`.
        i32::try_from(self.current_class()?)
            .map(PriorityLevel)
            .map_err(|error| ActionError::Os {
                call: "GetPriorityClass",
                source: std::io::Error::other(error),
            })
    }

    fn set_priority_level(&self, level: PriorityLevel) -> Result<(), ActionError> {
        let class = u32::try_from(level.0).map_err(|error| ActionError::Os {
            call: "SetPriorityClass",
            source: std::io::Error::other(error),
        })?;
        // SAFETY: `self.process` is a live handle opened with PROCESS_SET_INFORMATION.
        if unsafe { SetPriorityClass(self.process.raw(), class) } == FALSE {
            return Err(self.failure("SetPriorityClass"));
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn priority_changes_only_move_in_the_requested_direction() {
        use ProcessAction::{LowerPriority, RestorePriority};
        let above_normal = 0x8000;
        let high = 0x80;
        for class in [NORMAL_PRIORITY_CLASS, above_normal, high] {
            assert_eq!(
                priority_change(LowerPriority, class),
                Some(BELOW_NORMAL_PRIORITY_CLASS)
            );
            assert_eq!(priority_change(RestorePriority, class), None);
        }
        for class in [BELOW_NORMAL_PRIORITY_CLASS, IDLE_PRIORITY_CLASS] {
            assert_eq!(priority_change(LowerPriority, class), None);
            assert_eq!(
                priority_change(RestorePriority, class),
                Some(NORMAL_PRIORITY_CLASS)
            );
        }
        assert_eq!(priority_change(ProcessAction::Kill, high), None);
    }

    #[test]
    fn a_pid_nothing_is_using_is_not_found() {
        // Pid 0 is never openable, and pids are multiples of four, so neither of the
        // others can exist.
        for pid in [0, u32::MAX - 2, 3_999_999_999] {
            let failure = pin(pid, ProcessAction::Kill).map(|_| ()).unwrap_err();
            assert_eq!(failure.code(), "not_found", "{pid}: {failure}");
        }
    }

    #[test]
    fn a_neighbouring_number_does_not_open_a_process() {
        let me = std::process::id();
        // Opening only: nothing is performed on the handle.
        assert!(pin(me, ProcessAction::RequestClose).is_ok());
        for pid in [me + 1, me + 2, me + 3] {
            let failure = pin(pid, ProcessAction::RequestClose)
                .map(|_| ())
                .unwrap_err();
            assert_eq!(failure.code(), "not_found", "{pid}: {failure}");
        }
    }

    #[test]
    fn each_action_asks_for_no_more_than_it_needs() {
        assert_eq!(rights(ProcessAction::RequestClose), BASE_RIGHTS);
        assert_eq!(rights(ProcessAction::Kill), BASE_RIGHTS | PROCESS_TERMINATE);
        for action in [
            ProcessAction::LowerPriority,
            ProcessAction::RestorePriority,
            ProcessAction::Suspend,
            ProcessAction::Resume,
        ] {
            assert_eq!(rights(action) & PROCESS_TERMINATE, 0, "{action:?}");
        }
    }
}
