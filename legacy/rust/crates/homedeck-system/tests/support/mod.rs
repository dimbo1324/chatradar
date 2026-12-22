//! Throwaway processes for the action tests: this test binary run again in a helper
//! role. Nothing outside what is spawned here is ever acted on.
//!
//! homedeck refuses to touch its own descendants, so a process a test may act on is
//! started by a launcher that exits at once, which leaves it outside the test's family.

pub(crate) mod helper;
pub(crate) mod os;

use std::io::{BufRead, BufReader};
use std::process::{Child, Command, Stdio};
use std::sync::mpsc::{Receiver, RecvTimeoutError, channel};
use std::thread;
use std::time::{Duration, Instant};

use homedeck_system::{
    ProcessAction, ProcessIdentity, ProcessInfo, is_running, list_processes, verify_target,
};
use tempfile::TempDir;

pub(crate) const ACTIONS: [ProcessAction; 6] = [
    ProcessAction::LowerPriority,
    ProcessAction::RestorePriority,
    ProcessAction::Suspend,
    ProcessAction::Resume,
    ProcessAction::RequestClose,
    ProcessAction::Kill,
];
/// Generous, so a loaded CI machine does not fail a test that is merely slow.
pub(crate) const PATIENCE: Duration = Duration::from_secs(20);
const POLL: Duration = Duration::from_millis(20);

pub(crate) fn eventually(what: &str, mut condition: impl FnMut() -> bool) {
    let deadline = Instant::now() + PATIENCE;
    while !condition() {
        assert!(Instant::now() < deadline, "timed out waiting until {what}");
        thread::sleep(POLL);
    }
}

/// Under root or an elevated administrator every action is refused, which is the correct
/// behaviour there: asserts exactly that and returns `true`, so the caller's test, which
/// expects the actions to work, stops. Returns `false` at once otherwise.
pub(crate) fn refused_because_elevated() -> bool {
    if !homedeck_system::is_elevated() {
        return false;
    }
    let (_helpers, identity) = Helpers::detached("sleep");
    for action in ACTIONS {
        let refused = verify_target(identity, action).map(|_| ()).unwrap_err();
        assert_eq!(refused.code(), "elevated", "{action:?}");
    }
    let tree = homedeck_system::process_tree(identity).unwrap_err();
    assert_eq!(tree.code(), "elevated");
    assert!(is_running(identity), "a refused action must not act");
    true
}

pub(crate) fn entry(pid: u32) -> Option<ProcessInfo> {
    list_processes()
        .unwrap()
        .into_iter()
        .find(|process| process.pid == pid)
}

pub(crate) fn identity_of(process: &ProcessInfo) -> ProcessIdentity {
    ProcessIdentity {
        pid: process.pid,
        started_at_ms: process
            .started_at_ms
            .unwrap_or_else(|| panic!("no start time for {process:?}")),
    }
}

/// A report a helper wrote: `@word argument...@`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub(crate) struct Report(pub(crate) Vec<String>);

fn parse_reports(line: &str) -> impl Iterator<Item = Report> + '_ {
    // The test harness writes on the same stream, possibly on the same line.
    line.split('@')
        .skip(1)
        .step_by(2)
        .map(|text| Report(text.split_whitespace().map(str::to_owned).collect()))
}

/// The helpers' shared output and the file whose removal tells them all to exit.
pub(crate) struct Helpers {
    reports: Receiver<Report>,
    lease: TempDir,
    spawned: Vec<ProcessIdentity>,
}

fn command(role: &str, lease: &TempDir) -> Command {
    let mut command = Command::new(std::env::current_exe().unwrap());
    command
        .args([
            "helper_process",
            "--exact",
            "--nocapture",
            "--test-threads=1",
        ])
        .env(helper::ROLE_VARIABLE, role)
        .env(helper::LEASE_VARIABLE, helper::create_lease(lease.path()))
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null());
    leave_the_runners_process_group(&mut command);
    command
}

/// The tests stop helpers with `SIGSTOP`. In the test runner's own process group a stopped
/// member can make the kernel signal the whole group, the CI agent included, so every
/// helper family gets a group of its own.
fn leave_the_runners_process_group(command: &mut Command) {
    #[cfg(unix)]
    std::os::unix::process::CommandExt::process_group(command, 0);
    #[cfg(not(unix))]
    let _ = command;
}

