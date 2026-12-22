//! Switching an autostart entry of the current user off or on. The only route is
//! [`verify_autostart`] followed by [`VerifiedAutostart::set_enabled`]: the entry is
//! read again, matched against what the user was shown, and checked against the rules
//! below before anything is written. Nothing is ever deleted, so every change is undone
//! by the opposite one.

use std::collections::hash_map::DefaultHasher;
use std::hash::{Hash, Hasher};
use std::io;

use serde::{Deserialize, Serialize};

use super::{AutostartEntry, SCOPE_MACHINE, SCOPE_USER, list_with};
use crate::elevation::is_elevated;
use crate::model::SystemError;
use crate::platform;

const SOURCE_REGISTRY_RUN: &str = "registry_run";
const SOURCE_STARTUP_FOLDER: &str = "startup_folder";
const SOURCE_LAUNCH_AGENT: &str = "launch_agent";
const SOURCE_XDG_AUTOSTART: &str = "xdg_autostart";

/// Why an entry cannot be switched.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum ToggleBlock {
    /// It belongs to every user of the machine; changing it needs administrator rights,
    /// which homedeck never asks for.
    MachineWide,
    /// No safe way to switch this kind of entry is implemented.
    Unsupported,
    /// The entry could not be read well enough to say what it is now.
    Unreadable,
    /// homedeck itself runs as administrator, so every change is off.
    Elevated,
}

impl ToggleBlock {
    pub const fn as_str(self) -> &'static str {
        match self {
            Self::MachineWide => "machine_wide",
            Self::Unsupported => "unsupported",
            Self::Unreadable => "unreadable",
            Self::Elevated => "elevated",
        }
    }
}

/// An entry as the user saw it, by what cannot be altered for display: the fingerprint
/// covers the name, location and command as configured, so a name or location that was
/// masked on the way to the screen is still matched exactly.
#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct AutostartRef {
    pub source: String,
    pub scope: String,
    pub fingerprint: String,
}

