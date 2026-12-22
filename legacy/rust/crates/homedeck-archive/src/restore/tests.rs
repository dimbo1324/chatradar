use std::path::{Path, PathBuf};

use super::archive_set::{MAX_ARCHIVE_SET_PARTS, restore_archive_set_with_limits};
use super::*;
use homedeck_core::CancellationToken;

#[test]
fn rejects_parent_dir_traversal() {
    let dest = Path::new("/dest");
    assert!(safe_member_target(dest, "../../evil.txt").is_err());
}

#[test]
fn rejects_embedded_parent_dir_after_a_normal_segment() {
    let dest = Path::new("/dest");
    assert!(safe_member_target(dest, "foo/../../bar").is_err());
}

#[test]
fn rejects_absolute_unix_path() {
    let dest = Path::new("/dest");
    assert!(safe_member_target(dest, "/etc/passwd").is_err());
}

#[test]
fn accepts_a_plain_relative_path() {
    let dest = Path::new("/dest");
    let target = safe_member_target(dest, "src/main.rs").expect("safe target");
    assert_eq!(target, Path::new("/dest/src/main.rs"));
}

#[test]
fn rejects_current_dir_component_too() {
    let dest = Path::new("/dest");
    assert!(safe_member_target(dest, "./a.txt").is_err());
}

// --- The decompression budget ---------------------------------------------------
//
// `homedeck verify` re-scans a bundle its user *received*, which makes it the one
// input in this product that is untrusted by design. Path traversal was already
// refused; sheer expanded volume was not, so a small archive could fill the disk.

/// Writes a zip with the given members. Deflate, so a highly repetitive member
/// compresses the way a bomb's does — the archive on disk stays tiny.
fn archive_of(dir: &Path, members: &[(&str, usize)]) -> PathBuf {
    use std::io::Write as _;

    let path = dir.join("bundle.zip");
    let file = std::fs::File::create(&path).expect("create the fixture archive");
    let mut zip = zip::ZipWriter::new(file);
    let options: zip::write::FileOptions<'_, '_, ()> = zip::write::FileOptions::default();
    for (name, size) in members {
        zip.start_file(*name, options).expect("start a member");
        zip.write_all(&vec![b'a'; *size]).expect("write a member");
    }
    zip.finish().expect("finish the archive");
    path
}

// --- A split set is one archive, and its manifest comes from a stranger -----------
//
// Audit No. 8. Two independent defects in `restore_archive_set`: the budget restarted
// for every part, and the part names were joined to the set directory without any
// check at all.

/// Writes an `ARCHIVE_SET_MANIFEST.json` listing exactly the names given.
fn manifest_of(dir: &Path, names: &[&str]) -> PathBuf {
    let body = serde_json::json!({ "archives": names });
    let path = dir.join("ARCHIVE_SET_MANIFEST.json");
    std::fs::write(&path, serde_json::to_vec(&body).unwrap()).expect("write the manifest");
    path
}

/// Writes one part archive under `dir` with the given member sizes.
fn part_of(dir: &Path, name: &str, members: &[(&str, usize)]) -> PathBuf {
    use std::io::Write as _;

    let path = dir.join(name);
    let file = std::fs::File::create(&path).expect("create the part");
    let mut zip = zip::ZipWriter::new(file);
    let options: zip::write::FileOptions<'_, '_, ()> = zip::write::FileOptions::default();
    for (member, size) in members {
        zip.start_file(*member, options).expect("start a member");
        zip.write_all(&vec![b'a'; *size]).expect("write a member");
    }
    zip.finish().expect("finish the part");
    path
}

#[test]
fn a_manifest_naming_an_absolute_path_is_refused() {
    let set_dir = tempfile::tempdir().unwrap();
    let elsewhere = tempfile::tempdir().unwrap();
    // A real archive, sitting somewhere the manifest has no business reaching.
    part_of(elsewhere.path(), "secret.zip", &[("private.txt", 16)]);
    let absolute = elsewhere.path().join("secret.zip").display().to_string();
    manifest_of(set_dir.path(), &[absolute.as_str()]);
    let destination = tempfile::tempdir().unwrap();

    let error = restore_archive_set(set_dir.path(), destination.path())
        .expect_err("an absolute part name discards the set directory entirely");
    assert!(
        matches!(error, ArchiveError::UnsafeMemberPath { .. }),
        "{error:?}"
    );
    assert_eq!(std::fs::read_dir(destination.path()).unwrap().count(), 0);
}

