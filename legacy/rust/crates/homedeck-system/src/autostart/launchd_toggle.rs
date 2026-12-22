//! Switching a macOS launch agent of the current user through `launchctl`'s override
//! database (`launchctl disable` / `enable` on the user's `gui/<uid>` domain), which is
//! what the system's own tools do. The property list itself is never rewritten, and a
//! disabled agent is only stopped from loading at the next login: nothing is unloaded.

use std::collections::HashMap;
use std::io;
#[cfg(target_os = "macos")]
use std::process::Command;

use super::{AutostartEntry, AutostartError, SCOPE_USER, ToggleBlock};

#[cfg(target_os = "macos")]
pub(crate) const LAUNCHCTL: &str = "/bin/launchctl";
const SOURCE_LAUNCH_AGENT: &str = "launch_agent";

pub(crate) struct LaunchctlOutput {
    pub(crate) success: bool,
    pub(crate) stdout: String,
}

/// Runs `launchctl`. Tests substitute a recorder.
pub(crate) trait Launchctl {
    fn run(&self, arguments: &[&str]) -> io::Result<LaunchctlOutput>;
}

#[cfg(target_os = "macos")]
pub(crate) struct SystemLaunchctl;

#[cfg(target_os = "macos")]
impl Launchctl for SystemLaunchctl {
    fn run(&self, arguments: &[&str]) -> io::Result<LaunchctlOutput> {
        let output = Command::new(LAUNCHCTL).args(arguments).output()?;
        Ok(LaunchctlOutput {
            success: output.status.success(),
            stdout: String::from_utf8_lossy(&output.stdout).into_owned(),
        })
    }
}

fn domain(uid: u32) -> String {
    format!("gui/{uid}")
}

/// The override database's answer per label: `true` for enabled. A failing `launchctl`
/// means no overrides are known, not an error: the property lists are still read.
pub(crate) fn overrides(launchctl: &dyn Launchctl, uid: u32) -> HashMap<String, bool> {
    let domain = domain(uid);
    match launchctl.run(&["print-disabled", &domain]) {
        Ok(output) if output.success => parse_print_disabled(&output.stdout),
        _ => HashMap::new(),
    }
}

/// Lines of the form `"label" => disabled` (current macOS) or `=> true` (older).
fn parse_print_disabled(text: &str) -> HashMap<String, bool> {
    text.lines()
        .filter_map(|line| {
            let (label, state) = line.split_once("=>")?;
            let label = label.trim().strip_prefix('"')?.strip_suffix('"')?;
            let enabled = match state.trim().trim_end_matches(';') {
                "disabled" | "true" => false,
                "enabled" | "false" => true,
                _ => return None,
            };
            Some((label.to_owned(), enabled))
        })
        .collect()
}

fn valid_label(label: &str) -> bool {
    !label.is_empty()
        && label.len() <= 512
        && !label.contains(['/', '\0'])
        && !label.chars().any(char::is_control)
}

pub(crate) fn set_enabled(
    launchctl: &dyn Launchctl,
    uid: u32,
    entry: &AutostartEntry,
    enabled: bool,
) -> Result<(), AutostartError> {
    if entry.scope != SCOPE_USER {
        return Err(AutostartError::NotToggleable(ToggleBlock::MachineWide));
    }
    if entry.source != SOURCE_LAUNCH_AGENT {
        return Err(AutostartError::NotToggleable(ToggleBlock::Unsupported));
    }
    if !valid_label(&entry.name) {
        return Err(AutostartError::NotToggleable(ToggleBlock::Unreadable));
    }
    let service = format!("{}/{}", domain(uid), entry.name);
    let verb = if enabled { "enable" } else { "disable" };
    let output = launchctl
        .run(&[verb, &service])
        .map_err(|source| AutostartError::Os {
            call: "launchctl",
            source,
        })?;
    if output.success {
        Ok(())
    } else {
        Err(AutostartError::Os {
            call: "launchctl",
            source: io::Error::other(format!("`launchctl {verb}` did not succeed")),
        })
    }
}

