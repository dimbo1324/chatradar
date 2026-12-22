//! Which processes homedeck refuses to act on. Pure, so every operating system's rules
//! are tested on every operating system.

use crate::model::{ProcessInfo, Protection};
use crate::tree;

/// Whose a process is, as far as the OS would say.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) enum Owner {
    Current,
    Other,
    Unknown,
}

/// A process as the platform layer reads it, before protection is decided.
#[derive(Debug, Clone)]
pub(crate) struct RawProcess {
    pub(crate) info: ProcessInfo,
    pub(crate) owner: Owner,
    /// The OS itself marks it as critical: a Linux kernel thread, or a Windows process
    /// whose termination stops the machine.
    pub(crate) os_critical: bool,
}

#[derive(Debug)]
pub(crate) struct Rules {
    pub(crate) reserved_pids: &'static [u32],
    pub(crate) critical_names: &'static [&'static str],
    pub(crate) critical_prefixes: &'static [&'static str],
    pub(crate) ignore_name_case: bool,
}

/// The idle process, `init`, and on Windows the `System` process.
const WINDOWS_RESERVED_PIDS: &[u32] = &[0, 1, 4];
const UNIX_RESERVED_PIDS: &[u32] = &[0, 1];

const WINDOWS_CRITICAL_NAMES: &[&str] = &[
    "System",
    "Registry",
    "smss.exe",
    "csrss.exe",
    "wininit.exe",
    "winlogon.exe",
    "services.exe",
    "lsass.exe",
    "svchost.exe",
    "dwm.exe",
    "fontdrvhost.exe",
    "explorer.exe",
    "sihost.exe",
    "ctfmon.exe",
    "taskhostw.exe",
];

/// Linux truncates a command name to 15 bytes, hence `dbus-broker-lau`, `gdm-session-wor`
/// and `gnome-session-b`.
const LINUX_CRITICAL_NAMES: &[&str] = &[
    "systemd",
    "init",
    "kthreadd",
    "dbus",
    "dbus-daemon",
    "dbus-broker",
    "dbus-broker-lau",
    "Xorg",
    "gnome-shell",
    "kwin",
    "kwin_wayland",
    "kwin_x11",
    "plasmashell",
    "Xwayland",
    "pipewire",
    "pipewire-pulse",
    "wireplumber",
    "pulseaudio",
    "gdm",
    "gdm-session-wor",
    "sddm",
    "lightdm",
    "systemd-logind",
    "gnome-session-b",
    "mutter",
    "sway",
    "Hyprland",
    "polkitd",
    "NetworkManager",
    "udisksd",
];

const MACOS_CRITICAL_NAMES: &[&str] = &[
    "launchd",
    "kernel_task",
    "WindowServer",
    "loginwindow",
    "Finder",
    "Dock",
    "SystemUIServer",
    "ControlCenter",
    "NotificationCenter",
    "coreaudiod",
    "cfprefsd",
    "UserEventAgent",
];

/// On macOS the WebView's helper processes are children of `launchd`, not of the
/// application, so the ancestry rule cannot recognise homedeck's own. All are refused.
const MACOS_CRITICAL_PREFIXES: &[&str] = &["com.apple.WebKit."];

#[cfg_attr(not(any(windows, test)), allow(dead_code))]
pub(crate) const WINDOWS_RULES: Rules = Rules {
    reserved_pids: WINDOWS_RESERVED_PIDS,
    critical_names: WINDOWS_CRITICAL_NAMES,
    critical_prefixes: &[],
    ignore_name_case: true,
};

#[cfg_attr(any(windows, target_os = "macos"), allow(dead_code))]
pub(crate) const LINUX_RULES: Rules = Rules {
    reserved_pids: UNIX_RESERVED_PIDS,
    critical_names: LINUX_CRITICAL_NAMES,
    critical_prefixes: &[],
    ignore_name_case: false,
};

#[cfg_attr(not(any(target_os = "macos", test)), allow(dead_code))]
pub(crate) const MACOS_RULES: Rules = Rules {
    reserved_pids: UNIX_RESERVED_PIDS,
    critical_names: MACOS_CRITICAL_NAMES,
    critical_prefixes: MACOS_CRITICAL_PREFIXES,
    ignore_name_case: false,
};

#[cfg(windows)]
pub(crate) const HOST_RULES: &Rules = &WINDOWS_RULES;
#[cfg(target_os = "macos")]
pub(crate) const HOST_RULES: &Rules = &MACOS_RULES;
#[cfg(not(any(windows, target_os = "macos")))]
pub(crate) const HOST_RULES: &Rules = &LINUX_RULES;

impl Rules {
    pub(crate) fn is_reserved(&self, pid: u32) -> bool {
        self.reserved_pids.contains(&pid)
    }

