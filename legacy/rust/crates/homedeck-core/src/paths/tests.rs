use super::*;

#[test]
fn windows_layout_matches_blueprint_d4() {
    let (settings_dir, data_dir, log_dir) = layout(
        Os::Windows,
        Path::new("C:/Users/dev"),
        Path::new("C:/Users/dev/AppData/Roaming"),
        Path::new("C:/Users/dev/AppData/Local"),
        Path::new("C:/Users/dev/AppData/Local"),
        APP_NAME,
    );
    assert_eq!(
        settings_dir,
        Path::new("C:/Users/dev/AppData/Roaming/homedeck")
    );
    // One directory for settings and data. Existing installations have their
    // database here and nothing about Windows asks for it to move.
    assert_eq!(data_dir, settings_dir);
    assert_eq!(
        log_dir,
        Path::new("C:/Users/dev/AppData/Local/homedeck/logs")
    );
}

#[test]
fn macos_layout_matches_blueprint_d4() {
    let (settings_dir, data_dir, log_dir) = layout(
        Os::Mac,
        Path::new("/Users/dev"),
        Path::new("/Users/dev/Library/Application Support"),
        Path::new("/Users/dev/Library/Application Support"),
        Path::new("/Users/dev/Library/Application Support"),
        APP_NAME,
    );
    assert_eq!(
        settings_dir,
        Path::new("/Users/dev/Library/Application Support/homedeck")
    );
    assert_eq!(data_dir, settings_dir);
    assert_eq!(log_dir, Path::new("/Users/dev/Library/Logs/homedeck"));
}

/// The one platform where settings and data are different directories, which is the
/// whole reason `data_dir` exists: XDG reserves `~/.config` for configuration, and a
/// SQLite history with a `-wal` beside it is not configuration.
#[test]
fn linux_layout_matches_blueprint_d4() {
    let (settings_dir, data_dir, log_dir) = layout(
        Os::Linux,
        Path::new("/home/dev"),
        Path::new("/home/dev/.config"),
        Path::new("/home/dev/.local/share"),
        Path::new("/home/dev/.local/state"),
        APP_NAME,
    );
    assert_eq!(settings_dir, Path::new("/home/dev/.config/homedeck"));
    assert_eq!(data_dir, Path::new("/home/dev/.local/share/homedeck"));
    assert_ne!(data_dir, settings_dir);
    assert_eq!(log_dir, Path::new("/home/dev/.local/state/homedeck"));
}

#[test]
fn xdg_state_home_overrides_the_default_when_set() {
    let value = xdg_dir_from(
        Some(std::ffi::OsStr::new("/mnt/state")),
        PathBuf::from("/home/dev/.local/state"),
    );
    assert_eq!(value, Path::new("/mnt/state"));
}

#[test]
fn an_unset_xdg_state_home_falls_back_to_the_specifications_default() {
    let value = xdg_dir_from(None, PathBuf::from("/home/dev/.local/state"));
    assert_eq!(value, Path::new("/home/dev/.local/state"));
}

/// A shell that `export`s a variable without ever assigning it produces an empty
/// value, not an absent one — the specification treats the two the same, and so
/// must this.
#[test]
fn an_empty_xdg_state_home_is_treated_as_unset() {
    let value = xdg_dir_from(
        Some(std::ffi::OsStr::new("")),
        PathBuf::from("/home/dev/.local/state"),
    );
    assert_eq!(value, Path::new("/home/dev/.local/state"));
}

/// A `for_root` layout with the Linux split forced, so the migration can be tested
/// on any host. `AppPaths` fields are private and `for_root` follows the *running*
/// platform, which on Windows would make both paths equal and the test vacuous.
fn split_paths(root: &Path) -> AppPaths {
    AppPaths {
        home_dir: root.join("home"),
        settings_dir: root.join("config").join(APP_NAME),
        data_dir: root.join("data").join(APP_NAME),
        log_dir: root.join("state").join(APP_NAME),
    }
}

fn write(path: &Path, contents: &str) {
    std::fs::create_dir_all(path.parent().unwrap()).unwrap();
    std::fs::write(path, contents).unwrap();
}

