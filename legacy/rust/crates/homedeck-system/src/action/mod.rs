//! The only part of this crate that changes the system. An action can be performed only
//! through a [`VerifiedTarget`], which only [`verify_target`] constructs.

mod guard;

use std::io;

use serde::{Deserialize, Serialize};

use crate::elevation::is_elevated;
use crate::model::{Protection, SystemError};
use crate::platform;
use crate::protection::HOST_RULES;

pub(crate) use guard::PinnedProcess;

/// One process, told apart from any later process that reuses its pid.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize)]
pub struct ProcessIdentity {
    pub pid: u32,
    pub started_at_ms: u64,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum ProcessAction {
    /// Windows: the below-normal priority class. Unix: nice 10. Never raises the
    /// priority of a process that is already lower.
    LowerPriority,
    /// Windows: back to the normal priority class. Unix: nice 0, which the OS refuses
    /// without privilege (`access_denied`). Never lowers the priority.
    RestorePriority,
    /// Windows: one suspension added to every thread. Unix: `SIGSTOP`.
    Suspend,
    /// Windows: one suspension removed from every thread. Unix: `SIGCONT`.
    Resume,
    /// Windows: `WM_CLOSE` to the visible top-level windows. Unix: `SIGTERM`. The
    /// process may ignore it or ask its user first.
    RequestClose,
    /// Forced termination. The process may take a moment to disappear.
    Kill,
}

/// A process priority as the operating system states it, kept so that it can be put
/// back exactly: Windows, the priority class; Linux and macOS, the nice value (on Linux
/// the one of the process's first thread).
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(transparent)]
pub struct PriorityLevel(pub i32);

#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub struct ActionOutcome {
    pub pid: u32,
    pub action: ProcessAction,
    pub name: String,
    pub exe_path: Option<String>,
    /// Set by [`ProcessAction::LowerPriority`] when it changed the priority: what it was.
    /// `None` when the process was already as low and nothing was changed.
    pub previous_priority: Option<PriorityLevel>,
}

#[derive(Debug, thiserror::Error)]
pub enum ActionError {
    #[error("homedeck is running as administrator; process actions are off")]
    Elevated,
    #[error("process {pid} is protected ({reason}) and cannot be changed")]
    Protected { pid: u32, reason: Protection },
    #[error("pid {pid} now belongs to a different process")]
    IdentityChanged { pid: u32 },
    #[error("process {pid} is not running")]
    NotFound { pid: u32 },
    #[error("the operating system denied access to process {pid}")]
    AccessDenied { pid: u32 },
    #[error("process {pid} has no visible window to close")]
    NoWindow { pid: u32 },
    #[error("this process action is not supported on this operating system")]
    Unsupported,
    #[error("{call} failed: {source}")]
    Os {
        call: &'static str,
        #[source]
        source: io::Error,
    },
    /// A suspension that failed part-way and could not be undone: some threads of the
    /// process are still suspended.
    #[error("{call} failed: {source}")]
    LeftSuspended {
        call: &'static str,
        #[source]
        source: io::Error,
    },
    #[error(transparent)]
    Inspect(#[from] SystemError),
}

impl ActionError {
    /// The stable machine-readable name of the failure.
    pub fn code(&self) -> &'static str {
        match self {
            Self::Elevated => "elevated",
            Self::Protected { .. } => "protected",
            Self::IdentityChanged { .. } => "identity_changed",
            Self::NotFound { .. } => "not_found",
            Self::AccessDenied { .. } => "access_denied",
            Self::NoWindow { .. } => "no_window",
            Self::Unsupported | Self::Inspect(SystemError::Unsupported) => "unsupported",
            Self::Os { .. } | Self::LeftSuspended { .. } | Self::Inspect(_) => "os",
        }
    }

    /// Whether the action that failed with this error left the process suspended,
    /// wholly or in part.
    pub fn left_suspended(&self) -> bool {
        matches!(self, Self::LeftSuspended { .. })
    }
}

/// A process that passed every check, still pinned by the handle (Windows) or pidfd
/// (Linux) its identity was read through. macOS has neither, and re-reads the start time
/// immediately before acting.
pub struct VerifiedTarget {
    checked: guard::Checked<platform::Pinned>,
}

