//! The order of the checks, independent of the operating system so every branch can be
//! tested with a stand-in process.

use super::{ActionError, ActionOutcome, PriorityLevel, ProcessAction, ProcessIdentity};
use crate::model::{ProcessInfo, Protection, SystemError};
use crate::protection::Rules;
use crate::tree;

/// A process held by whatever the OS offers to make an action reach the process that was
/// checked and no other.
pub(crate) trait PinnedProcess {
    /// Read through the pin itself.
    fn started_at_ms(&self) -> Option<u64>;
    fn has_exited(&self) -> Result<bool, ActionError>;
    fn apply(&self, action: ProcessAction) -> Result<(), ActionError>;
    fn priority(&self) -> Result<PriorityLevel, ActionError>;
    fn set_priority_level(&self, level: PriorityLevel) -> Result<(), ActionError>;
}

pub(crate) struct Checked<P> {
    pinned: P,
    pub(crate) identity: ProcessIdentity,
    pub(crate) action: ProcessAction,
    pub(crate) name: String,
    exe_path: Option<String>,
}

impl<P: PinnedProcess> Checked<P> {
    pub(crate) fn perform(self) -> Result<ActionOutcome, ActionError> {
        let pid = self.identity.pid;
        if self.pinned.has_exited()? {
            return Err(ActionError::NotFound { pid });
        }
        let before = match self.action {
            ProcessAction::LowerPriority => Some(self.pinned.priority()?),
            _ => None,
        };
        self.pinned.apply(self.action)?;
        // A priority that cannot be read afterwards is taken as changed: an original
        // that is restored over an unchanged priority harms nothing.
        let previous_priority =
            before.filter(|&before| self.pinned.priority().ok() != Some(before));
        Ok(self.outcome(previous_priority))
    }

    pub(crate) fn perform_restoring(
        self,
        original: PriorityLevel,
    ) -> Result<ActionOutcome, ActionError> {
        if self.action != ProcessAction::RestorePriority {
            return Err(ActionError::Unsupported);
        }
        if self.pinned.has_exited()? {
            return Err(ActionError::NotFound {
                pid: self.identity.pid,
            });
        }
        self.pinned.set_priority_level(original)?;
        Ok(self.outcome(None))
    }

    fn outcome(self, previous_priority: Option<PriorityLevel>) -> ActionOutcome {
        ActionOutcome {
            pid: self.identity.pid,
            action: self.action,
            name: self.name,
            exe_path: self.exe_path,
            previous_priority,
        }
    }
}

fn protected(pid: u32, reason: Protection) -> ActionError {
    ActionError::Protected { pid, reason }
}

/// The listed entry for `identity`, refused if it is another process or protected.
fn actionable(
    processes: &[ProcessInfo],
    identity: ProcessIdentity,
) -> Result<&ProcessInfo, ActionError> {
    let pid = identity.pid;
    let entry = processes
        .iter()
        .find(|process| process.pid == pid)
        .ok_or(ActionError::NotFound { pid })?;
    if entry
        .started_at_ms
        .is_some_and(|started| started != identity.started_at_ms)
    {
        return Err(ActionError::IdentityChanged { pid });
    }
    if let Some(reason) = entry.protection {
        return Err(protected(pid, reason));
    }
    if entry.started_at_ms.is_none() {
        return Err(protected(pid, Protection::Unidentified));
    }
    Ok(entry)
}

/// `list` runs after `pin`, so the entry it returns for the pid describes the pinned
/// process, or the identity check fails.
pub(crate) fn verify<P: PinnedProcess>(
    identity: ProcessIdentity,
    action: ProcessAction,
    rules: &Rules,
    elevated: bool,
    pin: impl FnOnce() -> Result<P, ActionError>,
    list: impl FnOnce() -> Result<Vec<ProcessInfo>, SystemError>,
) -> Result<Checked<P>, ActionError> {
    if elevated {
        return Err(ActionError::Elevated);
    }
    let pid = identity.pid;
    if rules.is_reserved(pid) {
        return Err(protected(pid, Protection::System));
    }
    let pinned = match pin() {
        Ok(pinned) => pinned,
        // Being refused a handle is expected for exactly the processes that are
        // protected, and saying which is more useful than "access denied".
        Err(denied @ ActionError::AccessDenied { .. }) => {
            actionable(&list()?, identity)?;
            return Err(denied);
        }
        Err(error) => return Err(error),
    };
    let started = pinned.started_at_ms();
    if started.is_some_and(|started| started != identity.started_at_ms) {
        return Err(ActionError::IdentityChanged { pid });
    }
    if pinned.has_exited()? {
        return Err(ActionError::NotFound { pid });
    }
    let processes = list()?;
    let entry = actionable(&processes, identity)?;
    if started.is_none() {
        return Err(protected(pid, Protection::Unidentified));
    }
    Ok(Checked {
        name: entry.name.clone(),
        exe_path: entry.exe_path.clone(),
        pinned,
        identity,
        action,
    })
}

