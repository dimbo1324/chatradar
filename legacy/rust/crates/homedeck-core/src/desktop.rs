//! The user's Desktop folder: the default destination for anything the user saves.
//!
//! Resolved from the environment only, without calling a shell or an OS API, so the
//! headless CLI gets the same answer on every platform. The desktop shell prefers the
//! platform's own known-folder lookup and falls back to this.

use std::path::{Path, PathBuf};

use crate::paths::home_dir_from_env;

const DESKTOP: &str = "Desktop";
/// Windows redirects the Desktop into OneDrive when folder backup is on.
const ONEDRIVE_DESKTOP: &[&str] = &["OneDrive", "Desktop"];
const XDG_USER_DIRS_FILE: &[&str] = &[".config", "user-dirs.dirs"];
const XDG_DESKTOP_KEY: &str = "XDG_DESKTOP_DIR";

/// The Desktop if it exists, otherwise the home directory, otherwise `None`.
#[must_use]
pub fn desktop_dir() -> Option<PathBuf> {
    let home = home_dir_from_env()?;
    Some(desktop_dir_under(
        &home,
        read_xdg_user_dirs(&home).as_deref(),
    ))
}

/// The pure half of [`desktop_dir`]: `xdg_user_dirs` is the content of
/// `~/.config/user-dirs.dirs`, when there is one.
#[must_use]
pub fn desktop_dir_under(home: &Path, xdg_user_dirs: Option<&str>) -> PathBuf {
    let mut candidates = Vec::new();
    if let Some(configured) = xdg_user_dirs.and_then(|text| parse_xdg_desktop(text, home)) {
        candidates.push(configured);
    }
    candidates.push(home.join(DESKTOP));
    candidates.push(
        ONEDRIVE_DESKTOP
            .iter()
            .fold(home.to_path_buf(), |path, part| path.join(part)),
    );
    candidates
        .into_iter()
        .find(|candidate| candidate.is_dir())
        .unwrap_or_else(|| home.to_path_buf())
}

fn read_xdg_user_dirs(home: &Path) -> Option<String> {
    if !cfg!(target_os = "linux") {
        return None;
    }
    let file = XDG_USER_DIRS_FILE
        .iter()
        .fold(home.to_path_buf(), |path, part| path.join(part));
    std::fs::read_to_string(file).ok()
}

/// Parses `XDG_DESKTOP_DIR="$HOME/Desktop"` from `user-dirs.dirs`.
fn parse_xdg_desktop(text: &str, home: &Path) -> Option<PathBuf> {
    let value = text.lines().find_map(|line| {
        let (key, value) = line.trim().split_once('=')?;
        (key.trim() == XDG_DESKTOP_KEY).then(|| value.trim().trim_matches('"').to_string())
    })?;
    if let Some(rest) = value.strip_prefix("$HOME") {
        let rest = rest.trim_start_matches('/');
        return Some(if rest.is_empty() {
            home.to_path_buf()
        } else {
            home.join(rest)
        });
    }
    let path = PathBuf::from(value);
    path.is_absolute().then_some(path)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_existing_desktop_is_preferred() {
        let home = tempfile::tempdir().unwrap();
        std::fs::create_dir(home.path().join("Desktop")).unwrap();
        assert_eq!(
            desktop_dir_under(home.path(), None),
            home.path().join("Desktop")
        );
    }

    #[test]
    fn a_onedrive_desktop_is_found() {
        let home = tempfile::tempdir().unwrap();
        std::fs::create_dir_all(home.path().join("OneDrive").join("Desktop")).unwrap();
        assert_eq!(
            desktop_dir_under(home.path(), None),
            home.path().join("OneDrive").join("Desktop")
        );
    }

    #[test]
    fn without_a_desktop_the_home_directory_is_used() {
        let home = tempfile::tempdir().unwrap();
        assert_eq!(desktop_dir_under(home.path(), None), home.path());
    }

    #[test]
    fn the_xdg_setting_wins_when_it_exists() {
        let home = tempfile::tempdir().unwrap();
        std::fs::create_dir(home.path().join("Desktop")).unwrap();
        std::fs::create_dir(home.path().join("Рабочий стол")).unwrap();
        let dirs = "# comment\nXDG_DESKTOP_DIR=\"$HOME/Рабочий стол\"\n";
        assert_eq!(
            desktop_dir_under(home.path(), Some(dirs)),
            home.path().join("Рабочий стол")
        );
    }

    #[test]
    fn an_xdg_setting_pointing_nowhere_falls_back() {
        let home = tempfile::tempdir().unwrap();
        std::fs::create_dir(home.path().join("Desktop")).unwrap();
        let dirs = "XDG_DESKTOP_DIR=\"$HOME/missing\"\n";
        assert_eq!(
            desktop_dir_under(home.path(), Some(dirs)),
            home.path().join("Desktop")
        );
    }
}
