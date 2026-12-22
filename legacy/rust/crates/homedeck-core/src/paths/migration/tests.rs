use super::*;
use crate::paths::{Os, layout};

fn write(path: &Path, contents: &str) {
    fs::create_dir_all(path.parent().unwrap()).unwrap();
    fs::write(path, contents).unwrap();
}

fn pairs_for(os: Os, root: &Path) -> [(PathBuf, PathBuf); 3] {
    let home = root.join("home");
    let config = root.join("config");
    let local = root.join("local");
    let state = root.join("state");
    let old = layout(os, &home, &config, &local, &state, LEGACY_APP_NAME);
    let new = layout(os, &home, &config, &local, &state, crate::paths::APP_NAME);
    [(old.0, new.0), (old.1, new.1), (old.2, new.2)]
}

fn migrate_everything_on(os: Os) {
    let root = tempfile::tempdir().unwrap();
    let pairs = pairs_for(os, root.path());
    for (old, _) in &pairs {
        write(&old.join("marker.txt"), &old.display().to_string());
    }
    write(&pairs[1].0.join("suspended.json"), "[1,2,3]");
    write(
        &pairs[1].0.join("extracted").join("a").join("b.txt"),
        "cache",
    );

    let chosen = adopt_legacy_dirs(pairs.clone());

    for (index, (old, new)) in pairs.iter().enumerate() {
        assert_eq!(&chosen[index], new);
        assert!(new.join("marker.txt").is_file(), "{os:?}: {new:?}");
        assert!(
            !old.exists(),
            "{os:?}: the old directory must be gone: {old:?}"
        );
    }
    assert_eq!(
        fs::read_to_string(chosen[1].join("suspended.json")).unwrap(),
        "[1,2,3]"
    );
    assert_eq!(
        fs::read_to_string(chosen[1].join("extracted").join("a").join("b.txt")).unwrap(),
        "cache"
    );
}

#[test]
fn every_directory_moves_on_the_windows_layout() {
    migrate_everything_on(Os::Windows);
}

#[test]
fn every_directory_moves_on_the_mac_layout() {
    migrate_everything_on(Os::Mac);
}

#[test]
fn every_directory_moves_on_the_linux_layout() {
    migrate_everything_on(Os::Linux);
}

#[test]
fn the_emptied_old_application_folder_is_tidied_away_on_windows() {
    let root = tempfile::tempdir().unwrap();
    let pairs = pairs_for(Os::Windows, root.path());
    write(&pairs[2].0.join("codepack-2026-01-01.log"), "log");

    adopt_legacy_dirs(pairs.clone());

    assert!(pairs[2].1.join("codepack-2026-01-01.log").is_file());
    assert!(!pairs[2].0.parent().unwrap().exists());
}

#[test]
fn a_new_directory_that_already_exists_is_never_touched_or_merged_into() {
    let root = tempfile::tempdir().unwrap();
    let pairs = pairs_for(Os::Linux, root.path());
    write(&pairs[0].0.join("settings.json"), "old");
    write(&pairs[0].1.join("settings.json"), "new");

    let chosen = adopt_legacy_dirs(pairs.clone());

    assert_eq!(chosen[0], pairs[0].1);
    assert_eq!(
        fs::read_to_string(pairs[0].1.join("settings.json")).unwrap(),
        "new"
    );
    assert_eq!(
        fs::read_to_string(pairs[0].0.join("settings.json")).unwrap(),
        "old",
        "the old directory stays when the new one was already in use"
    );
}

#[test]
fn nothing_to_migrate_creates_nothing() {
    let root = tempfile::tempdir().unwrap();
    let pairs = pairs_for(Os::Linux, root.path());

    let chosen = adopt_legacy_dirs(pairs.clone());

    for (index, (_, new)) in pairs.iter().enumerate() {
        assert_eq!(&chosen[index], new);
        assert!(!new.exists());
    }
}

#[test]
fn a_move_that_cannot_start_leaves_the_old_directory_in_use() {
    let root = tempfile::tempdir().unwrap();
    let old = root.path().join("old");
    write(&old.join("settings.json"), "keep me");
    let blocker = root.path().join("blocker");
    fs::write(&blocker, "a file where a directory is needed").unwrap();
    let new = blocker.join("new");

    assert_eq!(adopt(&old, &new), old);
    assert_eq!(
        fs::read_to_string(old.join("settings.json")).unwrap(),
        "keep me"
    );
}

#[test]
fn the_copy_fallback_reproduces_the_whole_tree() {
    let root = tempfile::tempdir().unwrap();
    let source = root.path().join("source");
    write(&source.join("history.db"), "rows");
    write(&source.join("history.db-wal"), "recent");
    write(&source.join("nested").join("deep.txt"), "deep");
    let destination = root.path().join("destination");

    copy_tree(&source, &destination).unwrap();

    assert_eq!(
        fs::read_to_string(destination.join("history.db-wal")).unwrap(),
        "recent"
    );
    assert_eq!(
        fs::read_to_string(destination.join("nested").join("deep.txt")).unwrap(),
        "deep"
    );
    assert!(
        source.join("history.db").is_file(),
        "copying never removes the source"
    );
}
