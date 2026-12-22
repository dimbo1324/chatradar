//! Switching an XDG autostart entry the way desktop environments do: a copy in the
//! user's own `autostart` directory shadows the system one and carries `Hidden=true`.
//! The system file is never written, and enabling takes the override line out again.

use std::fs;
use std::io::{self, Write};
use std::path::Path;

use super::xdg::Locations;
use super::{AutostartEntry, AutostartError, ToggleBlock, read_definition};

const AUTOSTART_DIR: &str = "autostart";
const DESKTOP_EXTENSION: &str = "desktop";
const SECTION: &str = "[Desktop Entry]";
const HIDDEN: &str = "Hidden";
const GNOME_ENABLED: &str = "X-GNOME-Autostart-enabled";

fn io_error(path: &Path, source: io::Error) -> AutostartError {
    AutostartError::Io {
        path: path.display().to_string(),
        source,
    }
}

fn invalid(path: &Path, reason: &str) -> AutostartError {
    io_error(path, io::Error::new(io::ErrorKind::InvalidData, reason))
}

fn key_value(line: &str) -> Option<(&str, &str)> {
    let line = line.trim();
    if line.starts_with('#') || line.starts_with(';') {
        return None;
    }
    line.split_once('=')
        .map(|(key, value)| (key.trim(), value.trim()))
}

/// Whether a line of the `[Desktop Entry]` group switches the entry off.
fn disables(line: &str) -> bool {
    key_value(line).is_some_and(|(key, value)| {
        (key == HIDDEN && value.eq_ignore_ascii_case("true"))
            || (key == GNOME_ENABLED && value.eq_ignore_ascii_case("false"))
    })
}

fn sets_visibility(line: &str) -> bool {
    key_value(line).is_some_and(|(key, _)| key == HIDDEN || key == GNOME_ENABLED)
}

/// `text` with the entry switched. Every other byte of the file stays as it was.
fn rewrite(text: &str, enabled: bool) -> Option<String> {
    let ending = if text.contains("\r\n") { "\r\n" } else { "\n" };
    let mut output = String::with_capacity(text.len() + 16);
    let mut inside = false;
    let mut found = false;
    for line in text.split_inclusive('\n') {
        let trimmed = line.trim();
        if trimmed.starts_with('[') {
            inside = trimmed == SECTION;
            found |= inside;
            output.push_str(line);
            if inside && !enabled {
                if !line.ends_with('\n') {
                    output.push_str(ending);
                }
                output.push_str("Hidden=true");
                output.push_str(ending);
            }
            continue;
        }
        let drop = inside
            && if enabled {
                disables(line)
            } else {
                sets_visibility(line)
            };
        if !drop {
            output.push_str(line);
        }
    }
    found.then_some(output)
}

fn write_replacing(directory: &Path, name: &str, content: &str) -> Result<(), AutostartError> {
    let target = directory.join(name);
    match fs::symlink_metadata(&target) {
        Ok(meta) if !meta.is_file() => return Err(invalid(&target, "not a regular file")),
        Ok(_) => {}
        Err(missing) if missing.kind() == io::ErrorKind::NotFound => {}
        Err(other) => return Err(io_error(&target, other)),
    }
    fs::create_dir_all(directory).map_err(|source| io_error(directory, source))?;
    let temporary = directory.join(format!(".{name}.homedeck-tmp"));
    let written = fs::File::create_new(&temporary).and_then(|mut file| {
        file.write_all(content.as_bytes())?;
        file.sync_all()
    });
    if let Err(source) = written {
        let _ = fs::remove_file(&temporary);
        return Err(io_error(&temporary, source));
    }
    fs::rename(&temporary, &target).map_err(|source| {
        let _ = fs::remove_file(&temporary);
        io_error(&target, source)
    })
}

/// Writes the user's copy of the entry with the new state. A system entry is copied into
/// the user's directory first; an entry already there is rewritten in place.
pub(crate) fn set_enabled(
    locations: &Locations,
    entry: &AutostartEntry,
    enabled: bool,
) -> Result<(), AutostartError> {
    let user_directory = locations
        .user_config
        .as_ref()
        .ok_or(AutostartError::NotToggleable(ToggleBlock::Unsupported))?
        .join(AUTOSTART_DIR);
    let source = Path::new(&entry.location);
    let name = source
        .file_name()
        .and_then(|name| name.to_str())
        .filter(|name| {
            source
                .extension()
                .is_some_and(|ext| ext == DESKTOP_EXTENSION)
                && !name.is_empty()
        })
        .ok_or_else(|| invalid(source, "not a desktop entry"))?;
    let content = read_definition(source).ok_or_else(|| invalid(source, "cannot be read"))?;
    let text = String::from_utf8(content).map_err(|_| invalid(source, "not valid UTF-8"))?;
    let rewritten =
        rewrite(&text, enabled).ok_or_else(|| invalid(source, "has no [Desktop Entry] group"))?;
    write_replacing(&user_directory, name, &rewritten)
}

#[cfg(test)]
mod tests {
    use std::path::PathBuf;

    use super::*;
    use crate::autostart::xdg::list;