#[cfg(test)]
mod tests {
    use std::cell::RefCell;

    use super::*;

    struct Recorder {
        calls: RefCell<Vec<Vec<String>>>,
        answer: io::Result<(bool, String)>,
    }

    impl Recorder {
        fn new(success: bool, stdout: &str) -> Self {
            Self {
                calls: RefCell::default(),
                answer: Ok((success, stdout.to_owned())),
            }
        }
    }

    impl Launchctl for Recorder {
        fn run(&self, arguments: &[&str]) -> io::Result<LaunchctlOutput> {
            self.calls.borrow_mut().push(
                arguments
                    .iter()
                    .map(|argument| (*argument).to_owned())
                    .collect(),
            );
            match &self.answer {
                Ok((success, stdout)) => Ok(LaunchctlOutput {
                    success: *success,
                    stdout: stdout.clone(),
                }),
                Err(error) => Err(io::Error::new(error.kind(), error.to_string())),
            }
        }
    }

    fn agent(scope: &str, name: &str) -> AutostartEntry {
        AutostartEntry::new(
            name.to_owned(),
            "/bin/x".to_owned(),
            "launch_agent",
            scope,
            Some(true),
            "/Users/u/Library/LaunchAgents/x.plist".to_owned(),
        )
    }

    #[test]
    fn a_user_agent_is_switched_in_the_users_gui_domain() {
        let launchctl = Recorder::new(true, "");
        set_enabled(&launchctl, 501, &agent("user", "com.example.sync"), false).unwrap();
        set_enabled(&launchctl, 501, &agent("user", "com.example.sync"), true).unwrap();
        assert_eq!(
            *launchctl.calls.borrow(),
            [
                ["disable", "gui/501/com.example.sync"],
                ["enable", "gui/501/com.example.sync"],
            ]
        );
    }

    #[test]
    fn only_user_agents_with_a_plain_label_reach_launchctl() {
        let launchctl = Recorder::new(true, "");
        let refused = [
            agent("machine", "com.example.sync"),
            agent("user", ""),
            agent("user", "a/b"),
            agent("user", "a\nb"),
        ];
        for entry in &refused {
            assert_eq!(
                set_enabled(&launchctl, 501, entry, false)
                    .unwrap_err()
                    .code(),
                "not_toggleable"
            );
        }
        let mut daemon = agent("user", "com.example.sync");
        daemon.source = "launch_daemon".to_owned();
        assert!(set_enabled(&launchctl, 501, &daemon, false).is_err());
        assert!(launchctl.calls.borrow().is_empty());
    }

    #[test]
    fn a_failing_launchctl_is_an_error() {
        let failing = Recorder::new(false, "");
        let error = set_enabled(&failing, 501, &agent("user", "a.b"), false).unwrap_err();
        assert_eq!(error.code(), "os");
        let missing = Recorder {
            calls: RefCell::default(),
            answer: Err(io::Error::new(io::ErrorKind::NotFound, "no launchctl")),
        };
        assert!(set_enabled(&missing, 501, &agent("user", "a.b"), false).is_err());
    }

    #[test]
    fn the_override_listing_is_read_in_both_spellings() {
        let text = "disabled services = {\n\t\"com.a\" => disabled\n\t\"com.b\" => enabled\n\
                    \t\"com.c\" => true\n\t\"com.d\" => false\n\t\"com.e\" => odd\n}\n";
        let launchctl = Recorder::new(true, text);
        let found = overrides(&launchctl, 7);
        assert_eq!(*launchctl.calls.borrow(), [["print-disabled", "gui/7"]]);
        assert_eq!(found.len(), 4);
        assert!(!found["com.a"]);
        assert!(found["com.b"]);
        assert!(!found["com.c"]);
        assert!(found["com.d"]);
        assert!(overrides(&Recorder::new(false, text), 7).is_empty());
    }
}
