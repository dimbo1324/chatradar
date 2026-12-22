use std::collections::HashMap;
use std::fs;
use std::io;
use std::path::{Path, PathBuf};
use std::sync::OnceLock;

use super::host::{effective_uid, ticks_per_second};
use super::parse::{parse_net_table, parse_socket_inode};
use super::proc_parse::{
    StatFields, owned_by, parse_boot_time, parse_io, parse_stat, parse_vm_rss,
};
use crate::join::RawSocket;
use crate::model::{ProcessInfo, Protocol, SystemError};
use crate::protection::{Owner, RawProcess};

const PROC_ROOT: &str = "/proc";
const NET_TABLES: [(&str, Protocol); 4] = [
    ("/proc/net/tcp", Protocol::Tcp),
    ("/proc/net/tcp6", Protocol::Tcp),
    ("/proc/net/udp", Protocol::Udp),
    ("/proc/net/udp6", Protocol::Udp),
];

pub(super) fn io_error(path: &Path, source: io::Error) -> SystemError {
    SystemError::Io {
        path: path.display().to_string(),
        source,
    }
}

pub(super) fn process_dir(pid: u32) -> PathBuf {
    Path::new(PROC_ROOT).join(pid.to_string())
}

/// What turns the clock ticks of `/proc` into times.
#[derive(Debug, Clone, Copy)]
pub(super) struct Clock {
    boot_time: u64,
    ticks_per_second: u64,
}

impl Clock {
    /// Read once: the kernel recomputes the boot time when the wall clock is adjusted,
    /// and a process's start time, which is half of its identity, must not move.
    pub(super) fn get() -> Option<Self> {
        static CLOCK: OnceLock<Option<Clock>> = OnceLock::new();
        *CLOCK.get_or_init(|| {
            let stat = fs::read_to_string("/proc/stat").ok()?;
            Some(Self {
                boot_time: parse_boot_time(&stat)?,
                ticks_per_second: ticks_per_second()?,
            })
        })
    }

    pub(super) fn started_at_ms(self, stat: &StatFields) -> Option<u64> {
        stat.started_at_ms(self.boot_time, self.ticks_per_second)
    }
}

pub(super) fn read_stat(directory: &Path) -> Option<StatFields> {
    parse_stat(&fs::read_to_string(directory.join("stat")).ok()?)
}

/// Every numeric entry of a `/proc` directory. Reading the directory itself must
/// succeed; an entry that vanishes mid-walk is simply skipped.
pub(super) fn numbered_dirs(root: &Path) -> io::Result<Vec<(u32, PathBuf)>> {
    Ok(fs::read_dir(root)?
        .filter_map(Result::ok)
        .filter_map(|entry| {
            let number = entry.file_name().to_str()?.parse::<u32>().ok()?;
            Some((number, entry.path()))
        })
        .collect())
}

fn pid_dirs() -> Result<Vec<(u32, PathBuf)>, SystemError> {
    let root = Path::new(PROC_ROOT);
    numbered_dirs(root).map_err(|source| io_error(root, source))
}

pub(crate) fn processes() -> Result<Vec<RawProcess>, SystemError> {
    let clock = Clock::get();
    let uid = effective_uid();
    Ok(pid_dirs()?
        .into_iter()
        .filter_map(|(pid, dir)| read_process(pid, &dir, clock, uid))
        .collect())
}

fn read_process(pid: u32, dir: &Path, clock: Option<Clock>, uid: u32) -> Option<RawProcess> {
    let stat = read_stat(dir)?;
    let status = fs::read_to_string(dir.join("status")).ok();
    let status = status.as_deref();
    // Readable only for processes the current user may trace.
    let (read, written) = fs::read_to_string(dir.join("io"))
        .map(|io| parse_io(&io))
        .unwrap_or_default();
    let exe_path = fs::read_link(dir.join("exe"))
        .ok()
        .map(|path| path.to_string_lossy().into_owned());
    let owner = match status.and_then(|status| owned_by(status, uid)) {
        Some(true) => Owner::Current,
        Some(false) => Owner::Other,
        None => Owner::Unknown,
    };
    let os_critical = stat.is_kernel_thread(pid);
    let info = ProcessInfo {
        pid,
        parent_pid: stat.parent_pid,
        exe_path,
        memory_bytes: status.and_then(parse_vm_rss),
        threads: stat.threads,
        started_at_ms: clock.and_then(|clock| clock.started_at_ms(&stat)),
        cpu_time_ms: clock.and_then(|clock| stat.cpu_time_ms(clock.ticks_per_second)),
        disk_read_bytes: read,
        disk_written_bytes: written,
        protection: None,
        name: stat.name,
    };
    Some(RawProcess {
        info,
        owner,
        os_critical,
    })
}

/// Socket inode to owning pid, from the `socket:[inode]` links under each
/// `/proc/[pid]/fd`. Directories the current user may not read are skipped, which is
/// what leaves other users' sockets without a pid rather than failing the call.
fn socket_owners() -> Result<HashMap<u64, u32>, SystemError> {
    let mut owners = HashMap::new();
    for (pid, dir) in pid_dirs()? {
        let Ok(fds) = fs::read_dir(dir.join("fd")) else {
            continue;
        };
        for fd in fds.filter_map(Result::ok) {
            let Ok(target) = fs::read_link(fd.path()) else {
                continue;
            };
            if let Some(inode) = target.to_str().and_then(parse_socket_inode) {
                owners.entry(inode).or_insert(pid);
            }
        }
    }
    Ok(owners)
}

pub(crate) fn sockets() -> Result<Vec<RawSocket>, SystemError> {
    let mut rows = Vec::new();
    for (path, protocol) in NET_TABLES {
        match fs::read_to_string(path) {
            Ok(text) => rows.extend(parse_net_table(&text, protocol)),
            Err(error) if error.kind() == io::ErrorKind::NotFound => {}
            Err(source) => return Err(io_error(Path::new(path), source)),
        }
    }
    let owners = socket_owners()?;
    Ok(rows
        .into_iter()
        .map(|(mut socket, inode)| {
            socket.pid = owners.get(&inode).copied();
            socket
        })
        .collect())
}
