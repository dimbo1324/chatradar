//! What a helper process does in each role. A helper exits when its lease file goes
//! away, and after a minute whatever happens.

use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio, exit};
use std::thread;
use std::time::{Duration, Instant};

pub(crate) const ROLE_VARIABLE: &str = "HOMEDECK_SYSTEM_TEST_HELPER";
pub(crate) const LEASE_VARIABLE: &str = "HOMEDECK_SYSTEM_TEST_LEASE";
pub(crate) const LAUNCH_PREFIX: &str = "launch:";

/// How much the `worker` role writes to disk before reporting.
pub(crate) const WORKER_BYTES: usize = 4 * 1024 * 1024;
/// How long the `worker` role keeps a processor busy before reporting.
pub(crate) const WORKER_SPIN: Duration = Duration::from_millis(400);

const LIFETIME: Duration = Duration::from_secs(60);
const BEAT: Duration = Duration::from_millis(10);
const LEASE_FILE: &str = "lease";

pub(crate) fn create_lease(directory: &Path) -> PathBuf {
    let path = directory.join(LEASE_FILE);
    std::fs::write(&path, b"").unwrap();
    path
}

pub(crate) fn report(text: &str) {
    let mut output = std::io::stdout();
    // Nobody is listening any more: there is nothing left to do.
    if writeln!(output, "@{text}@")
        .and_then(|()| output.flush())
        .is_err()
    {
        exit(0);
    }
}

fn ready(role: &str) {
    report(&format!("ready {} {role}", std::process::id()));
}

struct Lease {
    path: PathBuf,
    expires: Instant,
}

impl Lease {
    fn current() -> Self {
        Self {
            path: std::env::var_os(LEASE_VARIABLE).unwrap().into(),
            expires: Instant::now() + LIFETIME,
        }
    }

    fn held(&self) -> bool {
        Instant::now() < self.expires && self.path.exists()
    }

    fn wait_out(&self) -> ! {
        while self.held() {
            thread::sleep(BEAT);
        }
        exit(0);
    }
}

/// Starts another helper that shares this one's output. It is deliberately not waited
/// for: the tests decide how each helper ends.
fn spawn(role: &str) {
    let spawned = Command::new(std::env::current_exe().unwrap())
        .args([
            "helper_process",
            "--exact",
            "--nocapture",
            "--test-threads=1",
        ])
        .env(ROLE_VARIABLE, role)
        .stdin(Stdio::null())
        .stdout(Stdio::inherit())
        .stderr(Stdio::null())
        .spawn();
    assert!(spawned.is_ok(), "{spawned:?}");
}

fn spin(period: Duration) {
    let start = Instant::now();
    let mut value = 0u64;
    while start.elapsed() < period {
        value = std::hint::black_box(value.wrapping_mul(31).wrapping_add(1));
    }
}

pub(crate) fn run(role: &str) -> ! {
    if let Some(detached) = role.strip_prefix(LAUNCH_PREFIX) {
        spawn(detached);
        exit(0);
    }
    let lease = Lease::current();
    match role {
        "sleep" | "leaf" => ready(role),
        "branch" => {
            ready(role);
            spawn("leaf");
        }
        "tree" => {
            ready(role);
            spawn("sleep");
            spawn("branch");
        }
        "tick" => {
            ready(role);
            while lease.held() {
                report("tick");
                thread::sleep(BEAT);
            }
        }
        "spin" => {
            ready(role);
            while lease.held() {
                spin(BEAT);
            }
        }
        "worker" => {
            ready(role);
            let scratch = lease.path.with_file_name("scratch");
            std::fs::write(scratch, vec![7u8; WORKER_BYTES]).unwrap();
            spin(WORKER_SPIN);
            report("worked");
        }
        #[cfg(windows)]
        "window" => super::os::run_window(true, || lease.held(), || ready(role)),
        #[cfg(windows)]
        "hidden-window" => super::os::run_window(false, || lease.held(), || ready(role)),
        other => panic!("unknown helper role {other}"),
    }
    lease.wait_out();
}
