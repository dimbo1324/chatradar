//! Linux autostart: XDG `autostart` directories and systemd user units. Takes its
//! directories as arguments so it can be tested against a made-up tree.

use std::collections::HashSet;
use std::ffi::OsString;
use std::path::{Path, PathBuf};

use super::desktop_entry::{parse_desktop_entry, parse_exec_start};
use super::{
    AutostartEntry, SCOPE_MACHINE, SCOPE_USER, ToggleBlock, directory_entries, read_definition,
};
use crate::model::SystemError;

const SOURCE_XDG_AUTOSTART: &str = "xdg_autostart";
const SOURCE_SYSTEMD_USER: &str = "systemd_user";
const AUTOSTART_DIR: &str = "autostart";
const DESKTOP_EXTENSION: &str = "desktop";
const WANTS_SUFFIXES: [&str; 2] = [".wants", ".requires"];
const SERVICE_SUFFIX: &str = ".service";
const DEFAULT_USER_CONFIG: &str = ".config";
const DEFAULT_CONFIG_DIRS: &str = "/etc/xdg";
const CONFIG_DIRS_SEPARATOR: char = ':';
const USER_DATA_UNITS: &str = ".local/share/systemd/user";
const VENDOR_UNIT_PATHS: [&str; 3] = [
    "/usr/local/lib/systemd/user",
    "/usr/lib/systemd/user",
    "/lib/systemd/user",
];
const MACHINE_UNITS: &str = "/etc/systemd/user";

#[derive(Debug, Clone, Default)]
pub(crate) struct Locations {
    /// `$XDG_CONFIG_HOME`.
    pub(crate) user_config: Option<PathBuf>,
    /// `$XDG_CONFIG_DIRS`, most important first.
    pub(crate) config_dirs: Vec<PathBuf>,
    /// Where units enabled for this user alone are linked.
    pub(crate) user_units: Option<PathBuf>,
    /// Where units enabled for every user are linked.
    pub(crate) machine_units: Vec<PathBuf>,
    /// Further places a unit file may be defined, searched after the two above.
    pub(crate) unit_paths: Vec<PathBuf>,
}

impl Locations {
    /// The standard locations, from the environment values that move them. Relative
    /// paths in those values are invalid per the XDG specification and are ignored.
    pub(crate) fn from_environment(
        home: Option<OsString>,
        config_home: Option<OsString>,
        config_dirs: Option<OsString>,
    ) -> Self {
        let absolute = |value: Option<OsString>| {
            value
                .filter(|value| value.to_string_lossy().starts_with('/'))
                .map(PathBuf::from)
        };
        let home = absolute(home);
        let user_config = absolute(config_home)
            .or_else(|| home.as_ref().map(|home| home.join(DEFAULT_USER_CONFIG)));
        let listed = config_dirs
            .map(|value| value.to_string_lossy().into_owned())
            .filter(|value| !value.is_empty())
            .unwrap_or_else(|| DEFAULT_CONFIG_DIRS.to_owned());
        let config_dirs = listed
            .split(CONFIG_DIRS_SEPARATOR)
            .filter(|path| path.starts_with('/'))
            .map(PathBuf::from)
            .collect();
        let unit_paths = home
            .iter()
            .map(|home| home.join(USER_DATA_UNITS))
            .chain(VENDOR_UNIT_PATHS.map(PathBuf::from))
            .collect();
        Self {
            user_units: user_config.as_ref().map(|dir| dir.join("systemd/user")),
            user_config,
            config_dirs,
            machine_units: vec![PathBuf::from(MACHINE_UNITS)],
            unit_paths,
        }
    }
}

pub(crate) fn list(locations: &Locations) -> Result<Vec<AutostartEntry>, SystemError> {
    let mut entries = desktop_entries(locations)?;
    entries.extend(systemd_units(locations)?);
    Ok(entries)
}

fn file_name(path: &Path) -> String {
    path.file_name()
        .map(|name| name.to_string_lossy().into_owned())
        .unwrap_or_default()
}

