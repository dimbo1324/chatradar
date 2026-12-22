//! How artifacts spell relative paths and counts — legacy's rendering conventions, which
//! are part of the report formats and so must read the same from every crate.

use std::path::Path;

/// A relative path with its separators as backslashes, on every platform: legacy's
/// `str(path).replace("/", "\\")`. A no-op on Windows, where `Path` already yields them.
pub fn to_backslash_path(path: &Path) -> String {
    path.to_string_lossy().replace('/', "\\")
}

/// Legacy `rel_display`: `.` for the root itself, otherwise `.\a\b`.
pub fn rel_display(relative_path: &Path) -> String {
    if relative_path.as_os_str().is_empty() {
        ".".to_string()
    } else {
        format!(".\\{}", to_backslash_path(relative_path))
    }
}

/// Legacy `f"{value:,}"`: digits grouped in threes, separated by `,`.
pub fn format_thousands(value: u64) -> String {
    let digits = value.to_string();
    let mut out = String::with_capacity(digits.len() + digits.len() / 3);
    for (index, digit) in digits.chars().enumerate() {
        if index > 0 && (digits.len() - index).is_multiple_of(3) {
            out.push(',');
        }
        out.push(digit);
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn rel_display_of_the_root_is_a_dot_and_of_a_child_is_prefixed() {
        assert_eq!(rel_display(Path::new("")), ".");
        assert_eq!(rel_display(Path::new("src/main.rs")), ".\\src\\main.rs");
    }

    #[test]
    fn format_thousands_groups_from_the_right() {
        assert_eq!(format_thousands(0), "0");
        assert_eq!(format_thousands(999), "999");
        assert_eq!(format_thousands(1000), "1,000");
        assert_eq!(format_thousands(123_456), "123,456");
        assert_eq!(format_thousands(1_234_567), "1,234,567");
        assert_eq!(format_thousands(u64::MAX), "18,446,744,073,709,551,615");
    }
}