    fn is_critical_name(&self, name: &str) -> bool {
        let listed = self.critical_names.iter().any(|critical| {
            if self.ignore_name_case {
                critical.eq_ignore_ascii_case(name)
            } else {
                *critical == name
            }
        });
        listed
            || self
                .critical_prefixes
                .iter()
                .any(|prefix| name.starts_with(prefix))
    }
}

/// Fills in `protection` for every process. A name can only ever add protection:
/// ownership is checked independently of what a process calls itself.
pub(crate) fn classify(
    processes: Vec<RawProcess>,
    own_pid: u32,
    rules: &Rules,
) -> Vec<ProcessInfo> {
    let family = tree::own_family(processes.iter().map(|process| &process.info), own_pid);
    processes
        .into_iter()
        .map(|process| {
            let RawProcess {
                mut info,
                owner,
                os_critical,
            } = process;
            let system =
                os_critical || rules.is_reserved(info.pid) || rules.is_critical_name(&info.name);
            info.protection = if system {
                Some(Protection::System)
            } else if family.contains(&info.pid) {
                Some(Protection::Own)
            } else if owner == Owner::Other {
                Some(Protection::OtherUser)
            } else if info.started_at_ms.is_none() {
                Some(Protection::Unidentified)
            } else if owner == Owner::Unknown {
                Some(Protection::OtherUser)
            } else {
                None
            };
            info
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    const OWN: u32 = 500;

    fn raw(pid: u32, parent: Option<u32>, name: &str, started: Option<u64>) -> RawProcess {
        let mut info = ProcessInfo::bare(pid, name.to_owned());
        info.parent_pid = parent;
        info.started_at_ms = started;
        RawProcess {
            info,
            owner: Owner::Current,
            os_critical: false,
        }
    }

    fn protections(processes: Vec<RawProcess>, rules: &Rules) -> Vec<(u32, Option<Protection>)> {
        classify(processes, OWN, rules)
            .into_iter()
            .map(|info| (info.pid, info.protection))
            .collect()
    }

    fn one(process: RawProcess, rules: &Rules) -> Option<Protection> {
        protections(vec![process], rules)[0].1
    }

    #[test]
    fn an_ordinary_process_of_the_current_user_is_actionable() {
        for rules in [&WINDOWS_RULES, &LINUX_RULES, &MACOS_RULES] {
            assert_eq!(one(raw(900, None, "node", Some(10)), rules), None);
        }
    }

    #[test]
    fn reserved_pids_are_system_whatever_they_are_called() {
        for pid in [0, 1, 4] {
            assert_eq!(
                one(raw(pid, None, "harmless", Some(1)), &WINDOWS_RULES),
                Some(Protection::System)
            );
        }
        for rules in [&LINUX_RULES, &MACOS_RULES] {
            for pid in [0, 1] {
                assert_eq!(
                    one(raw(pid, None, "harmless", Some(1)), rules),
                    Some(Protection::System)
                );
            }
            assert_eq!(one(raw(4, None, "harmless", Some(1)), rules), None);
        }
    }

    #[test]
    fn every_listed_windows_name_is_protected_ignoring_case() {
        for name in WINDOWS_CRITICAL_NAMES {
            for variant in [(*name).to_owned(), name.to_ascii_uppercase()] {
                assert_eq!(
                    one(raw(900, None, &variant, Some(1)), &WINDOWS_RULES),
                    Some(Protection::System),
                    "{variant}"
                );
            }
        }
        for name in ["sihost.exe", "ctfmon.exe", "taskhostw.exe"] {
            assert!(WINDOWS_CRITICAL_NAMES.contains(&name), "{name}");
        }
        for name in ["explorer.exe.bak", "RuntimeBroker.exe", "conhost.exe"] {
            assert_eq!(one(raw(900, None, name, Some(1)), &WINDOWS_RULES), None);
        }
    }

    #[test]
    fn every_listed_unix_name_is_protected_exactly() {
        for name in LINUX_CRITICAL_NAMES {
            assert_eq!(
                one(raw(900, None, name, Some(1)), &LINUX_RULES),
                Some(Protection::System),
                "{name}"
            );
        }
        for name in MACOS_CRITICAL_NAMES {
            assert_eq!(
                one(raw(900, None, name, Some(1)), &MACOS_RULES),
                Some(Protection::System),
                "{name}"
            );
        }
        assert_eq!(one(raw(900, None, "xorg", Some(1)), &LINUX_RULES), None);
        assert_eq!(
            one(raw(900, None, "systemd-helper", Some(1)), &LINUX_RULES),
            None
        );
    }

    #[test]
    fn the_session_processes_are_listed() {
        for name in [
            "plasmashell",
            "Xwayland",
            "pipewire",
            "pipewire-pulse",
            "wireplumber",
            "pulseaudio",
            "gdm",
            "gdm-session-wor",
            "sddm",
            "lightdm",
            "systemd-logind",
            "gnome-session-b",
            "mutter",
            "sway",
            "Hyprland",
            "polkitd",
            "NetworkManager",
            "udisksd",
        ] {
            assert!(LINUX_CRITICAL_NAMES.contains(&name), "{name}");
        }
        for name in [
            "Finder",
            "Dock",
            "SystemUIServer",
            "ControlCenter",
            "NotificationCenter",
            "coreaudiod",
            "cfprefsd",
            "UserEventAgent",
        ] {
            assert!(MACOS_CRITICAL_NAMES.contains(&name), "{name}");
        }
    }

    #[test]
    fn a_linux_name_longer_than_the_kernel_keeps_is_listed_as_the_kernel_reports_it() {
        for name in LINUX_CRITICAL_NAMES {
            assert!(name.len() <= 15, "{name} can never match a 15-byte comm");
        }
        assert_eq!("gdm-session-worker".as_bytes()[..15], *b"gdm-session-wor");
        assert_eq!("gnome-session-binary".as_bytes()[..15], *b"gnome-session-b");
    }

    #[test]
    fn macos_webview_helpers_are_protected() {
        let helper = raw(900, Some(1), "com.apple.WebKit.WebContent", Some(1));
        assert_eq!(one(helper, &MACOS_RULES), Some(Protection::System));
    }

    #[test]
    fn what_the_os_marks_critical_is_system() {
        let mut process = raw(900, None, "kworker/0:1", Some(1));
        process.os_critical = true;
        assert_eq!(one(process, &LINUX_RULES), Some(Protection::System));
    }

    #[test]
    fn another_users_process_is_protected_even_with_an_innocent_name() {
        let mut process = raw(900, None, "node", Some(1));
        process.owner = Owner::Other;
        assert_eq!(one(process, &LINUX_RULES), Some(Protection::OtherUser));
    }

    #[test]
    fn an_unknown_owner_fails_closed() {
        let mut process = raw(900, None, "node", Some(1));
        process.owner = Owner::Unknown;
        assert_eq!(one(process, &WINDOWS_RULES), Some(Protection::OtherUser));
    }

    #[test]
    fn no_start_time_is_unidentified_unless_known_to_be_someone_elses() {
        let mut process = raw(900, None, "node", None);
        assert_eq!(
            one(process.clone(), &LINUX_RULES),
            Some(Protection::Unidentified)
        );
        process.owner = Owner::Unknown;
        assert_eq!(
            one(process.clone(), &LINUX_RULES),
            Some(Protection::Unidentified)
        );
        process.owner = Owner::Other;
        assert_eq!(one(process, &LINUX_RULES), Some(Protection::OtherUser));
    }

    #[test]
    fn homedeck_its_ancestors_and_descendants_are_own_but_siblings_are_not() {
        let processes = vec![
            raw(100, None, "terminal", Some(10)),
            raw(200, Some(100), "shell", Some(20)),
            raw(OWN, Some(200), "homedeck-desktop", Some(30)),
            raw(600, Some(OWN), "webview", Some(40)),
            raw(700, Some(600), "renderer", Some(50)),
            raw(800, Some(200), "editor", Some(60)),
        ];
        assert_eq!(
            protections(processes, &LINUX_RULES),
            [
                (100, Some(Protection::Own)),
                (200, Some(Protection::Own)),
                (OWN, Some(Protection::Own)),
                (600, Some(Protection::Own)),
                (700, Some(Protection::Own)),
                (800, None),
            ]
        );
    }

    #[test]
    fn a_stale_parent_pid_does_not_make_a_family() {
        // 100 started after homedeck, so it only reuses the pid of the real parent; 600
        // started before homedeck, so homedeck's pid was someone else's when it was born.
        let processes = vec![
            raw(100, None, "newcomer", Some(90)),
            raw(OWN, Some(100), "homedeck", Some(30)),
            raw(600, Some(OWN), "older", Some(5)),
        ];
        assert_eq!(
            protections(processes, &LINUX_RULES),
            [(100, None), (OWN, Some(Protection::Own)), (600, None)]
        );
    }

    #[test]
    fn a_system_ancestor_stays_system() {
        let processes = vec![
            raw(100, None, "explorer.exe", Some(10)),
            raw(OWN, Some(100), "homedeck.exe", Some(30)),
        ];
        assert_eq!(
            protections(processes, &WINDOWS_RULES)[0].1,
            Some(Protection::System)
        );
    }

    #[test]
    fn homedeck_is_own_even_without_a_start_time() {
        assert_eq!(
            one(raw(OWN, None, "homedeck", None), &LINUX_RULES),
            Some(Protection::Own)
        );
    }

    #[test]
    fn protection_serializes_as_it_displays() {
        let all = [
            Protection::System,
            Protection::Own,
            Protection::OtherUser,
            Protection::Unidentified,
        ];
        let json = serde_json::to_value(all).unwrap();
        assert_eq!(
            json,
            serde_json::json!(["system", "own", "other_user", "unidentified"])
        );
        for protection in all {
            assert_eq!(
                serde_json::to_value(protection).unwrap(),
                protection.to_string()
            );
        }
    }
}
