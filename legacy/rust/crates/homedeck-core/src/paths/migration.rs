//! Adopting the directories the application used before it was renamed.
//!
//! Until the rename to homedeck the settings, data and log directories carried the name
//! `codepack`. On first use under the new name each of them is moved across, so nobody
//! loses settings, history, the extracted-bundle cache, logs or the suspended-process
//! journal.
//!
//! **Never loses data.** A directory is renamed when the platform allows it; otherwise it
//! is copied, every file's size is checked against its source, and only then is the old
//! one removed. If the move fails at any point the old directory stays in place and is
//! used as it is: a directory with an old name is a nuisance, a missing history is not.

use std::fs;
use std::io;
use std::path::{Path, PathBuf};

use super::LEGACY_APP_NAME;

/// For each `(old, new)` pair, the directory to use: `new` once it exists or has just been
/// populated from `old`, and `old` when it could not be moved.
pub(super) fn adopt_legacy_dirs(pairs: [(PathBuf, PathBuf); 3]) -> [PathBuf; 3] {
    let mut chosen: Vec<PathBuf> = Vec::with_capacity(3);
    for (index, (old, new)) in pairs.iter().enumerate() {
        let repeated = pairs[..index]
            .iter()
            .position(|(earlier_old, earlier_new)| earlier_old == old && earlier_new == new);
        chosen.push(match repeated {
            Some(earlier) => chosen[earlier].clone(),
            None => adopt(old, new),
        });
    }
    let mut chosen = chosen.into_iter();
    std::array::from_fn(|_| chosen.next().unwrap_or_default())
}

fn adopt(old: &Path, new: &Path) -> PathBuf {
    if new.exists() || !old.is_dir() {
        return new.to_path_buf();
    }
    if let Some(parent) = new.parent()
        && fs::create_dir_all(parent).is_err()
    {
        return old.to_path_buf();
    }
    if fs::rename(old, new).is_ok() {
        remove_emptied_app_root(old);
        return new.to_path_buf();
    }
    match copy_tree(old, new) {
        Ok(()) => {
            let _ = fs::remove_dir_all(old);
            remove_emptied_app_root(old);
            new.to_path_buf()
        }
        Err(_) => {
            let _ = fs::remove_dir_all(new);
            old.to_path_buf()
        }
    }
}

/// On Windows the old log directory sits in `<local>/codepack/logs`; once it has moved,
/// the now-empty `codepack` folder is tidied away. Only a directory with the old
/// application's name, and only when it is empty.
fn remove_emptied_app_root(moved: &Path) {
    if let Some(parent) = moved.parent()
        && parent
            .file_name()
            .is_some_and(|name| name == LEGACY_APP_NAME)
    {
        let _ = fs::remove_dir(parent);
    }
}

fn copy_tree(source: &Path, destination: &Path) -> io::Result<()> {
    fs::create_dir_all(destination)?;
    for entry in fs::read_dir(source)? {
        let entry = entry?;
        let target = destination.join(entry.file_name());
        let kind = entry.file_type()?;
        if kind.is_dir() {
            copy_tree(&entry.path(), &target)?;
        } else if kind.is_file() {
            let expected = entry.metadata()?.len();
            if fs::copy(entry.path(), &target)? != expected
                || fs::metadata(&target)?.len() != expected
            {
                return Err(io::Error::other("a copied file came out a different size"));
            }
        } else {
            return Err(io::Error::other(
                "an entry is neither a file nor a folder and cannot be copied",
            ));
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests;
