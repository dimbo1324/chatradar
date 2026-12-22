//! Process actions against the real operating system. Every process acted on here was
//! spawned by the test acting on it.

mod support;

use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use homedeck_system::{
    ProcessAction, ProcessIdentity, Protection, Sampler, is_running, logical_cpus, process_tree,
    verify_target,
};
use support::helper::{self, WORKER_BYTES, WORKER_SPIN};
use support::{ACTIONS, Helpers, entry, eventually, identity_of};

/// Many ticks long, so a helper that is merely slow is not mistaken for a stopped one.
const SILENCE: Duration = Duration::from_millis(600);

/// The body of every helper process; does nothing in an ordinary test run.
#[test]
fn helper_process() {
    if let Ok(role) = std::env::var(helper::ROLE_VARIABLE) {
        helper::run(&role);
    }
}

fn perform(identity: ProcessIdentity, action: ProcessAction) {
    let outcome = verify_target(identity, action)
        .and_then(|target| target.perform())
        .unwrap_or_else(|error| panic!("{action:?}: {error}"));
    assert_eq!(outcome.pid, identity.pid);
    assert_eq!(outcome.action, action);
    assert!(outcome.name.starts_with("actions"), "{}", outcome.name);
}

fn refusal(identity: ProcessIdentity, action: ProcessAction) -> &'static str {
    match verify_target(identity, action) {
        // The target is dropped unperformed.
        Ok(target) => panic!("{target:?} must have been refused"),
        Err(error) => error.code(),
    }
}

fn wait_until_gone(identity: ProcessIdentity) {
    eventually("the process is gone", || !is_running(identity));
}

#[test]
fn the_test_process_itself_is_refused() {
    if support::refused_because_elevated() {
        return;
    }
    let me = entry(std::process::id()).unwrap();
    assert_eq!(me.protection, Some(Protection::Own));
    let identity = identity_of(&me);
    assert!(is_running(identity));
    for action in ACTIONS {
        assert_eq!(refusal(identity, action), "protected", "{action:?}");
    }
    assert_eq!(process_tree(identity).unwrap_err().code(), "protected");
}

#[test]
fn the_parent_of_the_test_process_is_refused() {
    if support::refused_because_elevated() {
        return;
    }
    let me = entry(std::process::id()).unwrap();
    let parent = me
        .parent_pid
        .and_then(entry)
        .expect("the test has a parent");
    assert!(
        matches!(
            parent.protection,
            Some(Protection::Own | Protection::System)
        ),
        "{parent:?}"
    );
    let identity = identity_of(&parent);
    for action in ACTIONS {
        assert_eq!(refusal(identity, action), "protected", "{action:?}");
    }
    assert_eq!(process_tree(identity).unwrap_err().code(), "protected");
}

#[test]
fn reserved_pids_are_refused_whatever_start_time_is_claimed() {
    if support::refused_because_elevated() {
        return;
    }
    let reserved: &[u32] = if cfg!(windows) { &[0, 4] } else { &[0, 1] };
    for &pid in reserved {
        let identity = ProcessIdentity {
            pid,
            started_at_ms: 1,
        };
        for action in ACTIONS {
            assert_eq!(refusal(identity, action), "protected", "pid {pid}");
        }
        assert_eq!(process_tree(identity).unwrap_err().code(), "protected");
        if let Some(listed) = entry(pid) {
            assert_eq!(listed.protection, Some(Protection::System), "{listed:?}");
        }
    }
}

