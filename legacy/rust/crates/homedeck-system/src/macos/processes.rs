//! `proc_listallpids` for the pid list; per process `proc_pidinfo` for BSD and task
//! information, `proc_pidpath` and `proc_pid_rusage`.
#![allow(unsafe_code)]

use std::ffi::{CStr, c_int, c_void};
use std::sync::OnceLock;

use libc::{
    PROC_PIDPATHINFO_MAXSIZE, PROC_PIDTASKINFO, PROC_PIDTBSDINFO, RUSAGE_INFO_V2, SZOMB,
    proc_bsdinfo, proc_listallpids, proc_pid_rusage, proc_pidinfo, proc_pidpath, proc_taskinfo,
    rusage_info_t, rusage_info_v2,
};

use super::{byte_len, c_chars_to_string, c_size};
use crate::model::{ProcessInfo, SystemError};
use crate::protection::{Owner, RawProcess};

/// Room for processes started between the size query and the fetch.
const PID_SLACK: usize = 64;
const MICROS_PER_MILLI: u64 = 1_000;
const MILLIS_PER_SEC: u64 = 1_000;
const NANOS_PER_MILLI: u128 = 1_000_000;

/// `proc_pidinfo` for a fixed-size flavor: `Some` only when the kernel filled the whole
/// structure, which is how it reports success.
fn pid_info<T: Copy>(pid: c_int, flavor: c_int, mut value: T) -> Option<T> {
    // SAFETY: `value` is a plain-old-data libc structure of exactly `c_size::<T>()`
    // writable bytes, and `flavor` is the libproc flavor whose output is that structure.
    let written = unsafe {
        proc_pidinfo(
            pid,
            flavor,
            0,
            (&raw mut value).cast::<c_void>(),
            c_size::<T>(),
        )
    };
    (written == c_size::<T>()).then_some(value)
}

pub(super) fn bsd_info(pid: c_int) -> Option<proc_bsdinfo> {
    // SAFETY: proc_bsdinfo consists solely of integers and integer arrays, for which
    // all-zero bytes are a valid value.
    let empty: proc_bsdinfo = unsafe { std::mem::zeroed() };
    pid_info(pid, PROC_PIDTBSDINFO, empty)
}

fn task_info(pid: c_int) -> Option<proc_taskinfo> {
    // SAFETY: proc_taskinfo consists solely of integers, for which all-zero bytes are a
    // valid value.
    let empty: proc_taskinfo = unsafe { std::mem::zeroed() };
    pid_info(pid, PROC_PIDTASKINFO, empty)
}

fn disk_usage(pid: c_int) -> Option<(u64, u64)> {
    // SAFETY: rusage_info_v2 consists solely of integers and a byte array, for which
    // all-zero bytes are a valid value.
    let mut usage: rusage_info_v2 = unsafe { std::mem::zeroed() };
    // SAFETY: the buffer is a `rusage_info_v2`, the structure `RUSAGE_INFO_V2` writes.
    // The parameter's declared type is a pointer to the opaque `rusage_info_t`.
    let status = unsafe {
        proc_pid_rusage(
            pid,
            RUSAGE_INFO_V2,
            (&raw mut usage).cast::<rusage_info_t>(),
        )
    };
    (status == 0).then_some((usage.ri_diskio_bytesread, usage.ri_diskio_byteswritten))
}

/// Unix epoch milliseconds.
pub(super) fn started_at_ms(info: &proc_bsdinfo) -> Option<u64> {
    info.pbi_start_tvsec
        .checked_mul(MILLIS_PER_SEC)?
        .checked_add(info.pbi_start_tvusec / MICROS_PER_MILLI)
}

pub(super) fn is_zombie(info: &proc_bsdinfo) -> bool {
    info.pbi_status == SZOMB
}

/// The ratio that turns Mach absolute time units into nanoseconds.
#[allow(
    deprecated,
    reason = "libc points to the mach2 crate, a dependency not worth one call"
)]
fn timebase() -> Option<(u32, u32)> {
    static TIMEBASE: OnceLock<Option<(u32, u32)>> = OnceLock::new();
    *TIMEBASE.get_or_init(|| {
        let mut info = libc::mach_timebase_info { numer: 0, denom: 0 };
        // SAFETY: `info` is a valid, writable mach_timebase_info.
        let status = unsafe { libc::mach_timebase_info(&mut info) };
        (status == 0 && info.denom != 0).then_some((info.numer, info.denom))
    })
}

