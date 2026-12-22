//! Locating a per-project file that was renamed when the product became homedeck.
//!
//! `.homedeck.toml` and `.homedeck-allow` are the names written and read first. A
//! repository that still carries `.codepack.toml` / `.codepack-allow` keeps working: the
//! old name is read when the new one is absent. When both exist the new one wins and the
//! old one is reported as shadowed, so nobody edits a file that is no longer read.

use std::path::{Path, PathBuf};

pub(crate) fn locate(project_root: &Path, current: &str, legacy: &str) -> Option<PathBuf> {
    let path = project_root.join(current);
    if path.is_file() {
        return Some(path);
    }
    let path = project_root.join(legacy);
    path.is_file().then_some(path)
}

pub(crate) fn shadowed(project_root: &Path, current: &str, legacy: &str) -> Option<PathBuf> {
    let old = project_root.join(legacy);
    (project_root.join(current).is_file() && old.is_file()).then_some(old)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_new_name_is_read_first_and_the_old_one_is_the_fallback() {
        let dir = tempfile::tempdir().unwrap();
        assert!(locate(dir.path(), ".homedeck.toml", ".codepack.toml").is_none());

        std::fs::write(dir.path().join(".codepack.toml"), "").unwrap();
        let found = locate(dir.path(), ".homedeck.toml", ".codepack.toml").unwrap();
        assert!(found.ends_with(".codepack.toml"));
        assert!(shadowed(dir.path(), ".homedeck.toml", ".codepack.toml").is_none());

        std::fs::write(dir.path().join(".homedeck.toml"), "").unwrap();
        let found = locate(dir.path(), ".homedeck.toml", ".codepack.toml").unwrap();
        assert!(found.ends_with(".homedeck.toml"));
        let old = shadowed(dir.path(), ".homedeck.toml", ".codepack.toml").unwrap();
        assert!(old.ends_with(".codepack.toml"));
    }
}