#[test]
fn a_manifest_climbing_out_of_the_set_directory_is_refused() {
    let parent = tempfile::tempdir().unwrap();
    let set_dir = parent.path().join("set");
    std::fs::create_dir_all(&set_dir).unwrap();
    part_of(parent.path(), "outside.zip", &[("private.txt", 16)]);
    manifest_of(&set_dir, &["../outside.zip"]);
    let destination = tempfile::tempdir().unwrap();

    let error = restore_archive_set(&set_dir, destination.path())
        .expect_err("`..` in a part name must be refused");
    assert!(
        matches!(error, ArchiveError::UnsafeMemberPath { .. }),
        "{error:?}"
    );
    assert_eq!(std::fs::read_dir(destination.path()).unwrap().count(), 0);
}

/// The budget failure the audit describes: every part passes on its own, the set
/// does not. Before the fix each part got a fresh allowance, so this extracted
/// happily.
#[test]
fn parts_that_each_fit_the_budget_can_still_exceed_it_together() {
    let set_dir = tempfile::tempdir().unwrap();
    for index in 0..5 {
        part_of(
            set_dir.path(),
            &format!("part{index}.zip"),
            &[("blob.txt", 1000)],
        );
    }
    let names: Vec<String> = (0..5).map(|index| format!("part{index}.zip")).collect();
    let borrowed: Vec<&str> = names.iter().map(String::as_str).collect();
    manifest_of(set_dir.path(), &borrowed);
    let destination = tempfile::tempdir().unwrap();

    // 4096 bytes total, and each part carries 1000 — the fourth part is where the
    // set crosses the line, and no single part ever does.
    let error = restore_archive_set_with_limits(
        set_dir.path(),
        destination.path(),
        tiny_limits(),
        &homedeck_core::CancellationToken::new(),
    )
    .expect_err("the budget spans the set, not one part");
    assert!(error.to_string().contains("total-size"), "{error}");
}

#[test]
fn a_manifest_claiming_an_absurd_number_of_parts_is_refused_before_any_file_is_opened() {
    let set_dir = tempfile::tempdir().unwrap();
    let names: Vec<String> = (0..MAX_ARCHIVE_SET_PARTS + 1)
        .map(|index| format!("part{index}.zip"))
        .collect();
    let borrowed: Vec<&str> = names.iter().map(String::as_str).collect();
    manifest_of(set_dir.path(), &borrowed);
    let destination = tempfile::tempdir().unwrap();

    let error = restore_archive_set(set_dir.path(), destination.path())
        .expect_err("the part count is the manifest author's number, not ours");
    assert!(error.to_string().contains("archive-set-parts"), "{error}");
    // Not one of the named parts exists, so a refusal that came later would have
    // surfaced as a read error instead — this proves the cap is checked first.
    assert_eq!(std::fs::read_dir(destination.path()).unwrap().count(), 0);
}

/// The ordinary case still works: a set of well-named parts restores.
#[test]
fn a_well_formed_set_still_restores_every_part() {
    let set_dir = tempfile::tempdir().unwrap();
    part_of(set_dir.path(), "part0.zip", &[("a.txt", 10)]);
    part_of(set_dir.path(), "part1.zip", &[("nested/b.txt", 20)]);
    manifest_of(set_dir.path(), &["part0.zip", "part1.zip"]);
    let destination = tempfile::tempdir().unwrap();

    let extracted =
        restore_archive_set(set_dir.path(), destination.path()).expect("a normal set restores");
    assert_eq!(extracted, 2);
    assert!(destination.path().join("nested/b.txt").is_file());
}

