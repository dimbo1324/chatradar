//! macOS launch agents and daemons. Takes its directories as arguments so it can be
//! tested against a made-up tree. Apple's own `/System/Library` jobs are not listed.

use std::collections::HashMap;
use std::path::{Path, PathBuf};

use super::plist::parse_job;
use super::{AutostartEntry, SCOPE_MACHINE, SCOPE_USER, directory_entries, read_definition};
use crate::model::SystemError;

const SOURCE_LAUNCH_AGENT: &str = "launch_agent";
const SOURCE_LAUNCH_DAEMON: &str = "launch_daemon";
const PLIST_EXTENSION: &str = "plist";

#[derive(Debug, Clone)]
pub(crate) struct Directory {
    pub(crate) path: PathBuf,
    pub(crate) source: &'static str,
    pub(crate) scope: &'static str,
}

pub(crate) fn standard_directories(home: Option<&Path>) -> Vec<Directory> {
    let directory = |path: PathBuf, source, scope| Directory {
        path,
        source,
        scope,
    };
    let user = home.map(|home| {
        directory(
            home.join("Library/LaunchAgents"),
            SOURCE_LAUNCH_AGENT,
            SCOPE_USER,
        )
    });
    user.into_iter()
        .chain([
            directory(
                PathBuf::from("/Library/LaunchAgents"),
                SOURCE_LAUNCH_AGENT,
                SCOPE_MACHINE,
            ),
            directory(
                PathBuf::from("/Library/LaunchDaemons"),
                SOURCE_LAUNCH_DAEMON,
                SCOPE_MACHINE,
            ),
        ])
        .collect()
}

/// `enabled` of an agent is `launchctl`'s override for its label when there is one,
/// otherwise what the definition says, and `None` when it cannot be read. A daemon is
/// `Some(false)` when its definition disables it and `None` otherwise: the root domain's
/// overrides are not read.
pub(crate) fn list(
    directories: &[Directory],
    overrides: &HashMap<String, bool>,
) -> Result<Vec<AutostartEntry>, SystemError> {
    let mut entries = Vec::new();
    for directory in directories {
        for path in directory_entries(&directory.path)? {
            if path.extension().is_none_or(|ext| ext != PLIST_EXTENSION) {
                continue;
            }
            let job = read_definition(&path).and_then(|content| parse_job(&content));
            let stem = path
                .file_stem()
                .map(|stem| stem.to_string_lossy().into_owned())
                .unwrap_or_default();
            let name = job
                .as_ref()
                .and_then(|job| job.label.clone())
                .unwrap_or(stem);
            let enabled = if directory.source == SOURCE_LAUNCH_AGENT {
                overrides
                    .get(&name)
                    .copied()
                    .or_else(|| job.as_ref().map(|job| !job.disabled))
            } else {
                job.as_ref().filter(|job| job.disabled).map(|_| false)
            };
            entries.push(AutostartEntry::new(
                name,
                job.map(|job| job.command).unwrap_or_default(),
                directory.source,
                directory.scope,
                enabled,
                path.display().to_string(),
            ));
        }
    }
    Ok(entries)
}

#[cfg(test)]
mod tests {
    use std::fs;

    use super::*;

    #[test]
    fn plists_are_listed_even_when_they_cannot_be_parsed() {
        let root = tempfile::tempdir().unwrap();
        let write = |name: &str, content: &str| {
            fs::write(root.path().join(name), content).unwrap();
        };
        write(
            "a.plist",
            "<dict><key>Label</key><string>job.a</string><key>Program</key>\
             <string>/bin/a</string><key>Disabled</key><true/></dict>",
        );
        write("b.plist", "garbage");
        write("readme.txt", "not a job");
        let entries = list(
            &[Directory {
                path: root.path().to_path_buf(),
                source: SOURCE_LAUNCH_DAEMON,
                scope: SCOPE_MACHINE,
            }],
            &HashMap::new(),
        )
        .unwrap();
        let seen: Vec<_> = entries
            .iter()
            .map(|e| (e.name.as_str(), e.command.as_str(), e.enabled))
            .collect();
        assert_eq!(seen, [("job.a", "/bin/a", Some(false)), ("b", "", None)]);
        assert_eq!(entries[0].source, "launch_daemon");
    }

    #[test]
    fn an_agents_state_is_the_override_then_the_definition() {
        let root = tempfile::tempdir().unwrap();
        let job = |label: &str, extra: &str| {
            format!(
                "<dict><key>Label</key><string>{label}</string><key>Program</key>                 <string>/bin/x</string>{extra}</dict>"
            )
        };
        fs::write(root.path().join("a.plist"), job("job.a", "")).unwrap();
        fs::write(
            root.path().join("b.plist"),
            job("job.b", "<key>Disabled</key><true/>"),
        )
        .unwrap();
        fs::write(
            root.path().join("c.plist"),
            job("job.c", "<key>Disabled</key><true/>"),
        )
        .unwrap();
        fs::write(root.path().join("d.plist"), "garbage").unwrap();
        let overrides = HashMap::from([("job.a".to_owned(), false), ("job.c".to_owned(), true)]);
        let directory = Directory {
            path: root.path().to_path_buf(),
            source: SOURCE_LAUNCH_AGENT,
            scope: SCOPE_USER,
        };
        let entries = list(&[directory], &overrides).unwrap();
        let states: Vec<_> = entries
            .iter()
            .map(|e| (e.name.as_str(), e.enabled))
            .collect();
        assert_eq!(
            states,
            [
                ("job.a", Some(false)),
                ("job.b", Some(false)),
                ("job.c", Some(true)),
                ("d", None)
            ]
        );
    }

    #[test]
    fn the_standard_directories_cover_agents_and_daemons() {
        let directories = standard_directories(Some(Path::new("/Users/u")));
        let summary: Vec<_> = directories.iter().map(|d| (d.source, d.scope)).collect();
        assert_eq!(
            summary,
            [
                ("launch_agent", "user"),
                ("launch_agent", "machine"),
                ("launch_daemon", "machine"),
            ]
        );
        assert_eq!(standard_directories(None).len(), 2);
    }
}
