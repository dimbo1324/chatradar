//! RAR output, and tool discovery, through an installed RAR command-line tool.
//!
//! RAR's compression algorithm is proprietary: there is no open-source encoder, and the
//! UnRAR licence explicitly forbids using its source to create RAR archives. The only
//! lawful way to write one is RARLAB's own `rar` (`Rar.exe`, shipped with WinRAR), so
//! this module finds that tool and drives it. When it is absent the format is reported
//! as unavailable with instructions, never silently replaced by another container.
//!
//! Members are handed over through a UTF-8 list file (`-scfl`) with the tool's working
//! directory set to the members' common root, so stored names are exactly the relative
//! names the caller chose, Unicode included.

#[cfg(test)]
mod tests;

use std::ffi::OsString;
use std::io::{Read, Seek, SeekFrom, Write};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::time::Duration;

use homedeck_core::CancellationToken;

use crate::error::{ArchiveError, Result};

/// Overrides discovery with an explicit path to the `rar` executable.
pub const RAR_PATH_ENV: &str = "HOMEDECK_RAR";
/// The pre-rename spelling of [`RAR_PATH_ENV`], consulted only when the new one is unset.
pub const LEGACY_RAR_PATH_ENV: &str = "CODEPACK_RAR";
/// How often a running `rar` is checked for completion and cancellation.
pub(crate) const POLL_INTERVAL: Duration = Duration::from_millis(50);
/// Normal compression (`-m3`), RAR5 format (`-ma5`), no interactive questions. The
/// user's own configuration is ignored (`-cfg-`) and identical files are stored in full
/// (`-oi-`): a file reference is a link, which the reader refuses.
const RAR_SWITCHES: &[&str] = &["a", "-idq", "-y", "-cfg-", "-oi-", "-ma5", "-m3", "-scfl"];

#[cfg(windows)]
const EXECUTABLE_NAMES: &[&str] = &["Rar.exe", "rar.exe"];
#[cfg(not(windows))]
const EXECUTABLE_NAMES: &[&str] = &["rar"];

/// Reading also works with the free `UnRAR`. On Unix `rar` comes first, because a
/// different program is packaged under the name `unrar` there.
#[cfg(windows)]
const READER_NAMES: &[&str] = &["UnRAR.exe", "unrar.exe", "Rar.exe", "rar.exe"];
#[cfg(not(windows))]
const READER_NAMES: &[&str] = &["rar", "unrar"];

/// Directories where installers put the tool when it is not on `PATH`.
#[cfg(windows)]
fn well_known_dirs() -> Vec<PathBuf> {
    ["ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"]
        .iter()
        .filter_map(std::env::var_os)
        .map(|base| PathBuf::from(base).join("WinRAR"))
        .collect()
}

#[cfg(not(windows))]
fn well_known_dirs() -> Vec<PathBuf> {
    [
        "/usr/local/bin",
        "/usr/bin",
        "/opt/homebrew/bin",
        "/opt/rar",
    ]
    .iter()
    .map(PathBuf::from)
    .collect()
}

fn override_from(current: Option<OsString>, legacy: Option<OsString>) -> Option<OsString> {
    current.filter(|value| !value.is_empty()).or(legacy)
}

fn rar_override() -> Option<OsString> {
    override_from(
        std::env::var_os(RAR_PATH_ENV),
        std::env::var_os(LEGACY_RAR_PATH_ENV),
    )
}

/// Whether RAR can be written on this machine, and with what.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct RarAvailability {
    pub tool: Option<PathBuf>,
}

impl RarAvailability {
    #[must_use]
    pub fn detect() -> Self {
        Self {
            tool: locate_rar_tool(rar_override(), std::env::var_os("PATH"), &well_known_dirs()),
        }
    }
}

/// Finds the tool: the explicit override first, then `PATH`, then install locations.
#[must_use]
pub fn locate_rar_tool(
    override_path: Option<OsString>,
    path_var: Option<OsString>,
    well_known: &[PathBuf],
) -> Option<PathBuf> {
    locate_tool(override_path, path_var, well_known, EXECUTABLE_NAMES)
}

/// A tool that can list and print an archive.
pub(crate) fn locate_reader_tool() -> Option<PathBuf> {
    locate_tool(
        rar_override(),
        std::env::var_os("PATH"),
        &well_known_dirs(),
        READER_NAMES,
    )
}

fn locate_tool(
    override_path: Option<OsString>,
    path_var: Option<OsString>,
    well_known: &[PathBuf],
    names: &[&str],
) -> Option<PathBuf> {
    if let Some(explicit) = override_path.map(PathBuf::from) {
        return explicit.is_file().then_some(explicit);
    }
    let searched = path_var
        .map(|value| std::env::split_paths(&value).collect::<Vec<_>>())
        .unwrap_or_default();
    searched
        .iter()
        .chain(well_known)
        .flat_map(|dir| names.iter().map(move |name| dir.join(name)))
        .find(|candidate| candidate.is_file())
}

/// Settings every tool process gets: no console window flashing up from the desktop
/// app, and a UTF-8 locale where the tool takes its output encoding from it.
pub(crate) fn prepare_command(command: &mut Command) {
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        /// `CREATE_NO_WINDOW` from the Win32 process creation flags.
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        command.creation_flags(CREATE_NO_WINDOW);
    }
    #[cfg(not(windows))]
    command.env("LC_ALL", "C.UTF-8");
}

