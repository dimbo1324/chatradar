//! Archive building, logical splitting, and restore helpers (BLUEPRINT §A.8).
//!
//! Two entry points, deliberately separate: [`build_final_archives`] is the export
//! pipeline's own multi-part, planned, reported output (a frozen contract, invariant
//! I5), and [`pack_files`] is the small one — a caller-named list of files into one
//! archive. Both honour [`ArchiveFormat`], and both default to ZIP.
//!
//! ## Scope boundary (stage S8, `docs/__arch__/ROADMAP.md`)
//!
//! This crate depends only on `homedeck-core`. It does not decide which files belong
//! in the export — that already happened upstream (`homedeck-scanner`'s planning,
//! `homedeck-security`'s safety modes, `homedeck-diff`'s selection); this crate takes
//! an already-staged directory tree (`homedeck_core::ExportPaths::staging_dir`) and
//! archives it, nothing more.
//!
//! Legacy fires two hooks around archiving: a hardcoded dashboard-refresh call and a
//! generic `pre_archive_hook` callback. Both are collapsed here into a single
//! caller-supplied `on_plan_ready` callback (see [`build_final_archives`]) — not a
//! `homedeck-archive` → `homedeck-reports` dependency, which would violate the
//! downward-only dependency rule (`.ai/project/12-domain-rules.md`).

mod build;
mod entry;
mod error;
mod format;
mod options;
mod pack;
mod plan;
mod rar;
mod report;
mod restore;
mod unix_mode;

pub use build::build_final_archives;
pub use entry::{ArchiveEntry, classify_archive_group, collect_entries};
pub use error::{ArchiveError, Result};
pub use format::ArchiveFormat;
pub use options::ArchiveOptions;
pub use pack::{PackResult, pack_files};
pub use plan::{ArchivePartPlan, ArchivePlan, plan_archive, predicted_result_for_plan};
pub use rar::{LEGACY_RAR_PATH_ENV, RAR_PATH_ENV, RarAvailability, locate_rar_tool};
pub use report::write_archive_plan_report;
pub use restore::{
    ARCHIVE_SET_MANIFEST_FILE_NAME, ExtractLimits, extract_bundle, extract_bundle_with_limits,
    extract_zip_safely, extract_zip_with_limits, list_bundle_entries, list_zip_entries,
    read_bundle_entry_to_string, read_zip_entry_to_string, restore_archive_set, safe_member_target,
};
