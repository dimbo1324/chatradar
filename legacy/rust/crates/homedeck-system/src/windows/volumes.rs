//! Drive letters with their size and file system. Network drives are left out: asking
//! one for its free space goes over the network and can hang while it is unreachable.
#![allow(unsafe_code)]

use windows_sys::Win32::Foundation::FALSE;
use windows_sys::Win32::Storage::FileSystem::{
    GetDiskFreeSpaceExW, GetDriveTypeW, GetLogicalDriveStringsW, GetVolumeInformationW,
};
use windows_sys::Win32::System::WindowsProgramming::{
    DRIVE_NO_ROOT_DIR, DRIVE_REMOTE, DRIVE_UNKNOWN,
};

use super::handle::{last_error_code, os_error, utf16_until_nul, wide};
use crate::model::{SystemError, VolumeInfo};

/// `MAX_PATH + 1`, the documented limit of a file system name.
const FILE_SYSTEM_NAME_CAPACITY: usize = 261;

fn drive_roots() -> Result<Vec<String>, SystemError> {
    let failed = || SystemError::Os {
        call: "GetLogicalDriveStringsW",
        source: os_error(last_error_code()),
    };
    // SAFETY: a null buffer of length zero asks only for the required length.
    let needed = unsafe { GetLogicalDriveStringsW(0, std::ptr::null_mut()) };
    if needed == 0 {
        return Err(failed());
    }
    let mut buffer = vec![0u16; needed as usize];
    // SAFETY: `buffer` holds `needed` writable UTF-16 units.
    let written = unsafe { GetLogicalDriveStringsW(needed, buffer.as_mut_ptr()) };
    if written == 0 {
        return Err(failed());
    }
    // A drive added between the two calls makes the result the new required length.
    let Some(filled) = buffer.get(..written as usize) else {
        return Err(SystemError::BufferRace {
            call: "GetLogicalDriveStringsW",
            attempts: 1,
        });
    };
    Ok(split_strings(filled))
}

/// The NUL-separated strings of a `REG_MULTI_SZ`-shaped buffer.
fn split_strings(units: &[u16]) -> Vec<String> {
    units
        .split(|&unit| unit == 0)
        .filter(|part| !part.is_empty())
        .map(String::from_utf16_lossy)
        .collect()
}

/// `None` for a drive that has no volume to report, such as an empty optical drive.
fn describe(root: &str) -> Option<VolumeInfo> {
    let path = wide(root);
    // SAFETY: `path` is a NUL-terminated UTF-16 string.
    let kind = unsafe { GetDriveTypeW(path.as_ptr()) };
    if matches!(kind, DRIVE_UNKNOWN | DRIVE_NO_ROOT_DIR | DRIVE_REMOTE) {
        return None;
    }
    let mut available = 0u64;
    let mut total = 0u64;
    // SAFETY: `path` is NUL-terminated, the two out pointers are valid, and the third
    // may be null.
    let sized = unsafe {
        GetDiskFreeSpaceExW(
            path.as_ptr(),
            &mut available,
            &mut total,
            std::ptr::null_mut(),
        )
    } != FALSE;
    if !sized {
        return None;
    }
    let mut name = [0u16; FILE_SYSTEM_NAME_CAPACITY];
    // SAFETY: `path` is NUL-terminated, `name` holds the length passed, and every other
    // out pointer is null with a zero length where one applies.
    let named = unsafe {
        GetVolumeInformationW(
            path.as_ptr(),
            std::ptr::null_mut(),
            0,
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            std::ptr::null_mut(),
            name.as_mut_ptr(),
            FILE_SYSTEM_NAME_CAPACITY as u32,
        )
    } != FALSE;
    Some(VolumeInfo {
        mount_point: root.to_owned(),
        total_bytes: total,
        available_bytes: available,
        file_system: named
            .then(|| utf16_until_nul(&name))
            .filter(|name| !name.is_empty()),
    })
}

pub(crate) fn volumes() -> Result<Vec<VolumeInfo>, SystemError> {
    Ok(drive_roots()?
        .iter()
        .filter_map(|root| describe(root))
        .collect())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn drive_strings_split_on_nul() {
        let units: Vec<u16> = "C:\\\0D:\\\0\0".encode_utf16().collect();
        assert_eq!(split_strings(&units), ["C:\\", "D:\\"]);
        assert!(split_strings(&[0]).is_empty());
    }
}
