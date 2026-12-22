//! Signals through a pidfd, which stays bound to one process however its pid is reused.
//! `setpriority` has no pidfd form, so it is bracketed by liveness checks on the pidfd.
#![allow(unsafe_code)]

use std::io;
use std::os::fd::{AsRawFd, FromRawFd, OwnedFd};

use super::live::{Clock, numbered_dirs, process_dir, read_stat};
use crate::action::{ActionError, PinnedProcess, PriorityLevel, ProcessAction, ProcessIdentity};
use crate::unix::{classify_errno, nice_change, nice_towards, signal_for};

/// Threads can appear while priorities are being changed; each pass picks those up.
const PRIORITY_PASSES: u32 = 8;

pub(crate) struct Pinned {
    pidfd: OwnedFd,
    pid: u32,
    started_at_ms: Option<u64>,
}

fn pidfd_open(pid: u32) -> Result<OwnedFd, ActionError> {
    let raw_pid = libc::pid_t::try_from(pid).map_err(|_| ActionError::NotFound { pid })?;
    // SAFETY: `pidfd_open` takes a pid and a flags word and no pointers.
    let fd = unsafe { libc::syscall(libc::SYS_pidfd_open, raw_pid, 0u32) };
    if fd < 0 {
        let error = io::Error::last_os_error();
        return Err(match error.raw_os_error() {
            Some(libc::ENOSYS) => ActionError::Unsupported,
            // `EINVAL` is a thread that does not lead a process.
            Some(libc::EINVAL) => ActionError::NotFound { pid },
            _ => classify_errno("pidfd_open", pid, error),
        });
    }
    let fd = i32::try_from(fd).map_err(|_| ActionError::NotFound { pid })?;
    // SAFETY: a non-negative result of `pidfd_open` is a new descriptor that nothing
    // else owns.
    Ok(unsafe { OwnedFd::from_raw_fd(fd) })
}

fn send(pidfd: &OwnedFd, signal: libc::c_int) -> io::Result<()> {
    // SAFETY: `pidfd` is an open pidfd; a null `siginfo` asks for the default
    // information and the flags word must be zero.
    let result = unsafe {
        libc::syscall(
            libc::SYS_pidfd_send_signal,
            pidfd.as_raw_fd(),
            signal,
            std::ptr::null::<libc::siginfo_t>(),
            0u32,
        )
    };
    if result == 0 {
        Ok(())
    } else {
        Err(io::Error::last_os_error())
    }
}

/// A pidfd becomes readable when its process exits, reaped or not.
fn exited(pidfd: &OwnedFd) -> io::Result<bool> {
    let mut poll = libc::pollfd {
        fd: pidfd.as_raw_fd(),
        events: libc::POLLIN,
        revents: 0,
    };
    // SAFETY: `poll` points to exactly the one `pollfd` the count declares, and a zero
    // timeout returns at once.
    let ready = unsafe { libc::poll(&mut poll, 1, 0) };
    if ready < 0 {
        return Err(io::Error::last_os_error());
    }
    Ok(ready > 0)
}

/// A pidfd serves every action, so the action does not change how a process is held.
pub(crate) fn pin(pid: u32, _action: ProcessAction) -> Result<Pinned, ActionError> {
    hold(pid)
}

fn hold(pid: u32) -> Result<Pinned, ActionError> {
    let pidfd = pidfd_open(pid)?;
    let started_at_ms = read_stat(&process_dir(pid))
        .and_then(|stat| Clock::get().and_then(|clock| clock.started_at_ms(&stat)));
    // A pid is not reused before its process is reaped. If the process behind the pidfd
    // can still be signalled after `stat` was read, `stat` described that process. A
    // permission refusal also proves it is still there.
    match send(&pidfd, 0) {
        Err(error) if error.raw_os_error() != Some(libc::EPERM) => {
            Err(classify_errno("pidfd_send_signal", pid, error))
        }
        _ => Ok(Pinned {
            pidfd,
            pid,
            started_at_ms,
        }),
    }
}

/// Asked of a pidfd rather than of the state in `stat`: that is the first thread's, which
/// reads as a zombie while other threads are still running or still exiting.
pub(crate) fn is_running(identity: ProcessIdentity) -> bool {
    hold(identity.pid).is_ok_and(|process| {
        process.started_at_ms == Some(identity.started_at_ms)
            && matches!(process.has_exited(), Ok(false))
    })
}

impl Pinned {
    fn ensure_alive(&self) -> Result<(), ActionError> {
        if self.has_exited()? {
            return Err(ActionError::NotFound { pid: self.pid });
        }
        Ok(())
    }

    /// Linux keeps a nice value per thread, so every thread is changed.
    fn set_priority(&self, action: ProcessAction) -> Result<(), ActionError> {
        self.change_priority(|current| nice_change(action, current))
    }

    fn change_priority(&self, target: impl Fn(i32) -> Option<i32>) -> Result<(), ActionError> {
        let tasks = process_dir(self.pid).join("task");
        for _ in 0..PRIORITY_PASSES {
            let threads = numbered_dirs(&tasks)
                .map_err(|error| classify_errno("reading the thread list", self.pid, error))?;
            let mut changed = false;
            for (thread, directory) in threads {
                let Some(current) = read_stat(&directory).and_then(|stat| stat.nice) else {
                    continue;
                };
                let Some(nice) = target(current) else {
                    continue;
                };
                self.ensure_alive()?;
                // SAFETY: `setpriority` takes only integers. On Linux a thread id is a
                // valid `PRIO_PROCESS` target.
                if unsafe { libc::setpriority(libc::PRIO_PROCESS, thread, nice) } != 0 {
                    let error = io::Error::last_os_error();
                    // The thread exited between being listed and being changed.
                    if error.raw_os_error() == Some(libc::ESRCH) {
                        continue;
                    }
                    return Err(classify_errno("setpriority", self.pid, error));
                }
                changed = true;
            }
            if !changed {
                return self.ensure_alive();
            }
        }
        Err(ActionError::Os {
            call: "setpriority",
            source: io::Error::other("the process kept starting threads at another priority"),
        })
    }
}

impl PinnedProcess for Pinned {
    fn priority(&self) -> Result<PriorityLevel, ActionError> {
        read_stat(&process_dir(self.pid))
            .and_then(|stat| stat.nice)
            .map(PriorityLevel)
            .ok_or_else(|| ActionError::Os {
                call: "reading the priority",
                source: io::Error::other("the process's nice value is not readable"),
            })
    }

    fn set_priority_level(&self, level: PriorityLevel) -> Result<(), ActionError> {
        self.change_priority(|current| nice_towards(level.0, current))
    }

    fn started_at_ms(&self) -> Option<u64> {
        self.started_at_ms
    }

    fn has_exited(&self) -> Result<bool, ActionError> {
        exited(&self.pidfd).map_err(|source| ActionError::Os {
            call: "poll",
            source,
        })
    }

    fn apply(&self, action: ProcessAction) -> Result<(), ActionError> {
        match signal_for(action) {
            Some(signal) => send(&self.pidfd, signal)
                .map_err(|error| classify_errno("pidfd_send_signal", self.pid, error)),
            None => self.set_priority(action),
        }
    }
}