fn listen(child: &mut Child) -> Receiver<Report> {
    let output = BufReader::new(child.stdout.take().unwrap());
    let (sender, receiver) = channel();
    thread::spawn(move || {
        for line in output.lines().map_while(Result::ok) {
            for report in parse_reports(&line) {
                if sender.send(report).is_err() {
                    return;
                }
            }
        }
    });
    receiver
}

impl Helpers {
    /// A direct child of the test, which homedeck therefore treats as its own.
    pub(crate) fn direct_child(role: &str) -> (Self, Child) {
        let lease = tempfile::tempdir().unwrap();
        let mut child = command(role, &lease).spawn().unwrap();
        let mut helpers = Self {
            reports: listen(&mut child),
            lease,
            spawned: Vec::new(),
        };
        helpers.wait_for("ready");
        (helpers, child)
    }

    /// A process in `role` that is outside the test's family, and its identity.
    pub(crate) fn detached(role: &str) -> (Self, ProcessIdentity) {
        let lease = tempfile::tempdir().unwrap();
        let mut launcher = command(&format!("{}{role}", helper::LAUNCH_PREFIX), &lease)
            .spawn()
            .unwrap();
        let reports = listen(&mut launcher);
        assert!(launcher.wait().unwrap().success(), "the launcher failed");
        drop(launcher);
        let mut helpers = Self {
            reports,
            lease,
            spawned: Vec::new(),
        };
        let identity = helpers.adopt_ready().1;
        (helpers, identity)
    }

    /// Waits for the next helper to report ready and returns its role and identity.
    pub(crate) fn adopt_ready(&mut self) -> (String, ProcessIdentity) {
        let report = self.wait_for("ready");
        let pid: u32 = report.0[1].parse().unwrap();
        let role = report.0[2].clone();
        let mut found = None;
        eventually("the helper is listed as actionable", || {
            found = entry(pid).filter(|process| process.protection.is_none());
            found.is_some()
        });
        let identity = identity_of(&found.unwrap());
        self.spawned.push(identity);
        (role, identity)
    }

    /// The next report that starts with `word`; others are discarded.
    pub(crate) fn wait_for(&mut self, word: &str) -> Report {
        let deadline = Instant::now() + PATIENCE;
        loop {
            let left = deadline.saturating_duration_since(Instant::now());
            let report = self
                .reports
                .recv_timeout(left)
                .unwrap_or_else(|error| panic!("no `{word}` report: {error}"));
            if report.0.first().is_some_and(|first| first == word) {
                return report;
            }
        }
    }

    /// Reads until nothing has arrived for `quiet`; panics if the output never pauses.
    pub(crate) fn drain_until_quiet(&mut self, quiet: Duration) {
        let deadline = Instant::now() + PATIENCE;
        loop {
            assert!(Instant::now() < deadline, "the output never went quiet");
            match self.reports.recv_timeout(quiet) {
                Ok(_) => {}
                Err(RecvTimeoutError::Timeout) => return,
                Err(RecvTimeoutError::Disconnected) => panic!("the helper is gone"),
            }
        }
    }

    pub(crate) fn assert_silent_for(&mut self, period: Duration) {
        match self.reports.recv_timeout(period) {
            Err(RecvTimeoutError::Timeout) => {}
            other => panic!("expected silence, got {other:?}"),
        }
    }
}

impl Drop for Helpers {
    fn drop(&mut self) {
        // A suspended helper cannot notice its lease disappearing, so whatever is still
        // running is killed first. Removing the lease directory catches the rest.
        for &identity in &self.spawned {
            if is_running(identity)
                && let Ok(target) = verify_target(identity, ProcessAction::Kill)
            {
                let _already_gone = target.perform();
            }
        }
        let _removed_with_the_directory = std::fs::remove_dir_all(self.lease.path());
    }
}

#[test]
fn reports_are_found_inside_harness_output() {
    let line = "test helper_process ... @ready 12 sleep@@tick@";
    let found: Vec<Report> = parse_reports(line).collect();
    assert_eq!(found.len(), 2);
    assert_eq!(found[0].0, ["ready", "12", "sleep"]);
    assert_eq!(found[1].0, ["tick"]);
}