/// A listing can still show a process that has exited but not been reaped, so each
/// entry is asked whether it is running.
pub(crate) fn tree(
    root: ProcessIdentity,
    rules: &Rules,
    elevated: bool,
    list: impl FnOnce() -> Result<Vec<ProcessInfo>, SystemError>,
    is_running: impl Fn(ProcessIdentity) -> bool,
) -> Result<Vec<ProcessIdentity>, ActionError> {
    if elevated {
        return Err(ActionError::Elevated);
    }
    if rules.is_reserved(root.pid) {
        return Err(protected(root.pid, Protection::System));
    }
    let processes = list()?;
    let entry = actionable(&processes, root)?;
    if !is_running(root) {
        return Err(ActionError::NotFound { pid: root.pid });
    }
    Ok(tree::descendants_first(&processes, entry)
        .into_iter()
        .filter_map(|process| {
            Some(ProcessIdentity {
                pid: process.pid,
                started_at_ms: process.started_at_ms?,
            })
        })
        .filter(|&identity| is_running(identity))
        .collect())
}

#[cfg(test)]
mod tests {
    use std::cell::RefCell;
    use std::rc::Rc;

    use super::*;
    use crate::protection::{LINUX_RULES, WINDOWS_RULES};

    const TARGET: ProcessIdentity = ProcessIdentity {
        pid: 900,
        started_at_ms: 1_000,
    };

    #[derive(Clone)]
    struct Fake {
        started: Option<u64>,
        exited: Rc<RefCell<bool>>,
        applied: Rc<RefCell<Vec<ProcessAction>>>,
        level: Rc<RefCell<i32>>,
    }

    impl Fake {
        fn running(started: Option<u64>) -> Self {
            Self {
                started,
                exited: Rc::default(),
                applied: Rc::default(),
                level: Rc::default(),
            }
        }
    }

    impl PinnedProcess for Fake {
        fn started_at_ms(&self) -> Option<u64> {
            self.started
        }

        fn has_exited(&self) -> Result<bool, ActionError> {
            Ok(*self.exited.borrow())
        }

        fn apply(&self, action: ProcessAction) -> Result<(), ActionError> {
            self.applied.borrow_mut().push(action);
            if action == ProcessAction::LowerPriority {
                *self.level.borrow_mut() = 10;
            }
            Ok(())
        }

        fn priority(&self) -> Result<PriorityLevel, ActionError> {
            Ok(PriorityLevel(*self.level.borrow()))
        }

        fn set_priority_level(&self, level: PriorityLevel) -> Result<(), ActionError> {
            *self.level.borrow_mut() = level.0;
            Ok(())
        }
    }

    fn entry(pid: u32, started: Option<u64>, protection: Option<Protection>) -> ProcessInfo {
        let mut info = ProcessInfo::bare(pid, "victim".to_owned());
        info.exe_path = Some("/opt/victim".to_owned());
        info.started_at_ms = started;
        info.protection = protection;
        info
    }

    fn check(
        pinned: Result<Fake, ActionError>,
        listed: Vec<ProcessInfo>,
    ) -> Result<Checked<Fake>, ActionError> {
        verify(
            TARGET,
            ProcessAction::Kill,
            &LINUX_RULES,
            false,
            || pinned,
            || Ok(listed),
        )
    }

