//! The two INI-like formats of Linux autostart: XDG desktop entries and systemd units.

#[derive(Debug, Clone, PartialEq, Eq)]
pub(crate) struct DesktopEntry {
    pub(crate) name: Option<String>,
    pub(crate) exec: Option<String>,
    pub(crate) enabled: bool,
}

const DESKTOP_SECTION: &str = "[Desktop Entry]";
const SERVICE_SECTION: &str = "[Service]";

/// The `key=value` lines of one section, comments and other sections left out.
fn section_pairs<'a>(text: &'a str, section: &str) -> Vec<(&'a str, &'a str)> {
    let mut inside = false;
    let mut pairs = Vec::new();
    for line in text.lines().map(str::trim) {
        if line.starts_with('[') {
            inside = line == section;
        } else if inside
            && !line.starts_with('#')
            && !line.starts_with(';')
            && let Some((key, value)) = line.split_once('=')
        {
            pairs.push((key.trim(), value.trim()));
        }
    }
    pairs
}

/// Localised keys such as `Name[de]` are ignored. An entry is disabled by
/// `Hidden=true` or by GNOME's `X-GNOME-Autostart-enabled=false`.
pub(crate) fn parse_desktop_entry(text: &str) -> DesktopEntry {
    let mut entry = DesktopEntry {
        name: None,
        exec: None,
        enabled: true,
    };
    for (key, value) in section_pairs(text, DESKTOP_SECTION) {
        let filled = Some(value.to_owned()).filter(|value| !value.is_empty());
        match key {
            "Name" => entry.name = filled,
            "Exec" => entry.exec = filled,
            "Hidden" if value.eq_ignore_ascii_case("true") => entry.enabled = false,
            "X-GNOME-Autostart-enabled" if value.eq_ignore_ascii_case("false") => {
                entry.enabled = false;
            }
            _ => {}
        }
    }
    entry
}

/// Every `ExecStart=` of a unit's `[Service]` section, joined with `; `. An empty
/// assignment clears what came before, as systemd does; a trailing backslash continues
/// the line.
pub(crate) fn parse_exec_start(text: &str) -> String {
    let joined = text.replace("\\\r\n", " ").replace("\\\n", " ");
    let mut commands: Vec<&str> = Vec::new();
    for (key, value) in section_pairs(&joined, SERVICE_SECTION) {
        if key == "ExecStart" {
            if value.is_empty() {
                commands.clear();
            } else {
                commands.push(value);
            }
        }
    }
    commands.join("; ")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_desktop_entry_yields_name_and_command() {
        let text = "# comment\n[Desktop Entry]\nType=Application\nName=Sync\n\
                    Name[de]=Abgleich\nExec=/usr/bin/sync --background %U\n\
                    [Desktop Action quit]\nName=Quit\nExec=/usr/bin/sync --quit\n";
        let entry = parse_desktop_entry(text);
        assert_eq!(entry.name.as_deref(), Some("Sync"));
        assert_eq!(entry.exec.as_deref(), Some("/usr/bin/sync --background %U"));
        assert!(entry.enabled);
    }

    #[test]
    fn hidden_and_the_gnome_key_disable() {
        for line in [
            "Hidden=true",
            "Hidden = TRUE",
            "X-GNOME-Autostart-enabled=false",
        ] {
            let entry = parse_desktop_entry(&format!("[Desktop Entry]\r\n{line}\r\n"));
            assert!(!entry.enabled, "{line}");
        }
        let entry =
            parse_desktop_entry("[Desktop Entry]\nHidden=false\nX-GNOME-Autostart-enabled=true\n");
        assert!(entry.enabled);
    }

    #[test]
    fn keys_outside_the_section_are_ignored() {
        let entry = parse_desktop_entry("Name=No\n[Other]\nExec=no\nHidden=true\n");
        assert_eq!(
            entry,
            DesktopEntry {
                name: None,
                exec: None,
                enabled: true
            }
        );
    }

    #[test]
    fn exec_start_lines_are_collected_reset_and_continued() {
        let unit = "[Unit]\nDescription=x\nExecStart=ignored\n[Service]\nExecStart=/old\n\
                    ExecStart=\nExecStart=/usr/bin/a \\\n  --flag\n;ExecStart=/commented\n\
                    ExecStart=/usr/bin/b\n[Install]\nWantedBy=default.target\n";
        let command = parse_exec_start(unit);
        let words: Vec<_> = command.split_whitespace().collect();
        assert_eq!(words, ["/usr/bin/a", "--flag;", "/usr/bin/b"]);
        assert_eq!(parse_exec_start("[Timer]\nOnCalendar=daily\n"), "");
    }
}
