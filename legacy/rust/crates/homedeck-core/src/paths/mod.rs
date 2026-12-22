use std::path::{Path, PathBuf};

use crate::error::{CoreError, Result};

mod history_key;
mod migration;
mod untrusted;

pub use history_key::{display_path, display_text, history_key, history_key_spellings};
pub use untrusted::{
    DestinationError, UnsafeRelativePath, canonicalize_existing, relative_from_stored,
    resolve_prospective, safe_join, validate_destination_outside,
};

const APP_NAME: &str = "homedeck";
/// What the application was called before the rename; its directories are adopted on first
/// use (see [`migration`]).
const LEGACY_APP_NAME: &str = "codepack";
const LEGACY_SETTINGS_FILE_NAME: &str = ".project_exporter_desktop.json";
const LEGACY_PROFILES_FILE_NAME: &str = ".project_exporter_profiles.json";
const MODEL_LIMITS_FILE_NAME: &str = "model_limits.json";
const LEGACY_HISTORY_FILE_NAME: &str = ".project_exporter_history.json";
const SETTINGS_FILE_NAME: &str = "settings.json";
const DB_FILE_NAME: &str = "homedeck.db";
const LEGACY_DB_FILE_NAME: &str = "codepack.db";

/// Which OS layout to resolve application directories for (BLUEPRINT §D.4).
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Os {
    Windows,
    Mac,
    Linux,
}

fn current_os() -> Os {
    if cfg!(target_os = "windows") {
        Os::Windows
    } else if cfg!(target_os = "macos") {
        Os::Mac
    } else {
        Os::Linux
    }
}

/// The three directories this application owns, per platform (BLUEPRINT §D.4).
///
/// Settings, **data**, and logs. Data is separate from settings only on Linux, and that
/// is the whole reason it exists as a concept here: the XDG Base Directory specification
/// reserves `~/.config` for configuration, and the history database is not configuration.
///
/// Windows and macOS keep one directory for both: `%APPDATA%\homedeck` and
/// `~/Library/Application Support/homedeck` are where each platform expects an
/// application's own data as well as its settings, and moving an existing installation's
/// database for no reason would be a migration with nothing on the other side of it.
fn layout(
    os: Os,
    home_dir: &Path,
    config_dir: &Path,
    data_local_dir: &Path,
    state_dir: &Path,
    app_name: &str,
) -> (PathBuf, PathBuf, PathBuf) {
    let settings_dir = config_dir.join(app_name);
    let (data_dir, log_dir) = match os {
        Os::Windows => (
            settings_dir.clone(),
            data_local_dir.join(app_name).join("logs"),
        ),
        Os::Mac => (
            settings_dir.clone(),
            home_dir.join("Library").join("Logs").join(app_name),
        ),
        // No `logs` subdirectory: BLUEPRINT §D.4 fixes this exact form
        // (`~/.local/state/homedeck`); matching the other platforms is open question Q49.
        Os::Linux => (data_local_dir.join(app_name), state_dir.join(app_name)),
    };
    (settings_dir, data_dir, log_dir)
}

pub(crate) fn home_dir_from_env() -> Option<PathBuf> {
    if cfg!(target_os = "windows") {
        // `HOME` stays in the chain after `USERPROFILE`: it is what Git Bash and MSYS set
        // on Windows, so a developer running the CLI from that shell still resolves a
        // home directory.
        std::env::var_os("USERPROFILE")
            .or_else(|| std::env::var_os("HOME"))
            .map(PathBuf::from)
    } else {
        std::env::var_os("HOME").map(PathBuf::from)
    }
}

/// The value half of [`xdg_dir`], taking the environment's answer as a parameter
/// instead of reading it — which is what makes this testable at all without an
/// `std::env::set_var` call: that function is `unsafe fn` on this toolchain (a genuine
/// multi-threaded soundness hazard, POSIX `setenv` racing a concurrent `getenv`), and
/// this workspace forbids `unsafe` outright.
///
/// `value` being empty is treated the same as `None` — the specification requires it,
/// and it is what a shell that exports the variable without setting it produces.
fn xdg_dir_from(value: Option<&std::ffi::OsStr>, default: PathBuf) -> PathBuf {
    match value {
        Some(value) if !value.is_empty() => PathBuf::from(value),
        _ => default,
    }
}

/// Reads one `$XDG_*_HOME`-shaped variable, falling back to `default`.
fn xdg_dir(var: &str, default: PathBuf) -> PathBuf {
    xdg_dir_from(std::env::var_os(var).as_deref(), default)
}