fn cpu_time_ms(task: &proc_taskinfo) -> Option<u64> {
    let (numer, denom) = timebase()?;
    let units = u128::from(task.pti_total_user) + u128::from(task.pti_total_system);
    let nanos = units.checked_mul(u128::from(numer))? / u128::from(denom);
    u64::try_from(nanos / NANOS_PER_MILLI).ok()
}

fn all_pids() -> Result<Vec<c_int>, SystemError> {
    let failed = || SystemError::Os {
        call: "proc_listallpids",
        source: std::io::Error::last_os_error(),
    };
    // SAFETY: a null buffer with zero size asks only for the current process count.
    let count = unsafe { proc_listallpids(std::ptr::null_mut(), 0) };
    let count = usize::try_from(count).map_err(|_| failed())?;
    let mut pids: Vec<c_int> = vec![0; count + PID_SLACK];
    // SAFETY: `pids` holds `byte_len(&pids)` writable bytes of `c_int`s.
    let filled = unsafe { proc_listallpids(pids.as_mut_ptr().cast(), byte_len(&pids)) };
    let filled = usize::try_from(filled).map_err(|_| failed())?;
    pids.truncate(filled.min(pids.len()));
    Ok(pids)
}

pub(super) fn listed_pids() -> Result<Vec<(c_int, u32)>, SystemError> {
    Ok(all_pids()?
        .into_iter()
        .filter_map(|pid| Some((pid, u32::try_from(pid).ok()?)))
        .collect())
}

fn exe_path(pid: c_int) -> Option<String> {
    let mut buffer = vec![0u8; PROC_PIDPATHINFO_MAXSIZE as usize];
    let capacity = u32::try_from(buffer.len()).unwrap_or(u32::MAX);
    // SAFETY: `buffer` holds `capacity` writable bytes; on success the call writes a
    // NUL-terminated path into it.
    let written = unsafe { proc_pidpath(pid, buffer.as_mut_ptr().cast(), capacity) };
    if written <= 0 {
        return None;
    }
    CStr::from_bytes_until_nul(&buffer)
        .ok()
        .map(|path| path.to_string_lossy().into_owned())
}

fn name_of(bsd: Option<&proc_bsdinfo>, path: Option<&str>) -> String {
    bsd.map(|info| {
        let long = c_chars_to_string(&info.pbi_name);
        if long.is_empty() {
            c_chars_to_string(&info.pbi_comm)
        } else {
            long
        }
    })
    .filter(|name| !name.is_empty())
    .or_else(|| path?.rsplit('/').next().map(str::to_owned))
    .unwrap_or_default()
}

pub(crate) fn processes() -> Result<Vec<RawProcess>, SystemError> {
    // SAFETY: takes no arguments and cannot fail.
    let uid = unsafe { libc::geteuid() };
    let mut processes = Vec::new();
    for (pid, pid_u32) in listed_pids()? {
        let bsd = bsd_info(pid);
        let task = task_info(pid);
        let path = exe_path(pid);
        if bsd.is_none() && task.is_none() && path.is_none() && pid != 0 {
            // Exited between the listing and the query, or belongs to someone who
            // reveals nothing about it.
            continue;
        }
        let owner = match &bsd {
            Some(info) => {
                let mine = [info.pbi_uid, info.pbi_ruid, info.pbi_svuid]
                    .iter()
                    .all(|&id| id == uid);
                if mine { Owner::Current } else { Owner::Other }
            }
            None => Owner::Unknown,
        };
        let disk = disk_usage(pid);
        let info = ProcessInfo {
            pid: pid_u32,
            parent_pid: bsd.map(|info| info.pbi_ppid).filter(|&ppid| ppid != 0),
            name: name_of(bsd.as_ref(), path.as_deref()),
            exe_path: path,
            memory_bytes: task.map(|info| info.pti_resident_size),
            threads: task.and_then(|info| u32::try_from(info.pti_threadnum).ok()),
            started_at_ms: bsd.as_ref().and_then(started_at_ms),
            cpu_time_ms: task.as_ref().and_then(cpu_time_ms),
            disk_read_bytes: disk.map(|(read, _)| read),
            disk_written_bytes: disk.map(|(_, written)| written),
            protection: None,
        };
        processes.push(RawProcess {
            info,
            owner,
            os_critical: false,
        });
    }
    Ok(processes)
}
