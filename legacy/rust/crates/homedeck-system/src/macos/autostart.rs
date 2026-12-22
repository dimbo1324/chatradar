//! The launch agents and daemons, and switching an agent of the current user.
#![allow(unsafe_code)]

use std::path::PathBuf;

use crate::autostart::launchd::{list, standard_directories};
use crate::autostart::launchd_toggle::{self, SystemLaunchctl};
use crate::autostart::{AutostartEntry, AutostartError};
use crate::model::SystemError;

fn uid() -> u32 {
    // SAFETY: takes no arguments and cannot fail.
    unsafe { libc::getuid() }
}

pub(crate) fn autostart() -> Result<Vec<AutostartEntry>, SystemError> {
    let home = std::env::var_os("HOME").map(PathBuf::from);
    let overrides = launchd_toggle::overrides(&SystemLaunchctl, uid());
    list(&standard_directories(home.as_deref()), &overrides)
}

pub(crate) fn set_autostart_enabled(
    entry: &AutostartEntry,
    enabled: bool,
) -> Result<(), AutostartError> {
    launchd_toggle::set_enabled(&SystemLaunchctl, uid(), entry, enabled)
}