fn resolve_base_dirs() -> Result<(PathBuf, PathBuf, PathBuf, PathBuf)> {
    let home_dir = home_dir_from_env().ok_or(CoreError::NoAppDirectories)?;
    let (config_dir, data_local_dir, state_dir) = match current_os() {
        Os::Windows => {
            let roaming = std::env::var_os("APPDATA")
                .map(PathBuf::from)
                .ok_or(CoreError::NoAppDirectories)?;
            let local = std::env::var_os("LOCALAPPDATA")
                .map(PathBuf::from)
                .ok_or(CoreError::NoAppDirectories)?;
            // Unused by `layout` on this platform (logs live under `local` instead);
            // carried anyway so every platform returns the same shape.
            let state = local.clone();
            (roaming, local, state)
        }
        Os::Mac => {
            // One directory for both; `layout` records why.
            let support = home_dir.join("Library").join("Application Support");
            (support.clone(), support.clone(), support)
        }
        Os::Linux => {
            let config = xdg_dir("XDG_CONFIG_HOME", home_dir.join(".config"));
            let data = xdg_dir("XDG_DATA_HOME", home_dir.join(".local").join("share"));
            let state = xdg_dir("XDG_STATE_HOME", home_dir.join(".local").join("state"));
            (config, data, state)
        }
    };
    Ok((home_dir, config_dir, data_local_dir, state_dir))
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct AppPaths {
    home_dir: PathBuf,
    settings_dir: PathBuf,
    data_dir: PathBuf,
    log_dir: PathBuf,
}

impl AppPaths {
    /// The real directories for this user. A set of directories still carrying the
    /// pre-rename name `codepack` is moved to the new one first, so existing settings,
    /// history and logs carry over; if that move fails the old directory is used as it is.
    pub fn resolve() -> Result<Self> {
        let (home_dir, config_dir, data_local_dir, state_dir) = resolve_base_dirs()?;
        let named = |app_name| {
            layout(
                current_os(),
                &home_dir,
                &config_dir,
                &data_local_dir,
                &state_dir,
                app_name,
            )
        };
        let (old_settings, old_data, old_log) = named(LEGACY_APP_NAME);
        let (settings_dir, data_dir, log_dir) = named(APP_NAME);
        let [settings_dir, data_dir, log_dir] = migration::adopt_legacy_dirs([
            (old_settings, settings_dir),
            (old_data, data_dir),
            (old_log, log_dir),
        ]);
        Ok(Self {
            home_dir,
            settings_dir,
            data_dir,
            log_dir,
        })
    }

    pub fn for_root(root: &Path) -> Self {
        let home_dir = root.join("home");
        let config_dir = root.join("config");
        let data_local_dir = root.join("data_local");
        let state_dir = root.join("state");
        let (settings_dir, data_dir, log_dir) = layout(
            current_os(),
            &home_dir,
            &config_dir,
            &data_local_dir,
            &state_dir,
            APP_NAME,
        );
        Self {
            home_dir,
            settings_dir,
            data_dir,
            log_dir,
        }
    }

    pub fn settings_dir(&self) -> &Path {
        &self.settings_dir
    }

    pub fn log_dir(&self) -> &Path {
        &self.log_dir
    }

    /// The user's home directory, as resolved for this platform.
    ///
    /// Exists so a caller can strip it out of text before handing that text to someone
    /// else — `homedeck doctor --collect-logs` redacts it out of copied log lines.
    pub fn home_dir(&self) -> &Path {
        &self.home_dir
    }

    pub fn settings_file(&self) -> PathBuf {
        self.settings_dir.join(SETTINGS_FILE_NAME)
    }

    pub fn legacy_settings_file(&self) -> PathBuf {
        self.home_dir.join(LEGACY_SETTINGS_FILE_NAME)
    }

    /// Mirrors legacy's `HISTORY_FILE = SETTINGS_FILE.with_name(".project_exporter_history.json")`
    /// (`export_history.py`): a flat JSON file sitting next to the legacy settings
    /// file in the user's home directory, read-only from this crate's perspective —
    /// `homedeck-storage` (S5) imports it once, explicitly, into SQLite.
    pub fn legacy_history_file(&self) -> PathBuf {
        self.home_dir.join(LEGACY_HISTORY_FILE_NAME)
    }

    pub fn data_dir(&self) -> &Path {
        &self.data_dir
    }

    /// Where the history database belongs. On Linux that is `$XDG_DATA_HOME/homedeck`,
    /// not the settings directory; see [`layout`].
    ///
    /// A getter, so it does no I/O and moves nothing: an installation that still has its
    /// database in the old place is handled by [`migrated_db_file`], which the two
    /// callers that open the database go through.
    pub fn db_file(&self) -> PathBuf {
        self.data_dir.join(DB_FILE_NAME)
    }

    /// Where the database used to live: beside the settings, on every platform.
    ///
    /// Equal to [`Self::db_file`] on Windows and macOS, where nothing moved.
    pub fn superseded_db_file(&self) -> PathBuf {
        self.settings_dir.join(DB_FILE_NAME)
    }

    /// Legacy's `USER_EXPORT_PROFILES_FILE` (`export_profiles.py`): the second settings
    /// file, holding user-defined export profiles. It stays in the home directory
    /// beside the legacy settings file rather than moving into `settings_dir`, because
    /// it is the very file existing installations already have — relocating it would
    /// orphan every profile a user has saved.
    pub fn user_profiles_file(&self) -> PathBuf {
        self.home_dir.join(LEGACY_PROFILES_FILE_NAME)
    }

    /// Optional override for the model context-window table
    /// ([`homedeck_tokens::ModelContextLimits::load_or_default`], BLUEPRINT §B.2). Lives
    /// in `settings_dir`, not the home directory: it is new, so there is no legacy
    /// location to stay compatible with, and it is application data rather than
    /// something the user is expected to find by accident.
    pub fn model_limits_file(&self) -> PathBuf {
        self.settings_dir.join(MODEL_LIMITS_FILE_NAME)
    }
}

/// The database to open, having first moved one left behind by an older version.
///
/// On Linux the database moved out of `~/.config/homedeck` and into
/// `$XDG_DATA_HOME/homedeck` ([`layout`] explains why); an older installation still has
/// its history in the old place.
///
/// **Never fails, and never loses data.** If anything about the move does not work — a
/// cross-device rename, a read-only directory, a permission the user does not have —
/// this returns the *old* path and the application keeps using the database where it
/// already is. A wrong directory is a nuisance; a missing history is not.
///
/// The `-wal` and `-shm` siblings travel with it. A WAL file holds committed transactions
/// that have not been checkpointed into the main file yet, so moving the database without
/// it can discard the most recent exports — the exact data the user would notice.
///
/// The same function carries the rename: a database still called `codepack.db` becomes
/// `homedeck.db` here, wherever the directory migration left it. On Windows and macOS
/// that rename is the only thing it does.
pub fn migrated_db_file(paths: &AppPaths) -> PathBuf {
    let destination = paths.db_file();
    if destination.exists() {
        return destination;
    }
    let candidates = [
        paths.superseded_db_file(),
        paths.data_dir.join(LEGACY_DB_FILE_NAME),
        paths.settings_dir.join(LEGACY_DB_FILE_NAME),
    ];
    let Some(source) = candidates
        .into_iter()
        .find(|candidate| *candidate != destination && candidate.is_file())
    else {
        return destination;
    };

    if std::fs::create_dir_all(&paths.data_dir).is_err() {
        return source;
    }
    if !move_file(&source, &destination) {
        return source;
    }

    // Best effort, and after the database itself: a sidecar that fails to move leaves a
    // stale file behind, which SQLite ignores, rather than a database without its log.
    for suffix in ["-wal", "-shm"] {
        let sidecar = with_suffix(&source, suffix);
        if sidecar.is_file() {
            let _ = move_file(&sidecar, &with_suffix(&destination, suffix));
        }
    }
    destination
}

/// Renames, falling back to copy-and-remove when the two paths are on different
/// filesystems — `~/.config` and `~/.local/share` usually are not, but a separately
/// mounted one is a normal thing for someone to have arranged.
fn move_file(source: &Path, destination: &Path) -> bool {
    if std::fs::rename(source, destination).is_ok() {
        return true;
    }
    if std::fs::copy(source, destination).is_err() {
        return false;
    }
    // The copy is what matters; a source that will not delete leaves a harmless orphan.
    let _ = std::fs::remove_file(source);
    true
}

fn with_suffix(path: &Path, suffix: &str) -> PathBuf {
    let mut name = path.as_os_str().to_os_string();
    name.push(suffix);
    PathBuf::from(name)
}

#[cfg(test)]
mod tests;
