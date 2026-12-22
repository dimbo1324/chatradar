use std::path::Path;

const VERBATIM: &str = r"\\?\";
const VERBATIM_UNC: &str = r"\\?\UNC\";

/// The spelling of a path a person reads: on Windows without the `\\?\` verbatim prefix
/// `std::fs::canonicalize` adds (`\\?\UNC\server\share` becomes `\\server\share`), unchanged
/// elsewhere. Every path the desktop puts on screen or into a message goes through here;
/// the verbatim form stays what the code itself opens, since it is the one that survives
/// paths longer than 260 characters.
pub fn display_path(path: &Path) -> String {
    let text = path.display().to_string();
    if cfg!(windows) {
        display_text(&text)
    } else {
        text
    }
}

/// [`display_path`] for a path already held as text, on every platform: a path recorded
/// on Windows is still cleaned when it is read back elsewhere.
pub fn display_text(text: &str) -> String {
    history_key_of_str(text)
}

/// The spelling under which a project path is recorded in, and first looked up from, the
/// history database. Both front ends go through it, so a run recorded by one is found by
/// the other.
///
/// On Windows `std::fs::canonicalize` yields `\\?\C:\x`; the CLI strips that prefix and
/// the desktop did not, so the same project was stored twice under two strings. The key is
/// the prefix-free form, which is [`display_path`]. Elsewhere the path is returned
/// unchanged.
pub fn history_key(path: &Path) -> String {
    display_path(path)
}

/// Every spelling a project may have been recorded under: the key first, then the verbatim
/// form an earlier desktop build wrote, then the path exactly as given. Unique, in that
/// order. A lookup tries all of them, so rows written before the key existed stay visible.
pub fn history_key_spellings(path: &Path) -> Vec<String> {
    let text = path.display().to_string();
    let mut spellings = if cfg!(windows) {
        spellings_of_str(&text)
    } else {
        Vec::new()
    };
    if !spellings.contains(&text) {
        spellings.push(text);
    }
    spellings
}

fn history_key_of_str(text: &str) -> String {
    if let Some(rest) = text.strip_prefix(VERBATIM_UNC) {
        return format!(r"\\{rest}");
    }
    match text.strip_prefix(VERBATIM) {
        Some(rest) => rest.to_string(),
        None => text.to_string(),
    }
}

fn spellings_of_str(text: &str) -> Vec<String> {
    let key = history_key_of_str(text);
    let verbatim = match key.strip_prefix(r"\\") {
        Some(rest) => format!("{VERBATIM_UNC}{rest}"),
        None => format!("{VERBATIM}{key}"),
    };
    vec![key, verbatim]
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn strips_the_verbatim_prefix_from_a_drive_path() {
        assert_eq!(history_key_of_str(r"\\?\C:\work\app"), r"C:\work\app");
    }

    #[test]
    fn turns_a_verbatim_unc_path_into_a_plain_unc_path() {
        assert_eq!(
            history_key_of_str(r"\\?\UNC\server\share\app"),
            r"\\server\share\app"
        );
    }

    #[test]
    fn leaves_an_already_plain_path_alone() {
        assert_eq!(history_key_of_str(r"C:\work\app"), r"C:\work\app");
        assert_eq!(history_key_of_str(r"\\server\share"), r"\\server\share");
        assert_eq!(history_key_of_str("/home/me/app"), "/home/me/app");
    }

    #[test]
    fn both_windows_spellings_of_one_project_share_a_key() {
        assert_eq!(
            history_key_of_str(r"\\?\C:\work\app"),
            history_key_of_str(r"C:\work\app")
        );
        assert_eq!(
            history_key_of_str(r"\\?\UNC\s\x"),
            history_key_of_str(r"\\s\x")
        );
    }

    #[test]
    fn spellings_cover_the_key_and_the_verbatim_form_for_either_input() {
        let drive = vec![r"C:\work\app".to_string(), r"\\?\C:\work\app".to_string()];
        assert_eq!(spellings_of_str(r"C:\work\app"), drive);
        assert_eq!(spellings_of_str(r"\\?\C:\work\app"), drive);

        let unc = vec![r"\\s\x\app".to_string(), r"\\?\UNC\s\x\app".to_string()];
        assert_eq!(spellings_of_str(r"\\s\x\app"), unc);
        assert_eq!(spellings_of_str(r"\\?\UNC\s\x\app"), unc);
    }

    #[test]
    fn display_text_never_shows_the_verbatim_prefix() {
        assert_eq!(
            display_text(r"\\?\C:\Users\me\codepack"),
            r"C:\Users\me\codepack"
        );
        assert_eq!(display_text(r"\\?\UNC\srv\share\x"), r"\\srv\share\x");
        assert_eq!(display_text(r"D:\plain"), r"D:\plain");
        assert_eq!(display_text("/home/me/app"), "/home/me/app");
        assert_eq!(display_text(r"\\?\C:\проект"), r"C:\проект");
    }

    #[cfg(windows)]
    #[test]
    fn display_path_strips_what_canonicalize_adds() {
        let canonical = std::fs::canonicalize(std::env::temp_dir()).unwrap();
        assert!(canonical.display().to_string().starts_with(r"\\?\"));
        assert!(!display_path(&canonical).starts_with(r"\\?\"));
    }

    #[cfg(not(windows))]
    #[test]
    fn a_path_is_unchanged_off_windows() {
        let path = Path::new("/home/me/app");
        assert_eq!(history_key(path), "/home/me/app");
        assert_eq!(history_key_spellings(path), vec!["/home/me/app"]);
    }
}
