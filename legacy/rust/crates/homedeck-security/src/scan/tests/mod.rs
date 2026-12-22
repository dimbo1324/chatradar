//! Tests for [`super`], the heuristic scanner, grouped by topic. Shared fixtures live here.

mod ambiguous_input;
mod cache;
mod detection;
mod options;

use super::*;
use std::fs;
use std::io::Write;

fn write_file(dir: &Path, relative: &str, content: &str) -> PathBuf {
    let full = dir.join(relative);
    if let Some(parent) = full.parent() {
        fs::create_dir_all(parent).unwrap();
    }
    let mut file = fs::File::create(&full).unwrap();
    file.write_all(content.as_bytes()).unwrap();
    PathBuf::from(relative)
}

fn no_cancel() -> CancellationToken {
    CancellationToken::new()
}

/// A cache that lives in this test, so the scanner's side of the contract can be
/// exercised without a database.
#[derive(Default)]
struct MemoryCache {
    entries: std::sync::Mutex<std::collections::HashMap<String, Vec<crate::cache::CachedFinding>>>,
    lookups: std::sync::atomic::AtomicUsize,
    stores: std::sync::atomic::AtomicUsize,
}

impl MemoryCache {
    fn lookups(&self) -> usize {
        self.lookups.load(std::sync::atomic::Ordering::SeqCst)
    }

    fn stores(&self) -> usize {
        self.stores.load(std::sync::atomic::Ordering::SeqCst)
    }
}

impl crate::cache::FileScanCache for MemoryCache {
    fn lookup(&self, key: &str) -> Option<Vec<crate::cache::CachedFinding>> {
        self.lookups
            .fetch_add(1, std::sync::atomic::Ordering::SeqCst);
        self.entries.lock().unwrap().get(key).cloned()
    }

    fn store(&self, key: &str, findings: &[crate::cache::CachedFinding]) {
        self.stores
            .fetch_add(1, std::sync::atomic::Ordering::SeqCst);
        self.entries
            .lock()
            .unwrap()
            .insert(key.to_string(), findings.to_vec());
    }
}

/// A project wide enough that rayon really splits it, with findings of several
/// severities spread across files whose names collide when lowercased.
fn many_files(dir: &Path) -> Vec<PathBuf> {
    let mut files = vec![write_file(dir, ".env", "API_KEY=abcdef0123456789\n")];
    for index in 0..40 {
        files.push(write_file(
            dir,
            &format!("src/mod{index}.py"),
            "import os\npassword = \"hunter2hunter2hunter2\"\neval(user_input)\nprint(1)\n",
        ));
    }
    // Two paths differing only in case: their sort keys tie, so only insertion order
    // decides, which is exactly what the parallel collection must preserve.
    files.push(write_file(
        dir,
        "src/Alpha.txt",
        "token = \"abcdefghijklmnop\"\n",
    ));
    files.push(write_file(
        dir,
        "src/other.txt",
        "token = \"abcdefghijklmnop\"\n",
    ));
    files
}

fn scan_with(dir: &Path, files: &[PathBuf], options: &ScanOptions<'_>) -> ScanResult {
    scan_project_with_options(dir, files, None, &no_cancel(), options).unwrap()
}

/// A token shaped like GitHub's but with a checksum that cannot recompute — the shape a
/// documentation sample takes.
const PLACEHOLDER_TOKEN: &str = "ghp_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx";

/// A token built the way the recipe says one is built, so a *valid* checksum can be
/// tested rather than only an invalid one.
fn token_with_a_valid_checksum() -> String {
    use crate::patterns::checksum::{ENTROPY_LEN, base62_checksum, crc32};
    let entropy: String = "abcdefghij0123456789ABCDEFGHIJ".to_string();
    assert_eq!(entropy.len(), ENTROPY_LEN);
    format!(
        "ghp_{entropy}{}",
        base62_checksum(crc32(entropy.as_bytes()))
    )
}