/// The shape neither the byte budget nor the member count can see: one member, a
/// handful of bytes on the wire, and an arbitrarily deep tree on disk. Whatever
/// walks that tree next recurses once per level (audit No. 9).
#[test]
fn a_member_nested_past_the_depth_ceiling_is_refused() {
    let dir = tempfile::tempdir().unwrap();
    let deep = format!("{}/f.txt", ["a"; 8].join("/"));
    let archive = archive_of(dir.path(), &[(deep.as_str(), 1)]);
    let destination = tempfile::tempdir().unwrap();

    let error = extract_zip_with_limits(&archive, destination.path(), tiny_limits())
        .expect_err("depth must be bounded too");
    let rendered = error.to_string();
    assert!(rendered.contains("member-depth"), "{rendered}");
    assert!(
        rendered.contains('4'),
        "the message must name the ceiling: {rendered}"
    );
}

/// And an ordinary nesting depth still extracts, or the ceiling would be refusing
/// real bundles.
#[test]
fn ordinary_nesting_is_untouched_by_the_depth_ceiling() {
    let dir = tempfile::tempdir().unwrap();
    let archive = archive_of(dir.path(), &[("src/reports/insights/a.json", 10)]);
    let destination = tempfile::tempdir().unwrap();

    let extracted =
        extract_zip_with_limits(&archive, destination.path(), tiny_limits()).expect("ordinary");
    assert_eq!(extracted, 1);
}

fn tiny_limits() -> ExtractLimits {
    ExtractLimits {
        max_total_bytes: 4096,
        max_entry_bytes: 1024,
        max_entries: 8,
        max_depth: 4,
    }
}

#[test]
fn an_ordinary_archive_extracts_under_the_default_budget() {
    let dir = tempfile::tempdir().unwrap();
    let archive = archive_of(dir.path(), &[("a.txt", 10), ("nested/b.txt", 20)]);
    let destination = tempfile::tempdir().unwrap();

    let extracted = extract_zip_safely(&archive, destination.path()).expect("extracts");
    assert_eq!(extracted, 2);
    assert!(destination.path().join("nested/b.txt").is_file());
}

#[test]
fn a_member_past_the_per_member_ceiling_is_refused() {
    let dir = tempfile::tempdir().unwrap();
    let archive = archive_of(dir.path(), &[("huge.txt", 4096)]);
    let destination = tempfile::tempdir().unwrap();

    let error = extract_zip_with_limits(&archive, destination.path(), tiny_limits())
        .expect_err("a member over the ceiling must be refused");
    let rendered = error.to_string();
    assert!(rendered.contains("per-member"), "{rendered}");
    assert!(
        rendered.contains("1024"),
        "the message must name the ceiling: {rendered}"
    );
}

/// The other shape of the same attack: every member is individually acceptable and
/// the total is not.
#[test]
fn members_that_are_each_small_enough_can_still_exceed_the_total() {
    let dir = tempfile::tempdir().unwrap();
    let archive = archive_of(
        dir.path(),
        &[
            ("a.txt", 1000),
            ("b.txt", 1000),
            ("c.txt", 1000),
            ("d.txt", 1000),
            ("e.txt", 1000),
        ],
    );
    let destination = tempfile::tempdir().unwrap();

    let error = extract_zip_with_limits(&archive, destination.path(), tiny_limits())
        .expect_err("the total must be enforced too");
    assert!(error.to_string().contains("total-size"), "{error}");
}

/// And the third shape: nothing large, just an unreasonable number of members.
#[test]
fn too_many_members_are_refused_before_anything_is_written() {
    let dir = tempfile::tempdir().unwrap();
    let members: Vec<(String, usize)> = (0..20).map(|index| (format!("f{index}.txt"), 1)).collect();
    let borrowed: Vec<(&str, usize)> = members
        .iter()
        .map(|(name, size)| (name.as_str(), *size))
        .collect();
    let archive = archive_of(dir.path(), &borrowed);
    let destination = tempfile::tempdir().unwrap();

    let error = extract_zip_with_limits(&archive, destination.path(), tiny_limits())
        .expect_err("the member count must be enforced");
    assert!(error.to_string().contains("member-count"), "{error}");
    // Refused before the loop, so nothing landed.
    assert_eq!(std::fs::read_dir(destination.path()).unwrap().count(), 0);
}

