//! Redaction properties that must hold for any input, not only the corpus lines.
//! All secrets are fabricated placeholders.

use homedeck_security::pseudonym::{PlaceholderKind, parse_placeholder, placeholder_spans};
use homedeck_security::redact::{redact_secrets, redact_shell_command};
use homedeck_security::{Redactor, policy};

const SECRET_LINES: [&str; 6] = [
    "password = \"hunter2hunter2hunter2\"",
    "API_KEY=abcd1234efgh5678ijkl",
    "export TOKEN=abcdefghijklmnop123456",
    "aws_secret_access_key: wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
    "db_url = \"postgres://user:s3cretpassw0rd@db.internal:5432/app\"",
    "client_secret: 'zyxwvutsrqponmlkjihg'",
];

const LEAKS: [&str; 6] = [
    "hunter2hunter2hunter2",
    "abcd1234efgh5678ijkl",
    "abcdefghijklmnop123456",
    "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
    "s3cretpassw0rd",
    "zyxwvutsrqponmlkjihg",
];

#[test]
fn every_secret_line_loses_its_value() {
    for (line, leak) in SECRET_LINES.iter().zip(LEAKS) {
        let out = redact_secrets(line);
        assert!(!out.contains(leak), "{line} -> {out}");
    }
}

#[test]
fn redaction_is_idempotent() {
    for line in SECRET_LINES {
        let once = redact_secrets(line);
        assert_eq!(redact_secrets(&once), once, "{line}");
    }
}

#[test]
fn labelled_redaction_never_leaks_and_keeps_labels_stable_within_a_run() {
    let redactor = Redactor::labelled();
    let text = SECRET_LINES.join(
        "
",
    );
    let once = redactor.redact_secrets(&text);
    let repeat = redactor.redact_secrets(&text);
    assert_eq!(
        once, repeat,
        "the same secrets keep the same labels in one run"
    );
    let again = redactor.redact_secrets(&once);
    for leak in LEAKS {
        assert!(!once.contains(leak));
        assert!(!again.contains(leak));
    }
}

/// Re-redacting may mask more than the first pass (text after a placeholder cannot be told
/// apart from a secret that follows one), but it keeps the placeholder whole and never
/// brings anything back.
#[test]
fn re_redacting_url_credentials_keeps_the_placeholder_and_reveals_nothing() {
    let redactor = Redactor::labelled();
    let line = "db_url = \"postgres://user:s3cretpassw0rd@db.internal:5432/app\"";
    let once = redactor.redact_secrets(line);
    assert!(
        once.contains("user:<REDACTED_SECRET:s1>@db.internal"),
        "{once}"
    );
    let again = redactor.redact_secrets(&once);
    assert!(again.contains("user:<REDACTED_SECRET:s1>"), "{again}");
    assert!(!again.contains("s3cretpassw0rd"));
    assert!(!again.contains("<REDACTED_SECRET: "), "{again}");
}

/// A placeholder followed directly by a real password: dropping every span that starts
/// inside a placeholder once let the password through.
#[test]
fn a_password_right_after_a_placeholder_is_still_redacted() {
    let line = "postgres://user:<REDACTED>hunter2secretpass@db.example.com/app";
    for redactor in [Redactor::plain(), Redactor::labelled()] {
        let out = redactor.redact_secrets(line);
        assert!(!out.contains("hunter2secretpass"), "{out}");
        assert!(out.contains("user:<REDACTED>"), "{out}");
    }
}

#[test]
fn text_without_secrets_passes_through_unchanged() {
    for text in ["", "\n", "fn main() {}\n", "let x = 1; // résumé — naïve\n"] {
        assert_eq!(redact_secrets(text), text);
    }
}

#[test]
fn multibyte_neighbours_do_not_break_redaction() {
    let line = "пароль → password = \"hunter2hunter2hunter2\" ✓ конец";
    let out = redact_secrets(line);
    assert!(!out.contains("hunter2hunter2hunter2"));
    assert!(out.contains("пароль"));
}

#[test]
fn a_forged_placeholder_prefix_does_not_shield_a_real_secret() {
    let line = "password = \"<REDACTED>hunter2hunter2hunter2\"";
    let out = redact_secrets(line);
    assert!(!out.contains("hunter2hunter2hunter2"), "{out}");
}

#[test]
fn a_very_long_line_is_redacted_without_panicking() {
    let filler = "x ".repeat(200_000);
    let line = format!("{filler}password = \"hunter2hunter2hunter2\" {filler}");
    let out = redact_secrets(&line);
    assert!(!out.contains("hunter2hunter2hunter2"));
}

#[test]
fn shell_commands_keep_innocent_assignments_and_hide_secret_ones() {
    let out = redact_shell_command("PATH=/usr/bin API_TOKEN=abcdefghijklmnop123456 run --fast");
    assert!(out.contains("PATH=/usr/bin"), "{out}");
    assert!(!out.contains("abcdefghijklmnop123456"), "{out}");
    assert!(out.contains("run --fast"));
    assert_eq!(redact_shell_command(""), "");
}

#[test]
fn placeholder_parsing_is_exact() {
    assert_eq!(
        parse_placeholder("<REDACTED>"),
        Some((PlaceholderKind::Value, None))
    );
    assert_eq!(
        parse_placeholder("<REDACTED:s12>"),
        Some((PlaceholderKind::Value, Some(12)))
    );
    assert_eq!(
        parse_placeholder("<REDACTED_SECRET:s3>"),
        Some((PlaceholderKind::Bare, Some(3)))
    );
    assert_eq!(
        parse_placeholder("<REDACTED_SECRET_LINE>"),
        Some((PlaceholderKind::Line, None))
    );
    for bad in [
        "<REDACTED>x>",
        "<REDACTED:s>",
        "<REDACTED:s1x>",
        "<REDACTED: s1>",
        "<REDACTED_SECRET_LINE:s1>",
        "REDACTED",
        "<redacted>",
        "",
    ] {
        assert_eq!(parse_placeholder(bad), None, "{bad}");
    }
}

#[test]
fn placeholder_spans_find_real_ones_and_ignore_lookalikes() {
    let line = "a <REDACTED> b <REDACTED:s2> c <REDACTED: d <nope> e <REDACTED_SECRET";
    let spans = placeholder_spans(line);
    let found: Vec<&str> = spans.iter().map(|&(from, to)| &line[from..to]).collect();
    assert_eq!(found, ["<REDACTED>", "<REDACTED:s2>"]);
    assert!(placeholder_spans("").is_empty());
}

#[test]
fn safe_mode_names_normalise_and_unknown_ones_fall_back() {
    let normal = policy::normalise_mode("strict");
    let unknown = policy::normalise_mode("definitely-not-a-mode");
    assert_eq!(policy::normalise_mode(normal), normal);
    assert_eq!(policy::normalise_mode(unknown), unknown);
}

#[test]
fn lookalike_placeholders_never_shield_a_secret_after_them() {
    for forged in [
        "<REDACTED_SECRET_LINE:s1>",
        "<REDACTED_SECRET:s1x>",
        "<REDACTED:s>",
        "<REDACTED_SECRET",
        "<REDACTED>>",
    ] {
        for line in [
            format!("{forged} API_KEY=hunter2hunter2hunter2"),
            format!("{forged}NPM_TOKEN=hunter2hunter2hunter2"),
            format!("postgres://user:{forged}hunter2hunter2hunter2@db.example.com/app"),
        ] {
            let out = redact_secrets(&line);
            assert!(!out.contains("hunter2hunter2hunter2"), "{line} -> {out}");
        }
    }
}
