use std::ffi::OsString;
use std::path::{Path, PathBuf};

use super::*;

fn fake_tool(dir: &Path) -> PathBuf {
    let path = dir.join(EXECUTABLE_NAMES[0]);
    std::fs::write(&path, b"").unwrap();
    path
}

#[test]
fn an_explicit_override_wins_over_path() {
    let explicit = tempfile::tempdir().unwrap();
    let on_path = tempfile::tempdir().unwrap();
    let tool = fake_tool(explicit.path());
    fake_tool(on_path.path());
    let found = locate_rar_tool(
        Some(tool.clone().into_os_string()),
        Some(on_path.path().as_os_str().to_os_string()),
        &[],
    );
    assert_eq!(found, Some(tool));
}

#[test]
fn an_override_that_does_not_exist_finds_nothing() {
    let on_path = tempfile::tempdir().unwrap();
    fake_tool(on_path.path());
    let found = locate_rar_tool(
        Some(OsString::from("definitely/not/here/rar")),
        Some(on_path.path().as_os_str().to_os_string()),
        &[],
    );
    assert_eq!(
        found, None,
        "a wrong override must not silently use another tool"
    );
}

#[test]
fn path_is_searched_before_install_locations() {
    let on_path = tempfile::tempdir().unwrap();
    let installed = tempfile::tempdir().unwrap();
    let expected = fake_tool(on_path.path());
    fake_tool(installed.path());
    let found = locate_rar_tool(
        None,
        Some(std::env::join_paths([on_path.path()]).unwrap()),
        &[installed.path().to_path_buf()],
    );
    assert_eq!(found, Some(expected));
}

#[test]
fn install_locations_are_the_fallback() {
    let installed = tempfile::tempdir().unwrap();
    let expected = fake_tool(installed.path());
    assert_eq!(
        locate_rar_tool(None, None, &[installed.path().to_path_buf()]),
        Some(expected)
    );
}

#[test]
fn nothing_installed_is_none() {
    let empty = tempfile::tempdir().unwrap();
    assert_eq!(
        locate_rar_tool(None, Some(empty.path().as_os_str().to_os_string()), &[]),
        None
    );
}

#[test]
fn members_are_grouped_by_the_root_their_names_are_relative_to() {
    let a = PathBuf::from("/x/stage");
    let b = PathBuf::from("/y/other");
    let members = vec![
        (a.join("p/one.txt"), PathBuf::from("p/one.txt")),
        (b.join("two.txt"), PathBuf::from("two.txt")),
        (a.join("three.txt"), PathBuf::from("three.txt")),
    ];
    let groups = group_by_base(&members);
    assert_eq!(groups.len(), 2);
    assert_eq!(groups[0].0, a);
    assert_eq!(
        groups[0].1,
        vec![PathBuf::from("p/one.txt"), PathBuf::from("three.txt")]
    );
    assert_eq!(groups[1].0, b);
}

#[test]
fn arguments_end_options_before_the_archive_and_use_a_utf8_list() {
    let args = rar_arguments(Path::new("/out/a.rar"), Path::new("/out/list.lst"));
    let args: Vec<String> = args
        .iter()
        .map(|arg| arg.to_string_lossy().into_owned())
        .collect();
    assert_eq!(args[0], "a");
    assert!(args.contains(&"-scfl".to_string()));
    assert!(args.contains(&"-ma5".to_string()));
    let separator = args.iter().position(|arg| arg == "--").unwrap();
    assert_eq!(
        args[separator + 1],
        Path::new("/out/a.rar").display().to_string()
    );
    assert!(args[separator + 2].starts_with('@'));
}

#[test]
fn a_launch_failure_names_the_tool() {
    let dir = tempfile::tempdir().unwrap();
    let missing = dir.path().join("no-such-rar");
    let file = dir.path().join("a.txt");
    std::fs::write(&file, "a").unwrap();
    let error = write_rar(
        &missing,
        &dir.path().join("out.rar"),
        &[(file, PathBuf::from("a.txt"))],
        &CancellationToken::new(),
    )
    .unwrap_err();
    assert!(matches!(error, ArchiveError::RarLaunch { .. }), "{error:?}");
}

#[test]
fn a_cancelled_token_writes_nothing() {
    let dir = tempfile::tempdir().unwrap();
    let file = dir.path().join("a.txt");
    std::fs::write(&file, "a").unwrap();
    let cancel = CancellationToken::new();
    cancel.cancel();
    let archive = dir.path().join("out.rar");
    let error = write_rar(
        &dir.path().join("rar"),
        &archive,
        &[(file, PathBuf::from("a.txt"))],
        &cancel,
    )
    .unwrap_err();
    assert!(matches!(error, ArchiveError::Cancelled));
    assert!(!archive.exists());
}

#[test]
fn unicode_names_survive_a_real_rar_tool() {
    let Some(tool) = RarAvailability::detect().tool else {
        eprintln!("skipping: no RAR tool installed on this machine");
        return;
    };
    let dir = tempfile::tempdir().unwrap();
    let root = dir.path().join("src");
    std::fs::create_dir_all(root.join("вложенная")).unwrap();
    std::fs::write(root.join("вложенная").join("файл.txt"), "текст").unwrap();
    let archive = dir.path().join("out.rar");
    let written = write_rar(
        &tool,
        &archive,
        &[(
            root.join("вложенная").join("файл.txt"),
            PathBuf::from("вложенная").join("файл.txt"),
        )],
        &CancellationToken::new(),
    )
    .unwrap();
    assert_eq!(written, 1);
    let listing = std::process::Command::new(&tool)
        .args(["lb", "-scf"])
        .arg(&archive)
        .output()
        .unwrap();
    let names = String::from_utf8_lossy(&listing.stdout).replace('\\', "/");
    assert!(names.contains("вложенная/файл.txt"), "{names}");
}

#[test]
fn the_new_variable_wins_and_the_old_one_is_the_fallback() {
    let new = Some(OsString::from("new"));
    let old = Some(OsString::from("old"));
    assert_eq!(override_from(new.clone(), old.clone()), new);
    assert_eq!(override_from(None, old.clone()), old);
    assert_eq!(override_from(Some(OsString::new()), old.clone()), old);
    assert_eq!(override_from(None, None), None);
}