/// A file name found in an earlier directory shadows the same name in later ones.
fn desktop_entries(locations: &Locations) -> Result<Vec<AutostartEntry>, SystemError> {
    let directories = locations
        .user_config
        .iter()
        .map(|dir| (dir, SCOPE_USER))
        .chain(locations.config_dirs.iter().map(|dir| (dir, SCOPE_MACHINE)));
    let mut seen = HashSet::new();
    let mut entries = Vec::new();
    for (directory, scope) in directories {
        for path in directory_entries(&directory.join(AUTOSTART_DIR))? {
            if path.extension().is_none_or(|ext| ext != DESKTOP_EXTENSION)
                || !seen.insert(file_name(&path))
            {
                continue;
            }
            let parsed = read_definition(&path)
                .map(|content| parse_desktop_entry(&String::from_utf8_lossy(&content)));
            let stem = path
                .file_stem()
                .map(|stem| stem.to_string_lossy().into_owned())
                .unwrap_or_default();
            let mut entry = AutostartEntry::new(
                parsed
                    .as_ref()
                    .and_then(|entry| entry.name.clone())
                    .unwrap_or(stem),
                parsed
                    .as_ref()
                    .and_then(|entry| entry.exec.clone())
                    .unwrap_or_default(),
                SOURCE_XDG_AUTOSTART,
                scope,
                parsed.map(|entry| entry.enabled),
                path.display().to_string(),
            );
            if locations.user_config.is_none() {
                entry.toggle_blocked = Some(ToggleBlock::Unsupported);
            }
            entries.push(entry);
        }
    }
    Ok(entries)
}

/// `foo@bar.service` is defined by the template `foo@.service`.
fn template_of(unit: &str) -> Option<String> {
    let (prefix, rest) = unit.split_once('@')?;
    let (_, extension) = rest.rsplit_once('.')?;
    Some(format!("{prefix}@.{extension}"))
}

fn unit_command(unit: &str, locations: &Locations) -> String {
    let directories: Vec<&PathBuf> = locations
        .user_units
        .iter()
        .chain(&locations.machine_units)
        .chain(&locations.unit_paths)
        .collect();
    [Some(unit.to_owned()), template_of(unit)]
        .into_iter()
        .flatten()
        .find_map(|name| {
            directories
                .iter()
                .find_map(|directory| read_definition(&directory.join(&name)))
        })
        .map(|content| parse_exec_start(&String::from_utf8_lossy(&content)))
        .unwrap_or_default()
}

/// Enabling a unit links it into a `*.wants` directory, so the link's name is the fact
/// and its target is never followed. The user's own services that nothing links are
/// listed as disabled.
fn systemd_units(locations: &Locations) -> Result<Vec<AutostartEntry>, SystemError> {
    let directories = locations
        .user_units
        .iter()
        .map(|dir| (dir, SCOPE_USER))
        .chain(
            locations
                .machine_units
                .iter()
                .map(|dir| (dir, SCOPE_MACHINE)),
        );
    let mut entries = Vec::new();
    for (directory, scope) in directories {
        let contents = directory_entries(directory)?;
        let mut enabled = HashSet::new();
        let entry = |unit: &str, enabled: bool, location: &Path| {
            AutostartEntry::new(
                unit.to_owned(),
                unit_command(unit, locations),
                SOURCE_SYSTEMD_USER,
                scope,
                Some(enabled),
                location.display().to_string(),
            )
        };
        for wants in &contents {
            let name = file_name(wants);
            let is_wants = WANTS_SUFFIXES.iter().any(|suffix| name.ends_with(suffix));
            // The metadata of the path itself, so a linked directory is skipped.
            if !is_wants || !wants.symlink_metadata().is_ok_and(|meta| meta.is_dir()) {
                continue;
            }
            for link in directory_entries(wants)? {
                let unit = file_name(&link);
                if enabled.insert(unit.clone()) {
                    entries.push(entry(&unit, true, &link));
                }
            }
        }
        if scope == SCOPE_USER {
            for path in &contents {
                let unit = file_name(path);
                let regular = path.symlink_metadata().is_ok_and(|meta| meta.is_file());
                if regular && unit.ends_with(SERVICE_SUFFIX) && !enabled.contains(&unit) {
                    entries.push(entry(&unit, false, path));
                }
            }
        }
    }
    Ok(entries)
}

