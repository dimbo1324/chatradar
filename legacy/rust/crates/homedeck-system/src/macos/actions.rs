//! macOS has nothing that holds a process, so the start time is read again immediately
//! before each call that acts. The pid could be reused only if the process exited and
//! was reaped within that gap and the kernel then handed out the same number.
#![allow(unsafe_code)]

use std::io;

use super::processes::{bsd_info, is_zombie, started_at_ms};
use crate::action::{ActionError, PinnedProcess, PriorityLevel, ProcessAction, ProcessIdentity};
use crate::unix::{classify_errno, nice_change, nice_towards, signal_for};

pub(crate) struct Pinned {
    /// Greater than zero, so no call below can address a process group.
    pid: libc::pid_t,
    started_at_ms: Option<u64>,
}

fn unsigned(pid: libc::pid_t) -> u32 {
    pid.unsigned_abs()
}

/// `kill(pid, 0)` finds a process even where its information is withheld.
fn exists(pid: libc::pid_t) -> bool {
    // SAFETY: signal 0 only checks; `pid` is positive.
    let found = unsafe { libc::kill(pid, 0) } == 0;
    found || io::Error::last_os_error().raw_os_error() == Some(libc::EPERM)
}

pub(crate) fn pin(pid: u32, _action: ProcessAction) -> Result<Pinned, ActionError> {
    let raw = libc::pid_t::try_from(pid)
        .ok()
        .filter(|&raw| raw > 0)
        .ok_or(ActionError::NotFound { pid })?;
    let info = bsd_info(raw);
    if info.is_none() && !exists(raw) {
        return Err(ActionError::NotFound { pid });
    }
    Ok(Pinned {
        pid: raw,
        started_at_ms: info.as_ref().and_then(started_at_ms),
    })
}

pub(crate) fn is_running(identity: ProcessIdentity) -> bool {
    libc::pid_t::try_from(identity.pid)
        .ok()
        .and_then(bsd_info)
        .is_some_and(|info| {
            !is_zombie(&info) && started_at_ms(&info) == Some(identity.started_at_ms)
        })
}

impl Pinned {
    /// The process information, provided the pid still means the same process.
    fn recheck(&self) -> Result<libc::proc_bsdinfo, ActionError> {
        let pid = unsigned(self.pid);
        let info = bsd_info(self.pid)
            .filter(|info| !is_zombie(info))
            .ok_or(ActionError::NotFound { pid })?;
        if started_at_ms(&info) != self.started_at_ms {
            return Err(ActionError::IdentityChanged { pid });
        }
        Ok(info)
    }
}

impl PinnedProcess for Pinned {
    fn priority(&self) -> Result<PriorityLevel, ActionError> {
        Ok(PriorityLevel(self.recheck()?.pbi_nice))
    }

    fn set_priority_level(&self, level: PriorityLevel) -> Result<(), ActionError> {
        let info = self.recheck()?;
        let pid = unsigned(self.pid);
        let Some(nice) = nice_towards(level.0, info.pbi_nice) else {
            return Ok(());
        };
        // SAFETY: `setpriority` takes only integers; `pid` is positive.
        if unsafe { libc::setpriority(libc::PRIO_PROCESS, pid, nice) } != 0 {
            return Err(classify_errno(
                "setpriority",
                pid,
                io::Error::last_os_error(),
            ));
        }
        Ok(())
    }

    fn started_at_ms(&self) -> Option<u64> {
        self.started_at_ms
    }

    fn has_exited(&self) -> Result<bool, ActionError> {
        Ok(match bsd_info(self.pid) {
            Some(info) => is_zombie(&info) || started_at_ms(&info) != self.started_at_ms,
            None => !exists(self.pid),
        })
    }

    fn apply(&self, action: ProcessAction) -> Result<(), ActionError> {
        let info = self.recheck()?;
        let pid = unsigned(self.pid);
        if let Some(signal) = signal_for(action) {
            // SAFETY: `kill` takes only integers; `self.pid` is positive.
            if unsafe { libc::kill(self.pid, signal) } != 0 {
                return Err(classify_errno("kill", pid, io::Error::last_os_error()));
            }
            return Ok(());
        }
        let Some(nice) = nice_change(action, info.pbi_nice) else {
            return Ok(());
        };
        // SAFETY: `setpriority` takes only integers; `pid` is positive.
        if unsafe { libc::setpriority(libc::PRIO_PROCESS, pid, nice) } != 0 {
            return Err(classify_errno(
                "setpriority",
                pid,
                io::Error::last_os_error(),
            ));
        }
        Ok(())
    }
}