/// Groups `(absolute, stored name)` pairs by the directory the stored name is relative
/// to, keeping order. `rar` stores names relative to its working directory, so each
/// group is one invocation.
#[must_use]
pub(crate) fn group_by_base(members: &[(PathBuf, PathBuf)]) -> Vec<(PathBuf, Vec<PathBuf>)> {
    let mut groups: Vec<(PathBuf, Vec<PathBuf>)> = Vec::new();
    for (absolute, relative) in members {
        let base = base_of(absolute, relative);
        match groups.iter_mut().find(|(existing, _)| *existing == base) {
            Some((_, names)) => names.push(relative.clone()),
            None => groups.push((base, vec![relative.clone()])),
        }
    }
    groups
}

fn base_of(absolute: &Path, relative: &Path) -> PathBuf {
    let depth = relative.components().count();
    let mut base = absolute.to_path_buf();
    for _ in 0..depth {
        if !base.pop() {
            break;
        }
    }
    base
}

/// Writes `members` into a new RAR archive at `archive_path` with `tool`. Returns how
/// many members were written. The caller owns the path: an existing file there is
/// appended to, so callers write to a fresh staging path.
pub(crate) fn write_rar(
    tool: &Path,
    archive_path: &Path,
    members: &[(PathBuf, PathBuf)],
    cancel: &CancellationToken,
) -> Result<usize> {
    let archive_abs = absolute(archive_path);
    let mut written = 0;
    for (base, names) in group_by_base(members) {
        if cancel.is_cancelled() {
            return Err(ArchiveError::Cancelled);
        }
        let list = write_list_file(&archive_abs, &names)?;
        let status = run_rar(tool, &base, &archive_abs, &list, cancel);
        drop(list);
        status?;
        written += names.len();
    }
    Ok(written)
}

fn absolute(path: &Path) -> PathBuf {
    if path.is_absolute() {
        path.to_path_buf()
    } else {
        std::env::current_dir()
            .map(|cwd| cwd.join(path))
            .unwrap_or_else(|_| path.to_path_buf())
    }
}

/// Command-line arguments for one invocation, without the program name.
#[must_use]
pub(crate) fn rar_arguments(archive_path: &Path, list_file: &Path) -> Vec<OsString> {
    let mut list_arg = OsString::from("@");
    list_arg.push(list_file);
    RAR_SWITCHES
        .iter()
        .map(OsString::from)
        .chain([
            OsString::from("--"),
            archive_path.as_os_str().to_os_string(),
            list_arg,
        ])
        .collect()
}

/// Closed before `rar` runs (Windows opens temp files without sharing, which locks the
/// tool out) and deleted when the returned guard drops.
fn write_list_file(archive_path: &Path, names: &[PathBuf]) -> Result<tempfile::TempPath> {
    let dir = archive_path.parent().unwrap_or_else(|| Path::new("."));
    let mut list = tempfile::Builder::new()
        .prefix(".homedeck-rar-")
        .suffix(".lst")
        .tempfile_in(dir)
        .map_err(|source| ArchiveError::Write {
            path: dir.to_path_buf(),
            source,
        })?;
    for name in names {
        writeln!(list, "{}", name.display()).map_err(|source| ArchiveError::Write {
            path: list.path().to_path_buf(),
            source,
        })?;
    }
    list.flush().map_err(|source| ArchiveError::Write {
        path: list.path().to_path_buf(),
        source,
    })?;
    Ok(list.into_temp_path())
}

fn run_rar(
    tool: &Path,
    base: &Path,
    archive_path: &Path,
    list_file: &Path,
    cancel: &CancellationToken,
) -> Result<()> {
    // A file rather than a pipe: nothing drains a pipe while the loop below polls, and a
    // full one would stall the tool forever.
    let mut stderr_file = tempfile::tempfile().map_err(|source| ArchiveError::RarLaunch {
        tool: tool.to_path_buf(),
        source,
    })?;
    let stderr_handle = stderr_file
        .try_clone()
        .map_err(|source| ArchiveError::RarLaunch {
            tool: tool.to_path_buf(),
            source,
        })?;
    let mut command = Command::new(tool);
    prepare_command(&mut command);
    let mut child = command
        .args(rar_arguments(archive_path, list_file))
        .current_dir(base)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::from(stderr_handle))
        .spawn()
        .map_err(|source| ArchiveError::RarLaunch {
            tool: tool.to_path_buf(),
            source,
        })?;
    let status = loop {
        if cancel.is_cancelled() {
            let _ = child.kill();
            let _ = child.wait();
            return Err(ArchiveError::Cancelled);
        }
        match child.try_wait() {
            Ok(Some(status)) => break status,
            Ok(None) => std::thread::sleep(POLL_INTERVAL),
            Err(source) => {
                return Err(ArchiveError::RarLaunch {
                    tool: tool.to_path_buf(),
                    source,
                });
            }
        }
    };
    if status.success() {
        return Ok(());
    }
    let mut stderr = String::new();
    let _ = stderr_file.seek(SeekFrom::Start(0));
    let _ = stderr_file.read_to_string(&mut stderr);
    Err(ArchiveError::RarFailed {
        code: status.code(),
        stderr: stderr.trim().to_string(),
    })
}