#[test]
fn a_database_left_in_the_settings_directory_moves_to_the_data_directory() {
    let root = tempfile::tempdir().unwrap();
    let paths = split_paths(root.path());
    write(&paths.superseded_db_file(), "history");

    let opened = migrated_db_file(&paths);

    assert_eq!(opened, paths.db_file());
    assert_eq!(std::fs::read_to_string(&opened).unwrap(), "history");
    assert!(
        !paths.superseded_db_file().exists(),
        "the old file must not be left behind as a second, stale history"
    );
}

/// The sidecars matter more than they look: a WAL holds committed transactions that
/// have not been checkpointed into the main file, so moving the database without it
/// silently discards the most recent exports — the ones a user would notice first.
#[test]
fn the_write_ahead_log_travels_with_the_database() {
    let root = tempfile::tempdir().unwrap();
    let paths = split_paths(root.path());
    write(&paths.superseded_db_file(), "history");
    write(&with_suffix(&paths.superseded_db_file(), "-wal"), "recent");
    write(&with_suffix(&paths.superseded_db_file(), "-shm"), "shared");

    let opened = migrated_db_file(&paths);

    assert_eq!(
        std::fs::read_to_string(with_suffix(&opened, "-wal")).unwrap(),
        "recent"
    );
    assert!(with_suffix(&opened, "-shm").is_file());
}

/// Two databases means the new one is authoritative: it is the one every version
/// since the move has been writing to.
#[test]
fn an_existing_database_at_the_new_path_is_never_overwritten() {
    let root = tempfile::tempdir().unwrap();
    let paths = split_paths(root.path());
    write(&paths.superseded_db_file(), "old");
    write(&paths.db_file(), "current");

    let opened = migrated_db_file(&paths);

    assert_eq!(opened, paths.db_file());
    assert_eq!(std::fs::read_to_string(&opened).unwrap(), "current");
}

#[test]
fn nothing_to_move_returns_the_new_path_and_creates_nothing() {
    let root = tempfile::tempdir().unwrap();
    let paths = split_paths(root.path());

    let opened = migrated_db_file(&paths);

    assert_eq!(opened, paths.db_file());
    assert!(!opened.exists(), "an absent database is not created here");
}

/// Windows and macOS: one directory, so there is nothing to move and the function is
/// an immediate no-op rather than a rename onto itself.
#[test]
fn a_layout_with_one_directory_leaves_the_database_alone() {
    let root = tempfile::tempdir().unwrap();
    let mut paths = split_paths(root.path());
    paths.data_dir = paths.settings_dir.clone();
    write(&paths.db_file(), "history");

    let opened = migrated_db_file(&paths);

    assert_eq!(opened, paths.superseded_db_file());
    assert_eq!(std::fs::read_to_string(&opened).unwrap(), "history");
}

#[test]
fn for_root_never_leaves_the_given_root() {
    let root = Path::new("/tmp/homedeck-test-root");
    let paths = AppPaths::for_root(root);
    assert!(paths.settings_dir().starts_with(root));
    assert!(paths.log_dir().starts_with(root));
    assert!(paths.legacy_settings_file().starts_with(root));
}

#[test]
fn legacy_settings_file_is_a_flat_file_in_home() {
    let paths = AppPaths::for_root(Path::new("/tmp/homedeck-test-root"));
    assert_eq!(
        paths.legacy_settings_file().file_name().unwrap(),
        ".project_exporter_desktop.json"
    );
    assert_eq!(
        paths.legacy_settings_file().parent(),
        Some(paths.home_dir.as_path())
    );
}

#[test]
fn settings_file_lives_under_settings_dir() {
    let paths = AppPaths::for_root(Path::new("/tmp/homedeck-test-root"));
    assert_eq!(paths.settings_file().parent(), Some(paths.settings_dir()));
    assert_eq!(paths.settings_file().file_name().unwrap(), "settings.json");
}

#[test]
fn legacy_history_file_is_a_flat_file_in_home_next_to_legacy_settings() {
    let paths = AppPaths::for_root(Path::new("/tmp/homedeck-test-root"));
    assert_eq!(
        paths.legacy_history_file().file_name().unwrap(),
        ".project_exporter_history.json"
    );
    assert_eq!(
        paths.legacy_history_file().parent(),
        Some(paths.home_dir.as_path())
    );
    assert_eq!(
        paths.legacy_history_file().parent(),
        paths.legacy_settings_file().parent()
    );
}

