//! Cancelling while a single very large file is being packed interrupts it: both
//! writers read each member through `CancellableRead`, which checks the token on every
//! `read`, so there is no window in which a lone huge member is uninterruptible. Without
//! a second member there is no between-members checkpoint, so only a mid-copy check can
//! make these runs end early. `#[ignore]`-gated per `.ai/project/12-domain-rules.md`'s
//! opt-in rule for heavy tests, run in the same weekly job as `large_file_scan`
//! (`.github/workflows/perf-smoke-weekly.yml`).

mod support;

use std::io::Write;
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

use homedeck_archive::{
    ArchiveError, ArchiveFormat, ArchiveOptions, build_final_archives, pack_files,
};
use homedeck_core::CancellationToken;

/// Large enough that `io::copy`/`push_archive_entry` runs through many internal
/// buffer-sized iterations rather than finishing in one, so the cancel has a real window
/// to land inside the copy.
const HUGE_FILE_BYTES: u64 = 64 * 1024 * 1024;
const WRITE_CHUNK_BYTES: usize = 1024 * 1024;

/// A cheap, deterministic, non-trivially-compressible fill: real large files (images,
/// archives, binaries) do not compress away to almost nothing the way repeated bytes or
/// text would, and a writer that finishes suspiciously fast would narrow the window a
/// background cancel has to land inside the copy rather than before or after it.
fn pseudo_random_chunk(bytes: usize, seed: &mut u64) -> Vec<u8> {
    let mut out = Vec::with_capacity(bytes);
    while out.len() < bytes {
        *seed = seed.wrapping_mul(6364136223846793005).wrapping_add(1);
        out.extend_from_slice(&seed.to_le_bytes());
    }
    out.truncate(bytes);
    out
}

fn write_huge_file(path: &std::path::Path) {
    let mut file = std::fs::File::create(path).unwrap();
    let mut seed = 0x9E3779B97F4A7C15u64;
    let mut written = 0u64;
    while written < HUGE_FILE_BYTES {
        let remaining = (HUGE_FILE_BYTES - written) as usize;
        let chunk = pseudo_random_chunk(remaining.min(WRITE_CHUNK_BYTES), &mut seed);
        file.write_all(&chunk).unwrap();
        written += chunk.len() as u64;
    }
}

#[test]
#[ignore = "writes a 64 MiB fixture file and packs it twice; run explicitly or in the weekly job"]
fn cancelling_mid_copy_of_the_sole_member_interrupts_it_and_leaves_no_archive() {
    for format in [ArchiveFormat::Zip, ArchiveFormat::SevenZip] {
        let source = tempfile::tempdir().unwrap();
        let huge = source.path().join("huge.bin");
        write_huge_file(&huge);

        let out = tempfile::tempdir().unwrap();
        let archive = out.path().join(format!("bundle.{}", format.extension()));
        let cancel = CancellationToken::new();

        // Requested from another thread shortly after the call starts, so it lands
        // after the loop's pre-member check has passed and, for a file this size,
        // while the copy itself is still streaming.
        let cancel_from_elsewhere = cancel.clone();
        let canceller = std::thread::spawn(move || {
            std::thread::sleep(Duration::from_millis(5));
            cancel_from_elsewhere.cancel();
        });

        let result = pack_files(
            source.path(),
            &[PathBuf::from("huge.bin")],
            &archive,
            format,
            &cancel,
        );
        canceller.join().unwrap();

        assert!(
            matches!(result, Err(ArchiveError::Cancelled)),
            "{format:?}: a cancellation requested during the sole member's copy must \
             end the run as cancelled, got {result:?}"
        );
        assert!(!archive.exists(), "{format:?}: no archive may be left");
        let staging = out
            .path()
            .join(format!("bundle.{}.partial", format.extension()));
        assert!(
            !staging.exists(),
            "{format:?}: the staging file must be removed"
        );
    }
}

/// The largest file under `dir` (non-recursive), in bytes; 0 when there is none. Sized
/// through the path rather than the directory entry, which NTFS updates only once the
/// writer closes the file.
fn largest_file_in(dir: &Path) -> u64 {
    std::fs::read_dir(dir)
        .into_iter()
        .flatten()
        .flatten()
        .filter_map(|entry| std::fs::metadata(entry.path()).ok())
        .filter(|meta| meta.is_file())
        .map(|meta| meta.len())
        .max()
        .unwrap_or(0)
}

/// Cancels once some archive under `watch_dir` has grown past 1 MiB — which only the
/// part holding the huge member can do — so the cancel lands while that member is still
/// being copied, however fast or slow the machine is.
fn cancel_when_archive_is_growing(
    watch_dir: PathBuf,
    cancel: CancellationToken,
) -> std::thread::JoinHandle<()> {
    std::thread::spawn(move || {
        let deadline = Instant::now() + Duration::from_secs(120);
        while Instant::now() < deadline && largest_file_in(&watch_dir) <= 1024 * 1024 {
            std::thread::sleep(Duration::from_millis(2));
        }
        cancel.cancel();
    })
}

fn archives_in(dir: &Path, format: ArchiveFormat) -> Vec<PathBuf> {
    std::fs::read_dir(dir)
        .into_iter()
        .flatten()
        .flatten()
        .map(|entry| entry.path())
        .filter(|path| {
            path.extension()
                .is_some_and(|ext| ext == format.extension())
        })
        .collect()
}

#[test]
#[ignore = "writes a 64 MiB fixture file and exports it four times; run explicitly or in the weekly job"]
fn cancelling_mid_copy_during_an_export_leaves_no_half_written_archive() {
    for format in [ArchiveFormat::Zip, ArchiveFormat::SevenZip] {
        for split in [false, true] {
            let temp = tempfile::tempdir().unwrap();
            let paths = support::make_paths(temp.path(), "demo");
            std::fs::create_dir_all(&paths.staging_dir).unwrap();
            support::write_file(&paths.staging_dir, "manifest.json", b"{}");
            write_huge_file(&paths.staging_dir.join("huge.bin"));

            let options = ArchiveOptions {
                include_project: true,
                part_limit_bytes: if split {
                    1024 * 1024
                } else {
                    4 * 1024 * 1024 * 1024
                },
                format,
            };
            let cancel = CancellationToken::new();
            let watch_dir = if split {
                paths.archive_set_dir.clone()
            } else {
                temp.path().to_path_buf()
            };
            let canceller = cancel_when_archive_is_growing(watch_dir, cancel.clone());
            let result = build_final_archives(&paths, &options, &cancel, &mut |_, _| {})
                .unwrap_or_else(|error| panic!("{format:?} split={split}: {error:?}"));
            canceller.join().unwrap();

            assert!(cancel.is_cancelled());
            assert!(!paths.final_zip.exists(), "{format:?} split={split}");
            for archive in &result.archives {
                let size = std::fs::metadata(archive).map(|m| m.len());
                assert!(
                    size.is_ok_and(|size| size < 1024 * 1024),
                    "{format:?} split={split}: {archive:?} holds the interrupted member"
                );
            }
            let on_disk = archives_in(&paths.archive_set_dir, format);
            assert_eq!(
                on_disk.len(),
                result.archives.len(),
                "{format:?} split={split}: an archive the result does not list is a                  half-written one"
            );
            if !split {
                assert!(result.archives.is_empty(), "{format:?}");
            }
        }
    }
}