#[test]
fn a_direct_child_counts_as_homedecks_own() {
    if support::refused_because_elevated() {
        return;
    }
    let (_helpers, mut child) = Helpers::direct_child("sleep");
    let listed = entry(child.id()).unwrap();
    assert_eq!(listed.parent_pid, Some(std::process::id()));
    assert_eq!(listed.protection, Some(Protection::Own));
    let identity = identity_of(&listed);
    for action in ACTIONS {
        assert_eq!(refusal(identity, action), "protected", "{action:?}");
    }
    assert_eq!(process_tree(identity).unwrap_err().code(), "protected");
    assert!(child.try_wait().unwrap().is_none(), "the child was touched");
    child.kill().unwrap();
    // Exited but not yet reaped: a zombie on Unix, a signalled handle on Windows.
    wait_until_gone(identity);
    assert_eq!(refusal(identity, ProcessAction::Kill), "not_found");
    child.wait().unwrap();
    assert!(!is_running(identity));
    assert_eq!(refusal(identity, ProcessAction::Kill), "not_found");
}

#[test]
fn a_wrong_start_time_is_a_different_process() {
    if support::refused_because_elevated() {
        return;
    }
    let (_helpers, identity) = Helpers::detached("sleep");
    for started_at_ms in [identity.started_at_ms - 1, identity.started_at_ms + 1] {
        let stale = ProcessIdentity {
            started_at_ms,
            ..identity
        };
        assert!(!is_running(stale));
        for action in ACTIONS {
            assert_eq!(refusal(stale, action), "identity_changed", "{action:?}");
        }
        assert_eq!(process_tree(stale).unwrap_err().code(), "identity_changed");
    }
    assert!(is_running(identity));
}

#[test]
fn the_reported_identity_and_figures_are_real() {
    let now_ms = || {
        u64::try_from(
            SystemTime::now()
                .duration_since(UNIX_EPOCH)
                .unwrap()
                .as_millis(),
        )
        .unwrap()
    };
    // Linux derives start times from a boot time given in whole seconds.
    let slack = 2_000;
    let before = now_ms();
    let (mut helpers, identity) = Helpers::detached("worker");
    helpers.wait_for("worked");
    let after = now_ms();
    assert!(
        (before - slack..=after + slack).contains(&identity.started_at_ms),
        "{identity:?} outside {before}..{after}"
    );
    let listed = entry(identity.pid).unwrap();
    assert_eq!(
        identity_of(&listed),
        identity,
        "the identity must be stable"
    );
    let spun = u64::try_from(WORKER_SPIN.as_millis()).unwrap();
    // Half, because the spin is measured in wall time and the machine may be busy.
    assert!(listed.cpu_time_ms.unwrap() >= spun / 2, "{listed:?}");
    assert!(listed.memory_bytes.unwrap() > WORKER_BYTES as u64 / 8);
    assert!(listed.disk_read_bytes.is_some(), "{listed:?}");
    let written = listed.disk_written_bytes.unwrap();
    // Linux counts only what reaches a block device, which a RAM disk never does.
    if cfg!(windows) {
        assert!(written >= WORKER_BYTES as u64, "{written}");
    }
}

#[test]
fn a_busy_process_shows_processor_use() {
    let (_helpers, identity) = Helpers::detached("spin");
    let mut sampler = Sampler::default();
    let read = || vec![entry(identity.pid).unwrap()];
    let first = sampler.sample(read(), Instant::now(), logical_cpus());
    assert_eq!(first[0].cpu_percent, None);
    let mut busiest = 0.0f32;
    eventually("processor use shows", || {
        std::thread::sleep(Duration::from_millis(300));
        let sample = sampler.sample(read(), Instant::now(), logical_cpus());
        busiest = sample[0].cpu_percent.unwrap();
        busiest > 0.0
    });
    assert!(busiest <= 100.0, "{busiest}");
}

#[test]
fn kill_ends_the_process_and_an_older_target_finds_nothing() {
    if support::refused_because_elevated() {
        return;
    }
    let (_helpers, identity) = Helpers::detached("sleep");
    let first = verify_target(identity, ProcessAction::Kill).unwrap();
    let second = verify_target(identity, ProcessAction::Kill).unwrap();
    assert!(is_running(identity), "verification must not act");
    first.perform().unwrap();
    wait_until_gone(identity);
    assert_eq!(second.perform().unwrap_err().code(), "not_found");
    assert_eq!(refusal(identity, ProcessAction::Kill), "not_found");
    assert_eq!(process_tree(identity).unwrap_err().code(), "not_found");
}