    fn code(result: Result<Checked<Fake>, ActionError>) -> &'static str {
        result.map_or_else(|error| error.code(), |_| "ok")
    }

    fn good_entry() -> Vec<ProcessInfo> {
        vec![entry(900, Some(1_000), None)]
    }

    #[test]
    fn a_matching_unprotected_process_is_verified_and_acted_on_once() {
        let fake = Fake::running(Some(1_000));
        let checked = check(Ok(fake.clone()), good_entry()).unwrap();
        assert!(
            fake.applied.borrow().is_empty(),
            "verification must not act"
        );
        let outcome = checked.perform().unwrap();
        assert_eq!(outcome.pid, 900);
        assert_eq!(outcome.name, "victim");
        assert_eq!(outcome.exe_path.as_deref(), Some("/opt/victim"));
        assert_eq!(*fake.applied.borrow(), [ProcessAction::Kill]);
    }

    fn verified_for(action: ProcessAction, fake: &Fake) -> Checked<Fake> {
        verify(
            TARGET,
            action,
            &LINUX_RULES,
            false,
            || Ok(fake.clone()),
            || Ok(good_entry()),
        )
        .unwrap()
    }

    #[test]
    fn lowering_reports_the_priority_it_replaced_and_restoring_puts_it_back() {
        let fake = Fake::running(Some(1_000));
        *fake.level.borrow_mut() = 5;
        let lowered = verified_for(ProcessAction::LowerPriority, &fake)
            .perform()
            .unwrap();
        assert_eq!(lowered.previous_priority, Some(PriorityLevel(5)));
        assert_eq!(*fake.level.borrow(), 10);

        let restored = verified_for(ProcessAction::RestorePriority, &fake)
            .perform_restoring(PriorityLevel(5))
            .unwrap();
        assert_eq!(restored.previous_priority, None);
        assert_eq!(*fake.level.borrow(), 5);
    }

    #[test]
    fn lowering_what_is_already_low_reports_nothing_to_restore() {
        let fake = Fake::running(Some(1_000));
        *fake.level.borrow_mut() = 10;
        let outcome = verified_for(ProcessAction::LowerPriority, &fake)
            .perform()
            .unwrap();
        assert_eq!(outcome.previous_priority, None);
    }

    #[test]
    fn only_a_target_verified_to_restore_can_restore_a_level() {
        let fake = Fake::running(Some(1_000));
        let refused = verified_for(ProcessAction::Kill, &fake)
            .perform_restoring(PriorityLevel(0))
            .unwrap_err();
        assert_eq!(refused.code(), "unsupported");
        assert!(fake.applied.borrow().is_empty());
    }

    #[test]
    fn reserved_pids_are_refused_before_anything_is_opened() {
        for pid in [0, 1, 4] {
            let identity = ProcessIdentity {
                pid,
                started_at_ms: 1,
            };
            let result = verify(
                identity,
                ProcessAction::Kill,
                &WINDOWS_RULES,
                false,
                || -> Result<Fake, ActionError> { panic!("a reserved pid must not be opened") },
                || panic!("a reserved pid needs no listing"),
            );
            assert_eq!(code(result), "protected");
            let tree = tree(
                identity,
                &WINDOWS_RULES,
                false,
                || panic!("no listing"),
                |_| true,
            );
            assert_eq!(tree.unwrap_err().code(), "protected");
        }
    }

    const EVERY_ACTION: [ProcessAction; 6] = [
        ProcessAction::LowerPriority,
        ProcessAction::RestorePriority,
        ProcessAction::Suspend,
        ProcessAction::Resume,
        ProcessAction::RequestClose,
        ProcessAction::Kill,
    ];

    #[test]
    fn an_elevated_homedeck_refuses_every_action_before_touching_anything() {
        for action in EVERY_ACTION {
            let result = verify(
                TARGET,
                action,
                &LINUX_RULES,
                true,
                || -> Result<Fake, ActionError> { panic!("an elevated homedeck must not open") },
                || panic!("an elevated homedeck needs no listing"),
            );
            assert_eq!(code(result), "elevated", "{action:?}");
        }
        let tree = tree(
            TARGET,
            &LINUX_RULES,
            true,
            || panic!("no listing"),
            |_| true,
        );
        assert_eq!(tree.unwrap_err().code(), "elevated");
    }

    #[test]
    fn a_homedeck_that_is_not_elevated_acts_as_before() {
        for action in EVERY_ACTION {
            let fake = Fake::running(Some(1_000));
            assert!(verified_for(action, &fake).perform().is_ok(), "{action:?}");
        }
    }

    #[test]
    fn a_different_start_time_on_the_pin_is_refused() {
        let fake = Fake::running(Some(2_000));
        assert_eq!(code(check(Ok(fake), good_entry())), "identity_changed");
    }

    #[test]
    fn a_different_start_time_in_the_listing_is_refused() {
        let listed = vec![entry(900, Some(2_000), None)];
        assert_eq!(
            code(check(Ok(Fake::running(Some(1_000))), listed)),
            "identity_changed"
        );
    }

    #[test]
    fn a_protected_process_is_refused_with_its_reason() {
        for reason in [
            Protection::System,
            Protection::Own,
            Protection::OtherUser,
            Protection::Unidentified,
        ] {
            let listed = vec![entry(900, Some(1_000), Some(reason))];
            let result = check(Ok(Fake::running(Some(1_000))), listed);
            assert!(matches!(
                result.map(|_| ()),
                Err(ActionError::Protected { reason: found, .. }) if found == reason
            ));
        }
    }

    #[test]
    fn a_pin_without_a_start_time_is_unidentified() {
        let result = check(Ok(Fake::running(None)), good_entry());
        assert!(matches!(
            result.map(|_| ()),
            Err(ActionError::Protected {
                reason: Protection::Unidentified,
                ..
            })
        ));
    }

    #[test]
    fn an_exited_or_unlisted_process_is_not_found() {
        let fake = Fake::running(Some(1_000));
        *fake.exited.borrow_mut() = true;
        assert_eq!(code(check(Ok(fake), good_entry())), "not_found");
        assert_eq!(
            code(check(Ok(Fake::running(Some(1_000))), Vec::new())),
            "not_found"
        );
    }

    #[test]
    fn a_process_that_exits_after_verification_is_not_acted_on() {
        let fake = Fake::running(Some(1_000));
        let checked = check(Ok(fake.clone()), good_entry()).unwrap();
        *fake.exited.borrow_mut() = true;
        assert_eq!(checked.perform().unwrap_err().code(), "not_found");
        assert!(fake.applied.borrow().is_empty());
    }

    #[test]
    fn a_refused_pin_is_explained_by_the_listing() {
        let denied = || Err(ActionError::AccessDenied { pid: 900 });
        assert_eq!(code(check(denied(), good_entry())), "access_denied");
        assert_eq!(code(check(denied(), Vec::new())), "not_found");
        let other = vec![entry(900, Some(1_000), Some(Protection::OtherUser))];
        assert_eq!(code(check(denied(), other)), "protected");
        let unknown = vec![entry(900, None, Some(Protection::Unidentified))];
        assert_eq!(code(check(denied(), unknown)), "protected");
        let reused = vec![entry(900, Some(5), None)];
        assert_eq!(code(check(denied(), reused)), "identity_changed");
    }

    #[test]
    fn other_pin_failures_pass_through() {
        let gone = Err(ActionError::NotFound { pid: 900 });
        assert_eq!(code(check(gone, good_entry())), "not_found");
    }

    #[test]
    fn a_tree_lists_actionable_identities_with_the_root_last() {
        let root = entry(900, Some(1_000), None);
        let mut child = entry(901, Some(1_001), None);
        child.parent_pid = Some(900);
        let mut guarded = entry(902, Some(1_002), Some(Protection::Own));
        guarded.parent_pid = Some(900);
        let listed = vec![root, child, guarded];
        let identities = tree(TARGET, &LINUX_RULES, false, || Ok(listed), |_| true).unwrap();
        let pids: Vec<_> = identities
            .iter()
            .map(|identity| (identity.pid, identity.started_at_ms))
            .collect();
        assert_eq!(pids, [(901, 1_001), (900, 1_000)]);
    }

    #[test]
    fn a_tree_leaves_out_what_has_exited() {
        let mut zombie = entry(901, Some(1_001), None);
        zombie.parent_pid = Some(900);
        let listed = vec![entry(900, Some(1_000), None), zombie];
        let running = |identity: ProcessIdentity| identity.pid == 900;
        let identities = tree(TARGET, &LINUX_RULES, false, || Ok(listed.clone()), running).unwrap();
        assert_eq!(identities, [TARGET]);
        let result = tree(TARGET, &LINUX_RULES, false, || Ok(listed), |_| false);
        assert_eq!(result.unwrap_err().code(), "not_found");
    }

    #[test]
    fn a_tree_refuses_a_wrong_or_protected_root() {
        let refused = |listed: Vec<ProcessInfo>| {
            tree(TARGET, &LINUX_RULES, false, || Ok(listed), |_| true)
                .unwrap_err()
                .code()
        };
        let reused = vec![entry(900, Some(5), None)];
        assert_eq!(refused(reused), "identity_changed");
        let own = vec![entry(900, Some(1_000), Some(Protection::Own))];
        assert_eq!(refused(own), "protected");
        assert_eq!(refused(Vec::new()), "not_found");
    }
}