/// The database lives in the data directory, which is the settings directory only
/// where the platform says those are the same place.
#[test]
fn db_file_lives_under_the_data_dir() {
    let paths = AppPaths::for_root(Path::new("/tmp/homedeck-test-root"));
    assert_eq!(paths.db_file().parent(), Some(paths.data_dir()));
    assert_eq!(paths.db_file().file_name().unwrap(), "homedeck.db");
}

/// And on a split layout it is genuinely *not* beside the settings — the whole point
/// of the move. Forced rather than taken from the running platform, so this holds on
/// the Windows machine the project is developed on as well as on Linux.
#[test]
fn a_split_layout_keeps_the_database_out_of_the_settings_directory() {
    let root = tempfile::tempdir().unwrap();
    let paths = split_paths(root.path());
    assert_ne!(paths.db_file().parent(), Some(paths.settings_dir()));
    assert_eq!(paths.db_file().parent(), Some(paths.data_dir()));
    assert_eq!(
        paths.superseded_db_file().parent(),
        Some(paths.settings_dir())
    );
}

#[test]
fn user_profiles_file_sits_beside_the_legacy_settings_file() {
    let paths = AppPaths::for_root(Path::new("/tmp/homedeck-test-root"));
    assert_eq!(
        paths.user_profiles_file().parent(),
        paths.legacy_settings_file().parent(),
        "existing installations already have this file in the home directory"
    );
    assert_eq!(
        paths.user_profiles_file().file_name().unwrap(),
        ".project_exporter_profiles.json"
    );
}

#[test]
fn model_limits_file_lives_under_settings_dir() {
    let paths = AppPaths::for_root(Path::new("/tmp/homedeck-test-root"));
    assert_eq!(
        paths.model_limits_file().parent(),
        Some(paths.settings_dir())
    );
    assert_eq!(
        paths.model_limits_file().file_name().unwrap(),
        "model_limits.json"
    );
}

#[test]
fn a_database_still_named_after_the_old_product_is_renamed_in_place_with_its_sidecars() {
    let root = tempfile::tempdir().unwrap();
    let paths = split_paths(root.path());
    let old = paths.data_dir.join(LEGACY_DB_FILE_NAME);
    write(&old, "history");
    write(&with_suffix(&old, "-wal"), "recent");
    write(&with_suffix(&old, "-shm"), "shared");

    let opened = migrated_db_file(&paths);

    assert_eq!(opened, paths.db_file());
    assert_eq!(std::fs::read_to_string(&opened).unwrap(), "history");
    assert_eq!(
        std::fs::read_to_string(with_suffix(&opened, "-wal")).unwrap(),
        "recent"
    );
    assert!(with_suffix(&opened, "-shm").is_file());
    assert!(!old.exists());
}

#[test]
fn a_database_from_before_the_linux_move_and_the_rename_reaches_the_data_directory() {
    let root = tempfile::tempdir().unwrap();
    let paths = split_paths(root.path());
    write(
        &paths.settings_dir.join(LEGACY_DB_FILE_NAME),
        "oldest history",
    );

    let opened = migrated_db_file(&paths);

    assert_eq!(opened, paths.db_file());
    assert_eq!(std::fs::read_to_string(&opened).unwrap(), "oldest history");
}

#[test]
fn a_database_named_after_the_old_product_never_replaces_the_current_one() {
    let root = tempfile::tempdir().unwrap();
    let paths = split_paths(root.path());
    write(&paths.data_dir.join(LEGACY_DB_FILE_NAME), "old");
    write(&paths.db_file(), "current");

    let opened = migrated_db_file(&paths);

    assert_eq!(std::fs::read_to_string(&opened).unwrap(), "current");
    assert!(paths.data_dir.join(LEGACY_DB_FILE_NAME).is_file());
}

#[test]
fn the_old_product_name_lays_out_the_old_directories() {
    let old = layout(
        Os::Linux,
        Path::new("/home/dev"),
        Path::new("/home/dev/.config"),
        Path::new("/home/dev/.local/share"),
        Path::new("/home/dev/.local/state"),
        LEGACY_APP_NAME,
    );
    assert_eq!(old.0, Path::new("/home/dev/.config/codepack"));
    assert_eq!(old.1, Path::new("/home/dev/.local/share/codepack"));
    assert_eq!(old.2, Path::new("/home/dev/.local/state/codepack"));
}