impl std::fmt::Debug for VerifiedTarget {
    fn fmt(&self, formatter: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        formatter
            .debug_struct("VerifiedTarget")
            .field("identity", &self.checked.identity)
            .field("action", &self.checked.action)
            .field("name", &self.checked.name)
            .finish_non_exhaustive()
    }
}

/// Checks that `identity` still names a running process and that homedeck may perform
/// `action` on it. Elevation is never requested, and a homedeck that is itself elevated
/// refuses every action with [`ActionError::Elevated`].
pub fn verify_target(
    identity: ProcessIdentity,
    action: ProcessAction,
) -> Result<VerifiedTarget, ActionError> {
    guard::verify(
        identity,
        action,
        HOST_RULES,
        is_elevated(),
        || platform::pin(identity.pid, action),
        crate::list_processes,
    )
    .map(|checked| VerifiedTarget { checked })
}

impl VerifiedTarget {
    pub fn perform(self) -> Result<ActionOutcome, ActionError> {
        self.checked.perform()
    }

    /// Puts the priority back to `original`, taken from the outcome of the lowering, in
    /// place of the default [`ProcessAction::RestorePriority`] sets. Only a target
    /// verified for that action can do this.
    pub fn perform_restoring(self, original: PriorityLevel) -> Result<ActionOutcome, ActionError> {
        self.checked.perform_restoring(original)
    }

    pub fn name(&self) -> &str {
        &self.checked.name
    }
}

/// The processes a "kill tree" may act on: the descendants of `root` first and `root`
/// last. Protected processes and everything below them are left out; a protected `root`
/// is an error. Each entry still has to pass [`verify_target`].
pub fn process_tree(root: ProcessIdentity) -> Result<Vec<ProcessIdentity>, ActionError> {
    guard::tree(
        root,
        HOST_RULES,
        is_elevated(),
        crate::list_processes,
        is_running,
    )
}

/// Whether the process `identity` names is still running. `false` also when the OS will
/// not say.
pub fn is_running(identity: ProcessIdentity) -> bool {
    platform::is_running(identity)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn codes_are_the_contract_names() {
        let io = || io::Error::other("x");
        let cases = [
            (
                ActionError::Protected {
                    pid: 1,
                    reason: Protection::System,
                },
                "protected",
            ),
            (ActionError::Elevated, "elevated"),
            (ActionError::IdentityChanged { pid: 1 }, "identity_changed"),
            (ActionError::NotFound { pid: 1 }, "not_found"),
            (ActionError::AccessDenied { pid: 1 }, "access_denied"),
            (ActionError::NoWindow { pid: 1 }, "no_window"),
            (ActionError::Unsupported, "unsupported"),
            (
                ActionError::Os {
                    call: "c",
                    source: io(),
                },
                "os",
            ),
            (
                ActionError::Inspect(SystemError::Unsupported),
                "unsupported",
            ),
            (
                ActionError::Inspect(SystemError::Os {
                    call: "c",
                    source: io(),
                }),
                "os",
            ),
        ];
        for (error, code) in cases {
            assert_eq!(error.code(), code, "{error}");
        }
    }

    #[test]
    fn actions_use_snake_case_on_the_wire() {
        let names = [
            (ProcessAction::LowerPriority, "lower_priority"),
            (ProcessAction::RestorePriority, "restore_priority"),
            (ProcessAction::Suspend, "suspend"),
            (ProcessAction::Resume, "resume"),
            (ProcessAction::RequestClose, "request_close"),
            (ProcessAction::Kill, "kill"),
        ];
        for (action, name) in names {
            assert_eq!(serde_json::to_value(action).unwrap(), name);
            let parsed: ProcessAction = serde_json::from_value(name.into()).unwrap();
            assert_eq!(parsed, action);
        }
    }

    #[test]
    fn a_protection_error_says_why() {
        let error = ActionError::Protected {
            pid: 7,
            reason: Protection::OtherUser,
        };
        assert_eq!(
            error.to_string(),
            "process 7 is protected (other_user) and cannot be changed"
        );
    }
}