#[test]
fn suspend_stops_the_process_and_resume_continues_it() {
    if support::refused_because_elevated() {
        return;
    }
    let (mut helpers, identity) = Helpers::detached("tick");
    helpers.wait_for("tick");
    perform(identity, ProcessAction::Suspend);
    helpers.drain_until_quiet(SILENCE);
    helpers.assert_silent_for(SILENCE);
    assert!(is_running(identity), "a suspended process is still running");
    if cfg!(windows) {
        // Suspensions are counted per thread: two need two resumes.
        perform(identity, ProcessAction::Suspend);
        perform(identity, ProcessAction::Resume);
        helpers.assert_silent_for(SILENCE);
    }
    perform(identity, ProcessAction::Resume);
    for _ in 0..3 {
        helpers.wait_for("tick");
    }
    // Resuming a process that is not suspended changes nothing.
    perform(identity, ProcessAction::Resume);
    helpers.wait_for("tick");
}

#[test]
fn a_suspended_process_can_still_be_killed() {
    if support::refused_because_elevated() {
        return;
    }
    let (mut helpers, identity) = Helpers::detached("tick");
    helpers.wait_for("tick");
    perform(identity, ProcessAction::Suspend);
    perform(identity, ProcessAction::Kill);
    wait_until_gone(identity);
}

#[cfg(windows)]
#[test]
fn priority_is_lowered_and_restored() {
    if support::refused_because_elevated() {
        return;
    }
    use windows_sys::Win32::System::Threading::{
        BELOW_NORMAL_PRIORITY_CLASS, NORMAL_PRIORITY_CLASS,
    };
    let (_helpers, identity) = Helpers::detached("sleep");
    // Restoring first brings a helper that inherited a low class to a known state.
    perform(identity, ProcessAction::RestorePriority);
    let class = || support::os::priority_class(identity.pid);
    assert_eq!(class(), NORMAL_PRIORITY_CLASS);
    for _ in 0..2 {
        perform(identity, ProcessAction::LowerPriority);
        assert_eq!(class(), BELOW_NORMAL_PRIORITY_CLASS);
    }
    for _ in 0..2 {
        perform(identity, ProcessAction::RestorePriority);
        assert_eq!(class(), NORMAL_PRIORITY_CLASS);
    }
}

#[cfg(windows)]
#[test]
fn a_lowered_priority_is_restored_to_what_it_was_not_to_normal() {
    if support::refused_because_elevated() {
        return;
    }
    use homedeck_system::PriorityLevel;
    use windows_sys::Win32::System::Threading::{
        ABOVE_NORMAL_PRIORITY_CLASS, BELOW_NORMAL_PRIORITY_CLASS,
    };
    let (_helpers, identity) = Helpers::detached("sleep");
    support::os::set_priority_class(identity.pid, ABOVE_NORMAL_PRIORITY_CLASS);
    let class = || support::os::priority_class(identity.pid);

    let lowered = verify_target(identity, ProcessAction::LowerPriority)
        .unwrap()
        .perform()
        .unwrap();
    assert_eq!(class(), BELOW_NORMAL_PRIORITY_CLASS);
    let original = lowered.previous_priority.expect("the priority was changed");
    assert_eq!(original, PriorityLevel(ABOVE_NORMAL_PRIORITY_CLASS as i32));

    // Already low: nothing changed, so nothing to put back.
    let again = verify_target(identity, ProcessAction::LowerPriority)
        .unwrap()
        .perform()
        .unwrap();
    assert_eq!(again.previous_priority, None);

    verify_target(identity, ProcessAction::RestorePriority)
        .unwrap()
        .perform_restoring(original)
        .unwrap();
    assert_eq!(class(), ABOVE_NORMAL_PRIORITY_CLASS);
}