    fn write(path: &Path, content: &str) {
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, content).unwrap();
    }

    struct Tree {
        _root: tempfile::TempDir,
        locations: Locations,
        user: PathBuf,
        system: PathBuf,
    }

    fn tree() -> Tree {
        let root = tempfile::tempdir().unwrap();
        let user = root.path().join("user");
        let system = root.path().join("system");
        let locations = Locations {
            user_config: Some(user.clone()),
            config_dirs: vec![system.clone()],
            ..Locations::default()
        };
        Tree {
            _root: root,
            locations,
            user,
            system,
        }
    }

    fn only(tree: &Tree) -> AutostartEntry {
        let mut entries = list(&tree.locations).unwrap();
        entries.retain(|entry| entry.source == "xdg_autostart");
        assert_eq!(entries.len(), 1, "{entries:?}");
        entries.remove(0)
    }

    #[test]
    fn disabling_adds_the_hidden_key_and_enabling_takes_it_out_again() {
        let tree = tree();
        let original =
            "# note\n[Desktop Entry]\nName=Sync\nExec=sync --go\n\n[Desktop Action x]\nName=X\n";
        write(&tree.user.join("autostart/sync.desktop"), original);

        set_enabled(&tree.locations, &only(&tree), false).unwrap();
        let hidden = fs::read_to_string(tree.user.join("autostart/sync.desktop")).unwrap();
        assert_eq!(
            hidden,
            "# note\n[Desktop Entry]\nHidden=true\nName=Sync\nExec=sync --go\n\n[Desktop Action x]\nName=X\n"
        );
        assert_eq!(only(&tree).enabled, Some(false));

        set_enabled(&tree.locations, &only(&tree), true).unwrap();
        assert_eq!(
            fs::read_to_string(tree.user.join("autostart/sync.desktop")).unwrap(),
            original
        );
        assert_eq!(only(&tree).enabled, Some(true));
    }

    #[test]
    fn a_system_entry_is_overridden_in_the_user_directory_and_left_alone() {
        let tree = tree();
        let system_file = tree.system.join("autostart/mail.desktop");
        let original = "[Desktop Entry]\nName=Mail\nExec=mail --tray\n";
        write(&system_file, original);
        let before = only(&tree);
        assert_eq!(before.scope, "machine");

        set_enabled(&tree.locations, &before, false).unwrap();
        assert_eq!(fs::read_to_string(&system_file).unwrap(), original);
        let after = only(&tree);
        assert_eq!((after.scope.as_str(), after.enabled), ("user", Some(false)));
        assert_eq!(after.command, "mail --tray");

        set_enabled(&tree.locations, &after, true).unwrap();
        let restored = only(&tree);
        assert_eq!(
            (restored.scope.as_str(), restored.enabled),
            ("user", Some(true))
        );
        assert_eq!(fs::read_to_string(&system_file).unwrap(), original);
    }

    #[test]
    fn gnome_style_disabling_is_undone_too_and_crlf_files_keep_their_endings() {
        let text = "[Desktop Entry]\r\nName=A\r\nX-GNOME-Autostart-enabled=false\r\nExec=a\r\n";
        assert_eq!(
            rewrite(text, true).unwrap(),
            "[Desktop Entry]\r\nName=A\r\nExec=a\r\n"
        );
        assert_eq!(
            rewrite("[Desktop Entry]\r\nExec=a\r\n", false).unwrap(),
            "[Desktop Entry]\r\nHidden=true\r\nExec=a\r\n"
        );
        assert_eq!(
            rewrite("[Desktop Entry]\nHidden=true\nHidden=true\nExec=a\n", false).unwrap(),
            "[Desktop Entry]\nHidden=true\nExec=a\n"
        );
        assert_eq!(
            rewrite("[Desktop Entry]\nHidden=false\nExec=a\n", true).unwrap(),
            "[Desktop Entry]\nHidden=false\nExec=a\n"
        );
        assert_eq!(
            rewrite("[Desktop Entry]", false).unwrap(),
            "[Desktop Entry]\nHidden=true\n"
        );
        assert_eq!(rewrite("Exec=a\n", false), None);
    }

    #[test]
    fn the_key_in_another_group_is_not_touched() {
        let text = "[Desktop Entry]\nExec=a\n[Desktop Action q]\nHidden=true\n";
        assert_eq!(rewrite(text, true).unwrap(), text);
    }

    #[test]
    fn nothing_is_written_without_a_user_directory_or_over_a_symlink() {
        let tree = tree();
        write(
            &tree.system.join("autostart/x.desktop"),
            "[Desktop Entry]\nExec=x\n",
        );
        let entry = only(&tree);
        let without = Locations::default();
        let error = set_enabled(&without, &entry, false).unwrap_err();
        assert_eq!(error.code(), "not_toggleable");

        let blocked = tree.user.join("autostart/x.desktop");
        fs::create_dir_all(&blocked).unwrap();
        let error = set_enabled(&tree.locations, &entry, false).unwrap_err();
        assert_eq!(error.code(), "os");
        assert!(blocked.is_dir());
    }

    #[cfg(unix)]
    #[test]
    fn a_symlinked_user_copy_is_refused_and_its_target_untouched() {
        let tree = tree();
        write(
            &tree.system.join("autostart/x.desktop"),
            "[Desktop Entry]\nExec=x\n",
        );
        let entry = only(&tree);
        let elsewhere = tree.user.join("elsewhere");
        write(&elsewhere, "keep");
        fs::create_dir_all(tree.user.join("autostart")).unwrap();
        std::os::unix::fs::symlink(&elsewhere, tree.user.join("autostart/x.desktop")).unwrap();
        assert!(set_enabled(&tree.locations, &entry, false).is_err());
        assert_eq!(fs::read_to_string(&elsewhere).unwrap(), "keep");
    }

    #[test]
    fn no_temporary_file_is_left_behind() {
        let tree = tree();
        write(
            &tree.system.join("autostart/x.desktop"),
            "[Desktop Entry]\nExec=x\n",
        );
        set_enabled(&tree.locations, &only(&tree), false).unwrap();
        let names: Vec<_> = fs::read_dir(tree.user.join("autostart"))
            .unwrap()
            .map(|entry| entry.unwrap().file_name().to_string_lossy().into_owned())
            .collect();
        assert_eq!(names, ["x.desktop"]);
    }
}
