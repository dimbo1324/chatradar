use std::path::{Component, Path, PathBuf};

/// `std::fs::canonicalize` returns a `\\?\`-prefixed path on Windows, which is correct
/// but leaks into every artifact and error message a user reads. Strip that prefix when
/// it is safe to do so; everywhere else this is plain canonicalization.
///
/// The prefix stays on a UNC path (`\\?\UNC\...`), where removing it would produce a
/// path that no longer names the same thing.
pub fn canonicalize_existing(path: &Path) -> std::io::Result<PathBuf> {
    let canonical = std::fs::canonicalize(path)?;
    let text = canonical.to_string_lossy();
    let stripped = text
        .strip_prefix(r"\\?\")
        .filter(|rest| !rest.starts_with("UNC\\"))
        .map(PathBuf::from);
    Ok(stripped.unwrap_or(canonical))
}

/// Rebuilds a stored `PlannedFile.relative_path` into real path components.
///
/// The plan stores its paths backslash-joined on every platform — this project's own
/// convention, documented by `homedeck_scanner::plan`. `Path::new` on such a string is
/// wrong everywhere but Windows: on Linux and macOS a backslash is an ordinary filename
/// character, so `src\main.rs` becomes one file with a backslash in its name rather than
/// `src/main.rs`.
///
/// The result is checked the same way an archive member name is: a component that is
/// not `Normal` — `..`, a root, a Windows drive prefix — makes the whole path an error
/// rather than something a caller joins onto a root and writes through.
pub fn relative_from_stored(stored: &str) -> std::result::Result<PathBuf, UnsafeRelativePath> {
    let rebuilt: PathBuf = stored.split('\\').collect();
    // Against an empty base: the question here is only whether the components are safe,
    // and the caller supplies its own root afterwards.
    safe_join(Path::new(""), &rebuilt)
}

/// A relative path from an untrusted source that would not stay under its base.
#[derive(Debug, thiserror::Error)]
#[error("unsafe relative path: {path}")]
pub struct UnsafeRelativePath {
    pub path: String,
}

/// Joins an **untrusted** relative path onto `base`, refusing anything that would not
/// stay underneath it.
///
/// Lexical on purpose: `canonicalize` needs the path to exist, which defeats the whole
/// point of checking before writing. Only `Component::Normal` segments are accepted —
/// `ParentDir`, `RootDir`, `Prefix` (a Windows drive or UNC root) and even `CurDir` are
/// all refused. An absolute path matters most: `Path::join` with one discards the base
/// entirely, so `base.join("C:/Users/victim/x")` is simply that path, and the base the
/// caller thought it was confining things to never applies.
///
/// The same answer on every platform, which takes one extra rule. `Path::components`
/// splits on a backslash only on Windows, so `C:\Users\victim\x` is a `Prefix` there and
/// one ordinary *file name* on Unix — the check would refuse it on one machine and accept
/// it on the other, for input that arrives in a ZIP somebody built on the other machine.
/// A backslash inside a segment is therefore refused rather than reinterpreted: guessing
/// what a Windows-shaped path meant is how a traversal check acquires a second, weaker
/// reading of its own input.
///
/// Lives in core because a ZIP member name, a part name in a bundle manifest and a path
/// recorded in someone else's git tree are the same problem.
pub fn safe_join(
    base: &Path,
    untrusted_relative: &Path,
) -> std::result::Result<PathBuf, UnsafeRelativePath> {
    let mut relative = PathBuf::new();
    for component in untrusted_relative.components() {
        match component {
            Component::Normal(part) if !part.to_string_lossy().contains('\\') => {
                relative.push(part);
            }
            _ => {
                return Err(UnsafeRelativePath {
                    path: untrusted_relative.to_string_lossy().into_owned(),
                });
            }
        }
    }
    Ok(base.join(relative))
}

/// A destination that would be written inside the project it reads from.
///
/// Its own type rather than a variant of [`crate::CoreError`]: every caller wraps it in
/// the error the caller's own layer speaks, and each wants to name the operation it was
/// refusing ("the bundle", "the sterile copy") rather than repeat a generic message.
#[derive(Debug, thiserror::Error)]
pub enum DestinationError {
    #[error("cannot resolve {path}: {source}")]
    Resolve {
        path: PathBuf,
        #[source]
        source: std::io::Error,
    },

    #[error("{destination} is inside {source_root}")]
    Inside {
        source_root: PathBuf,
        destination: PathBuf,
    },
}

/// Resolves `path` to an absolute, symlink-free form **without creating anything**.
///
/// Canonicalizes the longest existing ancestor (a root always exists, so this never fails
/// for want of one) and re-appends the components that do not exist yet. Those cannot be
/// symlinks — they are not on disk — so the result is exactly what `canonicalize` would
/// return once the path is created.
///
/// This is what makes an overlap check possible *before* a directory is made. Comparing
/// the strings a user typed does not work: `.` segments, a lowercase drive letter, an 8.3
/// short name (`C:\Users\RUNNER~1`) and a junction all spell the same directory
/// differently.
pub fn resolve_prospective(path: &Path) -> std::result::Result<PathBuf, DestinationError> {
    let absolute = if path.is_absolute() {
        path.to_path_buf()
    } else {
        std::env::current_dir()
            .map_err(|source| DestinationError::Resolve {
                path: path.to_path_buf(),
                source,
            })?
            .join(path)
    };

    let mut suffix = Vec::new();
    let mut ancestor = absolute.as_path();
    while !ancestor.exists() {
        match (ancestor.file_name(), ancestor.parent()) {
            (Some(name), Some(parent)) => {
                suffix.push(name.to_owned());
                ancestor = parent;
            }
            _ => break,
        }
    }

    let mut resolved =
        canonicalize_existing(ancestor).map_err(|source| DestinationError::Resolve {
            path: ancestor.to_path_buf(),
            source,
        })?;
    for component in suffix.into_iter().rev() {
        resolved.push(component);
    }
    Ok(resolved)
}

/// Invariant I2: nothing an export writes may land inside the folder it reads.
///
/// Returns the canonical source root and the resolved destination when the two do not
/// overlap. The check runs on a *prospective* destination, so it can be answered before
/// anything exists — and it must be, because a refusal that has already run
/// `create_dir_all` leaves a stray directory inside a source tree it was never allowed to
/// touch. That is I2 broken by the check meant to hold it.
///
/// Shared by `homedeck_engine::run_export`, `homedeck-cli`'s `--out` and
/// `homedeck-sanitize`'s destination.
pub fn validate_destination_outside(
    source_root: &Path,
    destination: &Path,
) -> std::result::Result<(PathBuf, PathBuf), DestinationError> {
    let canonical_source =
        canonicalize_existing(source_root).map_err(|source| DestinationError::Resolve {
            path: source_root.to_path_buf(),
            source,
        })?;
    let resolved_destination = resolve_prospective(destination)?;

    // `starts_with` compares whole components, so a sibling `project-backup` is not
    // mistaken for a child of `project`. Equality counts as inside: exporting a project
    // into itself is the same violation, spelled with a shorter path.
    if resolved_destination.starts_with(&canonical_source) {
        return Err(DestinationError::Inside {
            source_root: canonical_source,
            destination: resolved_destination,
        });
    }
    Ok((canonical_source, resolved_destination))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn safe_join_keeps_an_ordinary_relative_path() {
        let joined = safe_join(Path::new("/base"), Path::new("src/main.rs"))
            .expect("an ordinary relative path is fine");
        assert_eq!(joined, Path::new("/base").join("src").join("main.rs"));
    }

    #[test]
    fn safe_join_refuses_everything_that_would_leave_the_base() {
        let base = Path::new("/base");
        for hostile in [
            "../escape.txt",
            "a/../../escape.txt",
            "/etc/passwd",
            "./a.txt",
            r"C:\Users\victim\secret.zip",
        ] {
            assert!(
                safe_join(base, Path::new(hostile)).is_err(),
                "{hostile} should not join safely"
            );
        }
    }

    /// Only Windows reads a backslash as a separator; on Unix the drive path is one
    /// ordinary file name. The answer must not depend on who is reading — a ZIP written
    /// on Windows gets opened on Linux.
    #[test]
    fn a_windows_shaped_path_is_refused_on_every_platform() {
        let base = Path::new("/base");
        for hostile in [
            r"C:\Users\victim\secret.zip",
            r"..\..\escape.txt",
            r"a\..\..\escape.txt",
            r"\\server\share\x",
        ] {
            assert!(
                safe_join(base, Path::new(hostile)).is_err(),
                "{hostile} should not join safely"
            );
        }
    }

    /// The case that makes this a *security* check rather than tidiness: `Path::join`
    /// with an absolute path throws the base away entirely, so an unchecked join silently
    /// stops confining anything at all.
    #[test]
    // The lint exists to catch exactly this mistake, which is what makes it worth
    // demonstrating here: the assertion below is the reason `safe_join` exists, and
    // clippy cannot see it in the untrusted string a caller actually passes.
    #[allow(clippy::join_absolute_paths)]
    fn a_plain_join_with_an_absolute_path_discards_the_base() {
        let base = Path::new("/base");
        let unchecked = base.join("/etc/passwd");
        assert!(!unchecked.starts_with(base), "{}", unchecked.display());
        assert!(safe_join(base, Path::new("/etc/passwd")).is_err());
    }

    #[test]
    fn a_destination_inside_the_source_is_refused_and_nothing_is_created() {
        let source = tempfile::tempdir().unwrap();
        let destination = source.path().join("dist").join("bundles");

        let error = validate_destination_outside(source.path(), &destination)
            .expect_err("writing inside the source violates I2");
        assert!(
            matches!(error, DestinationError::Inside { .. }),
            "{error:?}"
        );
        // The point of resolving a prospective path: the refusal leaves no trace.
        assert!(!source.path().join("dist").exists());
    }

    #[test]
    fn the_source_itself_counts_as_inside() {
        let source = tempfile::tempdir().unwrap();
        let error = validate_destination_outside(source.path(), source.path())
            .expect_err("exporting a project into itself is the same violation");
        assert!(
            matches!(error, DestinationError::Inside { .. }),
            "{error:?}"
        );
    }

    #[test]
    fn a_sibling_sharing_a_name_prefix_is_not_inside() {
        let parent = tempfile::tempdir().unwrap();
        let source = parent.path().join("project");
        std::fs::create_dir_all(&source).unwrap();
        // `project-backup` starts with the same *characters* as `project`; component-wise
        // comparison is what keeps a textual `starts_with` from refusing it.
        let destination = parent.path().join("project-backup");

        let (canonical_source, resolved) =
            validate_destination_outside(&source, &destination).expect("a sibling is outside");
        assert!(!resolved.starts_with(&canonical_source));
    }

    #[test]
    fn a_relative_destination_resolves_against_the_working_directory() {
        let source = tempfile::tempdir().unwrap();
        // Relative paths are what a CLI actually receives, and they cannot be compared
        // with an absolute source root until they are resolved.
        let (_, resolved) = validate_destination_outside(source.path(), Path::new("."))
            .expect("the working directory is not inside a fresh temp dir");
        assert!(resolved.is_absolute());
    }

    #[test]
    fn a_missing_source_reports_a_resolution_failure_rather_than_permitting_the_write() {
        let parent = tempfile::tempdir().unwrap();
        let missing = parent.path().join("was-never-here");

        let error = validate_destination_outside(&missing, parent.path())
            .expect_err("an unresolvable source cannot be checked against");
        assert!(
            matches!(error, DestinationError::Resolve { .. }),
            "{error:?}"
        );
    }
}