#[cfg(test)]
mod tests {
    use std::fs;

    use super::*;

    fn write(path: &Path, content: &str) {
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, content).unwrap();
    }

    fn find<'a>(entries: &'a [AutostartEntry], name: &str) -> &'a AutostartEntry {
        entries
            .iter()
            .find(|entry| entry.name == name)
            .unwrap_or_else(|| panic!("{name} missing from {entries:?}"))
    }

    #[test]
    fn a_user_desktop_entry_shadows_the_system_one() {
        let root = tempfile::tempdir().unwrap();
        let user = root.path().join("user");
        let system = root.path().join("system");
        write(
            &user.join("autostart/a.desktop"),
            "[Desktop Entry]\nName=Mine\nExec=mine\nHidden=true\n",
        );
        write(
            &system.join("autostart/a.desktop"),
            "[Desktop Entry]\nName=Theirs\nExec=theirs\n",
        );
        write(
            &system.join("autostart/b.desktop"),
            "[Desktop Entry]\nExec=bee\n",
        );
        write(&system.join("autostart/notes.txt"), "not an entry");
        let locations = Locations {
            user_config: Some(user),
            config_dirs: vec![system],
            ..Locations::default()
        };
        let entries = list(&locations).unwrap();
        assert_eq!(entries.len(), 2);
        let mine = find(&entries, "Mine");
        assert_eq!(
            (mine.scope.as_str(), mine.enabled, mine.command.as_str()),
            ("user", Some(false), "mine")
        );
        let bee = find(&entries, "b");
        assert_eq!(
            (bee.scope.as_str(), bee.enabled, bee.command.as_str()),
            ("machine", Some(true), "bee")
        );
        assert_eq!(bee.source, "xdg_autostart");
    }

    #[test]
    fn systemd_units_in_wants_directories_are_enabled() {
        let root = tempfile::tempdir().unwrap();
        let user = root.path().join("user");
        let machine = root.path().join("machine");
        let vendor = root.path().join("vendor");
        write(&user.join("default.target.wants/sync.service"), "");
        write(
            &user.join("sync.service"),
            "[Service]\nExecStart=/bin/sync\n",
        );
        write(
            &user.join("idle.service"),
            "[Service]\nExecStart=/bin/idle\n",
        );
        write(&machine.join("timers.target.wants/mail@home.service"), "");
        write(
            &vendor.join("mail@.service"),
            "[Service]\nExecStart=/bin/mail %i\n",
        );
        let locations = Locations {
            user_units: Some(user),
            machine_units: vec![machine],
            unit_paths: vec![vendor],
            ..Locations::default()
        };
        let entries = list(&locations).unwrap();
        assert_eq!(entries.len(), 3, "{entries:?}");
        let sync = find(&entries, "sync.service");
        assert_eq!(
            (sync.enabled, sync.command.as_str(), sync.scope.as_str()),
            (Some(true), "/bin/sync", "user")
        );
        assert_eq!(find(&entries, "idle.service").enabled, Some(false));
        let mail = find(&entries, "mail@home.service");
        assert_eq!(
            (mail.command.as_str(), mail.scope.as_str()),
            ("/bin/mail %i", "machine")
        );
        assert_eq!(mail.source, "systemd_user");
    }

    #[test]
    fn environment_values_move_the_locations() {
        let locations = Locations::from_environment(
            Some("/home/u".into()),
            Some("relative".into()),
            Some("/a:relative:/b".into()),
        );
        assert_eq!(
            locations.user_config,
            Some(PathBuf::from("/home/u").join(".config"))
        );
        assert_eq!(
            locations.config_dirs,
            [PathBuf::from("/a"), PathBuf::from("/b")]
        );
        let defaults = Locations::from_environment(None, None, None);
        assert_eq!(defaults.user_config, None);
        assert_eq!(defaults.user_units, None);
        assert_eq!(defaults.config_dirs, [PathBuf::from("/etc/xdg")]);
    }

    #[test]
    fn template_instances_name_their_template() {
        assert_eq!(template_of("a@b.c.service").as_deref(), Some("a@.service"));
        assert_eq!(template_of("plain.service"), None);
    }
}
