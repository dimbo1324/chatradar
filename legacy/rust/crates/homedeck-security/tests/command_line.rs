//! Every credential below is made up for these tests.

use homedeck_security::command_line::{MASK, redact_command_line, redact_label};

const RUN_KEY: &str = r"HKCU\Software\Microsoft\Windows\CurrentVersion\Run";

/// A command line, and the part of it that must not survive.
const SECRET_COMMANDS: &[(&str, &str)] = &[
    (
        r#""C:\Program Files\Agent\agent.exe" --token=ghp_abcdefghijklmnopqrstuvwxyz0123456789"#,
        "ghp_abcdefghijklmnopqrstuvwxyz0123456789",
    ),
    (r"C:\Tools\sync.exe --password hunter2fake", "hunter2fake"),
    (r"C:\Tools\sync.exe -Password hunter2fake", "hunter2fake"),
    (r"C:\Tools\sync.exe --password = hunter2fake", "hunter2fake"),
    (r#"app.exe --pwd="my secret words""#, "words"),
    (r#"app.exe --password="open sesame now""#, "sesame"),
    (r#"app.exe password: "open sesame now""#, "sesame"),
    (r"C:\Tools\mount.exe /pwd:S3cretValue!", "S3cretValue"),
    (r"C:\Tools\mount.exe /password S3cretValue!", "S3cretValue"),
    ("env API_KEY=abc123def456 /usr/bin/thing", "abc123def456"),
    ("NPM_TOKEN=abc123def456 /usr/bin/thing", "abc123def456"),
    ("/usr/bin/env MYSQL_PWD=abc123def456 backup", "abc123def456"),
    (
        "syncd --url https://alice:p4ssw0rdfake@example.invalid/path",
        "p4ssw0rdfake",
    ),
    (
        "syncd --url https://accesstokenvalue@example.invalid/path",
        "accesstokenvalue",
    ),
    ("syncd --proxy admin:hunter2fake@proxy:8080", "hunter2fake"),
    (
        r#"app.exe -H "Authorization: Bearer abcdefghijklmnopqrstuvwxyz123456""#,
        "abcdefghijklmnopqrstuvwxyz123456",
    ),
    (
        r#"app.exe -H "Authorization: Basic dXNlcjpwYXNzd29yZA==""#,
        "dXNlcjpwYXNzd29yZA",
    ),
    (
        r#"cmd.exe /c "tool.exe --secret topsecretvalue""#,
        "topsecretvalue",
    ),
    (
        r#"cmd.exe /c "tool.exe --user bob --api-key plainvalue99""#,
        "plainvalue99",
    ),
    ("app --api-key AKIAIOSFODNN7EXAMPLE", "AKIAIOSFODNN7EXAMPLE"),
    ("app AKIAIOSFODNN7EXAMPLE --quiet", "AKIAIOSFODNN7EXAMPLE"),
    (
        r#"db.exe "Server=db;User Id=sa;Password=Passw0rd!;""#,
        "Passw0rd",
    ),
    (r"db.exe Server=db;Pwd=Passw0rd!", "Passw0rd"),
    (
        r#"app.exe --config {"auth":"plainvalue99"}"#,
        "plainvalue99",
    ),
    (
        "app.exe https://example.invalid/hook?access_token=plainvalue99&x=1",
        "plainvalue99",
    ),
    (
        "app.exe zQ8mK2pXvL9wR4tY7bN1cJ6hF3sD0aE5gU8iO2kM",
        "zQ8mK2pXvL9wR4tY7bN1cJ6hF3sD0aE5gU8iO2kM",
    ),
    (
        "app.exe --session=9f86d081884c7d659a2feaa0c55ad015a3bf4f1b",
        "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b",
    ),
    (
        "powershell.exe -NoProfile -EncodedCommand VwByAGkAdABlAC0ASABvAHMAdAAgACIAaABpACIA",
        "VwByAGkAdABlAC0ASABvAHMAdAAgACIAaABpACIA",
    ),
    ("powershell.exe -enc aGk=", "aGk="),
];

#[test]
fn no_secret_shaped_argument_survives() {
    for &(command, secret) in SECRET_COMMANDS {
        let shown = redact_command_line(command);
        assert!(!shown.contains(secret), "{command}\n  became {shown}");
        assert!(shown.contains(MASK), "{command}");
    }
}

#[test]
fn a_redacted_command_still_says_which_program_starts() {
    let cases = [
        (
            r#""C:\Program Files\Agent\agent.exe" --token abc"#,
            r#""C:\Program Files\Agent\agent.exe" <REDACTED>"#,
        ),
        (
            r"C:\Program Files\Agent\agent.exe --token abc",
            r"C:\Program Files\Agent\agent.exe <REDACTED>",
        ),
        ("/usr/bin/syncd --password abc", "/usr/bin/syncd <REDACTED>"),
        // The program itself carries the secret, so nothing of the line is kept.
        ("API_TOKEN=abc /usr/bin/syncd", "<REDACTED>"),
        (r#""unterminated --password abc"#, "<REDACTED>"),
    ];
    for (command, expected) in cases {
        assert_eq!(redact_command_line(command), expected, "{command}");
    }
}

#[test]
fn ordinary_autostart_commands_are_shown_unchanged() {
    let commands = [
        r#""C:\Program Files\Microsoft OneDrive\OneDrive.exe" /background"#,
        r#""C:\Users\someone\AppData\Local\Discord\Update.exe" --processStart Discord.exe"#,
        r"%SystemRoot%\system32\SecurityHealthSystray.exe",
        r"C:\Windows\System32\rundll32.exe C:\Windows\System32\shell32.dll,Control_RunDLL",
        r#""C:\Program Files\Vendor\updater.exe" --id={8A69D345-D564-463c-AFF1-A69D9E530F96}"#,
        r#""C:\Program Files\Browser\browser.exe" --no-startup-window /prefetch:5"#,
        "/usr/bin/gnome-keyring-daemon --start --components=secrets",
        "/usr/libexec/polkit-gnome-authentication-agent-1",
        "java -Dfile.encoding=UTF-8 -jar /opt/app/app.jar -minimized",
        "git sync git@example.invalid:team/repo.git",
        r"C:\Users\John Smith\AppData\Roaming\Microsoft\Windows\Start Menu\Programs\Startup\Notes.lnk",
        "",
    ];
    for command in commands {
        assert_eq!(redact_command_line(command), command);
    }
}

#[test]
fn a_secret_in_a_name_or_a_location_is_withheld() {
    let withheld = [
        "ghp_abcdefghijklmnopqrstuvwxyz0123456789",
        "/etc/xdg/autostart/PASSWORD=plainvalue99.desktop",
        "/home/u/.config/autostart/zQ8mK2pXvL9wR4tY7bN1cJ6hF3sD0aE5gU8iO2kM.desktop",
    ];
    for text in withheld {
        assert_eq!(redact_label(text), MASK, "{text}");
    }
    assert_eq!(redact_label("Sync"), "Sync");
    assert_eq!(redact_label(RUN_KEY), RUN_KEY);
}

#[test]
fn redacting_twice_changes_nothing() {
    for &(command, _) in SECRET_COMMANDS {
        let once = redact_command_line(command);
        assert_eq!(redact_command_line(&once), once, "{command}");
    }
}