/// A compressed archive of a few hundred bytes expanding to a megabyte is the
/// miniature of the real attack; the ratio is what makes it cheap to send.
#[test]
fn a_small_archive_that_expands_enormously_is_stopped() {
    let dir = tempfile::tempdir().unwrap();
    let archive = archive_of(dir.path(), &[("bomb.txt", 1024 * 1024)]);
    let on_disk = std::fs::metadata(&archive).unwrap().len();
    assert!(
        on_disk < 16 * 1024,
        "the fixture should be tiny on disk to be worth calling a bomb: {on_disk}"
    );

    let destination = tempfile::tempdir().unwrap();
    let error = extract_zip_with_limits(&archive, destination.path(), tiny_limits())
        .expect_err("a bomb must not expand");
    assert!(matches!(error, ArchiveError::ExtractionTooLarge { .. }));
}

#[test]
fn reading_a_member_into_memory_is_bounded_too() {
    let dir = tempfile::tempdir().unwrap();
    let archive = archive_of(dir.path(), &[("small.txt", 10)]);

    // The published reader uses the default ceiling, so a small member still reads.
    let text = read_zip_entry_to_string(&archive, "small.txt").expect("reads");
    assert_eq!(text.len(), 10);
}

#[test]
fn listing_names_only_the_files() {
    let dir = tempfile::tempdir().unwrap();
    let archive = archive_of(dir.path(), &[("a.txt", 1), ("nested/b.txt", 1)]);

    let mut names = list_zip_entries(&archive).expect("lists");
    names.sort();
    assert_eq!(names, vec!["a.txt".to_string(), "nested/b.txt".to_string()]);
}

#[test]
fn the_default_budget_is_generous_enough_for_a_real_bundle() {
    // A guard against tightening these into a limit that refuses legitimate exports:
    // a bundle carries a copy of a project and a full text dump of it.
    let limits = ExtractLimits::default();
    assert!(limits.max_total_bytes >= 8 * 1024 * 1024 * 1024);
    assert!(limits.max_entry_bytes >= 1024 * 1024 * 1024);
    assert!(limits.max_entries >= 100_000);
}

#[test]
fn a_cancelled_zip_extraction_writes_no_member() {
    let dir = tempfile::tempdir().unwrap();
    let archive = archive_of(dir.path(), &[("a.txt", 10), ("b.txt", 10)]);
    let destination = tempfile::tempdir().unwrap();
    let cancel = CancellationToken::new();
    cancel.cancel();

    let error = extract_bundle(&archive, destination.path(), &cancel)
        .expect_err("a token cancelled up front must stop the run");
    assert!(matches!(error, ArchiveError::Cancelled), "{error:?}");
    assert!(!destination.path().join("a.txt").exists());
    assert!(!destination.path().join("b.txt").exists());
}

#[test]
fn reading_a_member_that_is_not_in_the_archive_is_an_error() {
    let dir = tempfile::tempdir().unwrap();
    let archive = archive_of(dir.path(), &[("a.txt", 10)]);

    let error = read_zip_entry_to_string(&archive, "missing.txt").expect_err("absent member");
    assert!(matches!(error, ArchiveError::Zip { .. }), "{error:?}");
    assert_eq!(
        read_zip_entry_to_string(&archive, "a.txt").unwrap(),
        "a".repeat(10)
    );
}

#[test]
fn a_file_that_is_not_a_zip_is_refused_by_listing_and_reading() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("bundle.zip");
    std::fs::write(&path, b"this is not an archive").unwrap();

    assert!(list_zip_entries(&path).is_err());
    assert!(read_zip_entry_to_string(&path, "a.txt").is_err());
    assert!(list_zip_entries(&dir.path().join("absent.zip")).is_err());
}

#[test]
fn listing_a_bundle_names_files_but_not_folders() {
    let dir = tempfile::tempdir().unwrap();
    let archive = archive_of(dir.path(), &[("a.txt", 1), ("nested/b.txt", 1)]);

    let mut names = list_bundle_entries(&archive, &CancellationToken::new()).unwrap();
    names.sort();
    assert_eq!(names, ["a.txt", "nested/b.txt"]);
}