#[cfg(any(target_os = "linux", target_os = "macos"))]
#[test]
fn priority_is_lowered_and_restoring_reports_honestly() {
    if support::refused_because_elevated() {
        return;
    }
    let (_helpers, identity) = Helpers::detached("sleep");
    let values = || support::os::nice_values(identity.pid);
    let expected = values()[0].max(10);
    for _ in 0..2 {
        perform(identity, ProcessAction::LowerPriority);
        assert!(
            values().iter().all(|&nice| nice == expected),
            "{:?}",
            values()
        );
    }
    match verify_target(identity, ProcessAction::RestorePriority)
        .unwrap()
        .perform()
    {
        // Root, or a generous `RLIMIT_NICE`.
        Ok(_) => assert!(values().iter().all(|&nice| nice == 0), "{:?}", values()),
        Err(error) => {
            assert_eq!(error.code(), "access_denied", "{error}");
            assert!(values().iter().all(|&nice| nice == expected));
        }
    }
}

#[cfg(unix)]
#[test]
fn request_close_terminates_the_process() {
    if support::refused_because_elevated() {
        return;
    }
    let (_helpers, identity) = Helpers::detached("sleep");
    perform(identity, ProcessAction::RequestClose);
    wait_until_gone(identity);
}

#[cfg(windows)]
#[test]
fn request_close_closes_a_visible_window() {
    if support::refused_because_elevated() {
        return;
    }
    let (mut helpers, identity) = Helpers::detached("window");
    perform(identity, ProcessAction::RequestClose);
    helpers.wait_for("closed");
    wait_until_gone(identity);
}

#[cfg(windows)]
#[test]
fn request_close_needs_a_visible_window() {
    if support::refused_because_elevated() {
        return;
    }
    for role in ["sleep", "hidden-window"] {
        let (_helpers, identity) = Helpers::detached(role);
        let error = verify_target(identity, ProcessAction::RequestClose)
            .unwrap()
            .perform()
            .unwrap_err();
        assert_eq!(error.code(), "no_window", "{role}: {error}");
        assert!(is_running(identity), "{role} must be left alone");
    }
}

#[test]
fn a_tree_is_listed_leaves_first_and_can_be_killed_in_that_order() {
    if support::refused_because_elevated() {
        return;
    }
    let (mut helpers, root) = Helpers::detached("tree");
    let mut spawned = std::collections::HashMap::new();
    for _ in 0..3 {
        let (role, identity) = helpers.adopt_ready();
        spawned.insert(role, identity);
    }
    let tree = process_tree(root).unwrap();
    let position = |identity: ProcessIdentity| {
        tree.iter()
            .position(|&listed| listed == identity)
            .unwrap_or_else(|| panic!("{identity:?} missing from {tree:?}"))
    };
    let [sleep, branch, leaf] = ["sleep", "branch", "leaf"].map(|role| spawned[role]);
    assert_eq!(position(root), tree.len() - 1, "the root comes last");
    assert!(position(leaf) < position(branch), "{tree:?}");
    position(sleep);
    // A console host the OS may add under a helper is the only other thing allowed.
    for &other in &tree {
        if ![root, sleep, branch, leaf].contains(&other) {
            let name = entry(other.pid).map(|process| process.name);
            assert_eq!(name.as_deref(), Some("conhost.exe"), "{tree:?}");
        }
    }
    let subtree = process_tree(branch).unwrap();
    assert!(subtree.contains(&leaf) && !subtree.contains(&sleep));
    assert_eq!(subtree.last(), Some(&branch));

    for &identity in &tree {
        if [root, sleep, branch, leaf].contains(&identity) {
            perform(identity, ProcessAction::Kill);
            wait_until_gone(identity);
        }
    }
}
