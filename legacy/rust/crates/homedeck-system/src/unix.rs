//! What the Linux and macOS action paths share.

use std::io;

use crate::action::{ActionError, ProcessAction};

/// The nice value "lower priority" sets: clearly below normal, short of idle.
const LOWERED_NICE: i32 = 10;
const NORMAL_NICE: i32 = 0;

/// The signal that performs an action, or `None` for the priority actions.
pub(crate) fn signal_for(action: ProcessAction) -> Option<libc::c_int> {
    match action {
        ProcessAction::Suspend => Some(libc::SIGSTOP),
        ProcessAction::Resume => Some(libc::SIGCONT),
        ProcessAction::RequestClose => Some(libc::SIGTERM),
        ProcessAction::Kill => Some(libc::SIGKILL),
        ProcessAction::LowerPriority | ProcessAction::RestorePriority => None,
    }
}

/// The nice value an action should set, or `None` to leave it: lowering never raises
/// the priority of a nicer process, restoring never lowers a favoured one.
pub(crate) fn nice_change(action: ProcessAction, current: i32) -> Option<i32> {
    match action {
        ProcessAction::LowerPriority if current < LOWERED_NICE => Some(LOWERED_NICE),
        ProcessAction::RestorePriority if current > NORMAL_NICE => Some(NORMAL_NICE),
        _ => None,
    }
}

/// The nice value that puts a thread back to `original`, or `None` if it is there.
pub(crate) fn nice_towards(original: i32, current: i32) -> Option<i32> {
    (current != original).then_some(original)
}

pub(crate) fn classify_errno(call: &'static str, pid: u32, error: io::Error) -> ActionError {
    match error.raw_os_error() {
        Some(libc::ESRCH | libc::ENOENT) => ActionError::NotFound { pid },
        // Raising a priority without privilege is `EACCES`.
        Some(libc::EPERM | libc::EACCES) => ActionError::AccessDenied { pid },
        _ => ActionError::Os {
            call,
            source: error,
        },
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn each_action_has_its_signal() {
        assert_eq!(signal_for(ProcessAction::Suspend), Some(libc::SIGSTOP));
        assert_eq!(signal_for(ProcessAction::Resume), Some(libc::SIGCONT));
        assert_eq!(signal_for(ProcessAction::RequestClose), Some(libc::SIGTERM));
        assert_eq!(signal_for(ProcessAction::Kill), Some(libc::SIGKILL));
        assert_eq!(signal_for(ProcessAction::LowerPriority), None);
        assert_eq!(signal_for(ProcessAction::RestorePriority), None);
    }

    #[test]
    fn nice_values_only_move_in_the_requested_direction() {
        use ProcessAction::{LowerPriority, RestorePriority};
        assert_eq!(nice_change(LowerPriority, 0), Some(10));
        assert_eq!(nice_change(LowerPriority, -10), Some(10));
        assert_eq!(nice_change(LowerPriority, 10), None);
        assert_eq!(nice_change(LowerPriority, 19), None);
        assert_eq!(nice_change(RestorePriority, 10), Some(0));
        assert_eq!(nice_change(RestorePriority, 0), None);
        assert_eq!(nice_change(RestorePriority, -5), None);
        assert_eq!(nice_change(ProcessAction::Kill, 0), None);
    }

    #[test]
    fn a_thread_is_moved_only_if_it_is_not_at_the_original() {
        assert_eq!(nice_towards(5, 10), Some(5));
        assert_eq!(nice_towards(5, 5), None);
        assert_eq!(nice_towards(-3, 10), Some(-3));
    }

    #[test]
    fn errno_maps_to_the_contract_codes() {
        let code = |errno| classify_errno("c", 1, io::Error::from_raw_os_error(errno)).code();
        assert_eq!(code(libc::ESRCH), "not_found");
        assert_eq!(code(libc::EPERM), "access_denied");
        assert_eq!(code(libc::EACCES), "access_denied");
        assert_eq!(code(libc::EIO), "os");
    }
}