impl From<&AutostartEntry> for AutostartRef {
    fn from(entry: &AutostartEntry) -> Self {
        Self {
            source: entry.source.clone(),
            scope: entry.scope.clone(),
            fingerprint: entry.fingerprint.clone(),
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub struct AutostartChange {
    /// As configured, so redact it before showing or logging it.
    pub name: String,
    pub source: String,
    /// The state the entry is in now.
    pub enabled: bool,
    /// `false` when it was in that state already and nothing was written.
    pub changed: bool,
}

#[derive(Debug, thiserror::Error)]
pub enum AutostartError {
    #[error("homedeck is running as administrator; startup changes are off")]
    Elevated,
    #[error("the startup entry is gone or changed since it was listed")]
    Changed,
    #[error("this startup entry cannot be changed ({})", .0.as_str())]
    NotToggleable(ToggleBlock),
    #[error("the system did not take the change")]
    NotApplied,
    #[error("cannot change {path}: {source}")]
    Io {
        path: String,
        #[source]
        source: io::Error,
    },
    #[error("{call} failed: {source}")]
    Os {
        call: &'static str,
        #[source]
        source: io::Error,
    },
    #[error("changing startup entries is not supported on this operating system")]
    Unsupported,
    #[error(transparent)]
    Inspect(#[from] SystemError),
}

impl AutostartError {
    /// The stable machine-readable name of the failure; most are shared with
    /// [`crate::ActionError::code`].
    pub fn code(&self) -> &'static str {
        match self {
            Self::Elevated => "elevated",
            Self::Changed => "changed",
            Self::NotToggleable(_) => "not_toggleable",
            Self::NotApplied => "not_applied",
            Self::Unsupported | Self::Inspect(SystemError::Unsupported) => "unsupported",
            Self::Io { .. } | Self::Os { .. } | Self::Inspect(_) => "os",
        }
    }
}

/// An entry that passed every check. Only [`verify_autostart`] constructs one.
#[derive(Debug)]
pub struct VerifiedAutostart {
    entry: AutostartEntry,
}

/// Re-reads the entries, finds the one `reference` names (the same name, location and
/// command as when it was listed) and checks that it may be switched. A homedeck that is itself
/// elevated refuses everything.
pub fn verify_autostart(reference: &AutostartRef) -> Result<VerifiedAutostart, AutostartError> {
    verify_with(reference, is_elevated(), || list_with(false))
}

impl VerifiedAutostart {
    pub fn name(&self) -> &str {
        &self.entry.name
    }

    /// Writes the new state, then reads the entries again to confirm the system took it.
    pub fn set_enabled(self, enabled: bool) -> Result<AutostartChange, AutostartError> {
        change(
            &self.entry,
            enabled,
            platform::set_autostart_enabled,
            || list_with(false),
        )
    }
}

fn verify_with(
    reference: &AutostartRef,
    elevated: bool,
    list: impl FnOnce() -> Result<Vec<AutostartEntry>, SystemError>,
) -> Result<VerifiedAutostart, AutostartError> {
    if elevated {
        return Err(AutostartError::Elevated);
    }
    let entry = list()?
        .into_iter()
        .find(|entry| {
            entry.fingerprint == reference.fingerprint
                && entry.source == reference.source
                && entry.scope == reference.scope
        })
        .ok_or(AutostartError::Changed)?;
    match entry.toggle_blocked {
        Some(block) => Err(AutostartError::NotToggleable(block)),
        None => Ok(VerifiedAutostart { entry }),
    }
}

fn last_component(location: &str) -> &str {
    location.rsplit(['/', '\\']).next().unwrap_or(location)
}

fn change(
    entry: &AutostartEntry,
    enabled: bool,
    apply: impl FnOnce(&AutostartEntry, bool) -> Result<(), AutostartError>,
    relist: impl FnOnce() -> Result<Vec<AutostartEntry>, SystemError>,
) -> Result<AutostartChange, AutostartError> {
    let report = |changed| AutostartChange {
        name: entry.name.clone(),
        source: entry.source.clone(),
        enabled,
        changed,
    };
    if entry.enabled == Some(enabled) {
        return Ok(report(false));
    }
    apply(entry, enabled)?;
    let taken = relist()?.iter().any(|after| {
        after.source == entry.source
            && after.name == entry.name
            && last_component(&after.location) == last_component(&entry.location)
            && after.enabled == Some(enabled)
    });
    if taken {
        Ok(report(true))
    } else {
        Err(AutostartError::NotApplied)
    }
}

/// What this host's listing cannot know about an entry: `toggle_blocked` set beforehand
/// by a platform listing is kept, and wins over the general rule.
fn policy(entry: &AutostartEntry) -> Option<ToggleBlock> {
    let switchable = match (entry.source.as_str(), entry.scope.as_str()) {
        (SOURCE_XDG_AUTOSTART, _) => true,
        (SOURCE_REGISTRY_RUN | SOURCE_STARTUP_FOLDER | SOURCE_LAUNCH_AGENT, SCOPE_USER) => true,
        (_, SCOPE_MACHINE) => return Some(ToggleBlock::MachineWide),
        _ => return Some(ToggleBlock::Unsupported),
    };
    (switchable && entry.enabled.is_none()).then_some(ToggleBlock::Unreadable)
}

fn fingerprint(entry: &AutostartEntry) -> String {
    let mut hasher = DefaultHasher::new();
    (
        &entry.name,
        &entry.source,
        &entry.scope,
        &entry.location,
        &entry.command,
    )
        .hash(&mut hasher);
    format!("{:016x}", hasher.finish())
}

/// Fills in what depends on the whole listing: the fingerprints and the switch rules.
pub(super) fn finish(entries: &mut [AutostartEntry], elevated: bool) {
    for entry in entries {
        entry.fingerprint = fingerprint(entry);
        let block = if elevated {
            Some(ToggleBlock::Elevated)
        } else {
            entry.toggle_blocked.or_else(|| policy(entry))
        };
        entry.toggle_blocked = block;
        entry.can_toggle = block.is_none();
    }
}

#[cfg(test)]
mod tests {
    use std::cell::Cell;

    use super::*;

    fn entry(source: &str, scope: &str, enabled: Option<bool>) -> AutostartEntry {
        AutostartEntry::new(
            "App".to_owned(),
            "app --flag".to_owned(),
            source,
            scope,
            enabled,
            format!("/loc/{source}.desktop"),
        )
    }

    fn finished(
        source: &str,
        scope: &str,
        enabled: Option<bool>,
        elevated: bool,
    ) -> AutostartEntry {
        let mut entries = [entry(source, scope, enabled)];
        finish(&mut entries, elevated);
        let [entry] = entries;
        entry
    }

    #[test]
    fn only_user_entries_and_xdg_overrides_can_be_switched() {
        let cases = [
            ("registry_run", "user", None),
            ("startup_folder", "user", None),
            ("launch_agent", "user", None),
            ("xdg_autostart", "user", None),
            ("xdg_autostart", "machine", None),
            ("registry_run", "machine", Some(ToggleBlock::MachineWide)),
            ("startup_folder", "machine", Some(ToggleBlock::MachineWide)),
            ("launch_agent", "machine", Some(ToggleBlock::MachineWide)),
            ("launch_daemon", "machine", Some(ToggleBlock::MachineWide)),
            ("systemd_user", "machine", Some(ToggleBlock::MachineWide)),
            ("registry_run_once", "user", Some(ToggleBlock::Unsupported)),
            ("systemd_user", "user", Some(ToggleBlock::Unsupported)),
        ];
        for (source, scope, expected) in cases {
            let entry = finished(source, scope, Some(true), false);
            assert_eq!(entry.toggle_blocked, expected, "{source} {scope}");
            assert_eq!(entry.can_toggle, expected.is_none(), "{source} {scope}");
        }
    }

    #[test]
    fn an_entry_whose_state_is_unknown_is_not_switched() {
        let entry = finished("registry_run", "user", None, false);
        assert_eq!(entry.toggle_blocked, Some(ToggleBlock::Unreadable));
    }

    #[test]
    fn elevation_blocks_everything_and_a_preset_block_survives() {
        let elevated = finished("registry_run", "user", Some(true), true);
        assert_eq!(elevated.toggle_blocked, Some(ToggleBlock::Elevated));
        assert!(!elevated.can_toggle);

        let mut preset = [entry("xdg_autostart", "user", Some(true))];
        preset[0].toggle_blocked = Some(ToggleBlock::Unsupported);
        finish(&mut preset, false);
        assert_eq!(preset[0].toggle_blocked, Some(ToggleBlock::Unsupported));
    }

    #[test]
    fn the_fingerprint_follows_name_location_and_command() {
        let base = finished("registry_run", "user", Some(true), false);
        assert_eq!(
            base.fingerprint,
            finished("registry_run", "user", Some(false), false).fingerprint
        );
        let mut other = [entry("registry_run", "user", Some(true))];
        other[0].command = "app --other".to_owned();
        finish(&mut other, false);
        assert_ne!(base.fingerprint, other[0].fingerprint);
        assert_eq!(base.fingerprint.len(), 16);
    }

    fn listing(
        entry: &AutostartEntry,
    ) -> impl FnOnce() -> Result<Vec<AutostartEntry>, SystemError> {
        let entry = entry.clone();
        move || Ok(vec![entry])
    }

    #[test]
    fn a_matching_entry_is_verified_and_the_others_are_refused() {
        let ok = finished("registry_run", "user", Some(true), false);
        let reference = AutostartRef::from(&ok);
        assert!(verify_with(&reference, false, listing(&ok)).is_ok());

        let refused = |reference: &AutostartRef, elevated, entries| {
            verify_with(reference, elevated, move || Ok(entries))
                .unwrap_err()
                .code()
        };
        assert_eq!(refused(&reference, true, vec![ok.clone()]), "elevated");
        assert_eq!(refused(&reference, false, vec![]), "changed");

        let mut moved = reference.clone();
        moved.scope = "machine".to_owned();
        assert_eq!(refused(&moved, false, vec![ok.clone()]), "changed");

        for edit in [
            |entry: &mut AutostartEntry| entry.command = "evil.exe".to_owned(),
            |entry: &mut AutostartEntry| entry.name.push('x'),
            |entry: &mut AutostartEntry| entry.location.push('x'),
        ] {
            let mut edited = [ok.clone()];
            edit(&mut edited[0]);
            finish(&mut edited, false);
            assert_eq!(refused(&reference, false, edited.to_vec()), "changed");
        }

        let machine = finished("registry_run", "machine", Some(true), false);
        let error =
            verify_with(&AutostartRef::from(&machine), false, listing(&machine)).unwrap_err();
        assert_eq!(error.code(), "not_toggleable");
        assert!(matches!(
            error,
            AutostartError::NotToggleable(ToggleBlock::MachineWide)
        ));
    }

    #[test]
    fn a_change_is_written_once_and_confirmed_by_reading_again() {
        let before = finished("xdg_autostart", "user", Some(true), false);
        let mut after = before.clone();
        after.enabled = Some(false);
        let writes = Cell::new(0);
        let outcome = change(
            &before,
            false,
            |_, enabled| {
                assert!(!enabled);
                writes.set(writes.get() + 1);
                Ok(())
            },
            move || Ok(vec![after]),
        )
        .unwrap();
        assert_eq!(
            (outcome.enabled, outcome.changed, writes.get()),
            (false, true, 1)
        );

        let unchanged = change(
            &before,
            true,
            |_, _| panic!("no write"),
            || panic!("no read"),
        )
        .unwrap();
        assert!(!unchanged.changed);
    }

    #[test]
    fn a_change_the_system_did_not_take_is_an_error() {
        let before = finished("xdg_autostart", "user", Some(true), false);
        let error = change(&before, false, |_, _| Ok(()), listing(&before)).unwrap_err();
        assert_eq!(error.code(), "not_applied");
        let failed = change(
            &before,
            false,
            |_, _| Err(AutostartError::Unsupported),
            || panic!("no read"),
        )
        .unwrap_err();
        assert_eq!(failed.code(), "unsupported");
    }

    #[test]
    fn error_codes_are_the_contract_names() {
        let io = || io::Error::other("x");
        let cases = [
            (AutostartError::Elevated, "elevated"),
            (AutostartError::Changed, "changed"),
            (
                AutostartError::NotToggleable(ToggleBlock::Unsupported),
                "not_toggleable",
            ),
            (AutostartError::NotApplied, "not_applied"),
            (AutostartError::Unsupported, "unsupported"),
            (
                AutostartError::Io {
                    path: "p".to_owned(),
                    source: io(),
                },
                "os",
            ),
            (
                AutostartError::Os {
                    call: "c",
                    source: io(),
                },
                "os",
            ),
            (
                AutostartError::Inspect(SystemError::Unsupported),
                "unsupported",
            ),
        ];
        for (error, code) in cases {
            assert_eq!(error.code(), code, "{error}");
        }
    }

    #[test]
    fn blocks_use_snake_case_on_the_wire() {
        for block in [
            ToggleBlock::MachineWide,
            ToggleBlock::Unsupported,
            ToggleBlock::Unreadable,
            ToggleBlock::Elevated,
        ] {
            assert_eq!(serde_json::to_value(block).unwrap(), block.as_str());
        }
    }
}
