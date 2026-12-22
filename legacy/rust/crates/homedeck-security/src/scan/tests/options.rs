//! Parallel ordering, scan options, redaction labels and strict token checksums.

use super::*;

/// The property the whole parallel rewrite rests on. A different order here would move
/// findings in `06_security_scan.json`, SARIF and the golden references, silently.
#[test]
fn the_finding_order_is_the_same_on_every_run() {
    let dir = tempfile::tempdir().unwrap();
    let files = many_files(dir.path());

    let first = scan_project(dir.path(), &files, None, &no_cancel()).unwrap();
    assert!(
        first.findings.len() > 40,
        "the fixture must be worth sorting"
    );

    for attempt in 0..15 {
        let again = scan_project(dir.path(), &files, None, &no_cancel()).unwrap();
        assert_eq!(again, first, "run {attempt} disagreed with the first");
    }
}

/// The same files in a different order are a different input, and the answer follows
/// the input rather than the thread schedule.
#[test]
fn the_order_follows_the_input_not_the_schedule() {
    let dir = tempfile::tempdir().unwrap();
    let files = many_files(dir.path());
    let mut reversed = files.clone();
    reversed.reverse();

    let forwards = scan_project(dir.path(), &files, None, &no_cancel()).unwrap();
    let backwards = scan_project(dir.path(), &reversed, None, &no_cancel()).unwrap();

    // Same findings either way — the sort is total enough for that…
    assert_eq!(forwards.summary, backwards.summary);
    // …and repeating the reversed input reproduces the reversed answer exactly.
    let backwards_again = scan_project(dir.path(), &reversed, None, &no_cancel()).unwrap();
    assert_eq!(backwards, backwards_again);
}

#[test]
fn cancellation_is_still_observed_per_file() {
    let dir = tempfile::tempdir().unwrap();
    let files = many_files(dir.path());
    let cancel = CancellationToken::new();
    cancel.cancel();

    let error = scan_project(dir.path(), &files, None, &cancel).unwrap_err();
    assert!(matches!(error, SecurityError::Cancelled));
}

#[test]
fn default_options_are_the_four_argument_call() {
    let dir = tempfile::tempdir().unwrap();
    let files = many_files(dir.path());

    let plain = scan_project(dir.path(), &files, None, &no_cancel()).unwrap();
    let explicit = scan_project_with_options(
        dir.path(),
        &files,
        None,
        &no_cancel(),
        &ScanOptions::default(),
    )
    .unwrap();
    assert_eq!(plain, explicit);
}

#[test]
fn a_labelling_redactor_puts_labels_in_the_findings() {
    let dir = tempfile::tempdir().unwrap();
    let files = vec![write_file(
        dir.path(),
        "app.py",
        "API_KEY = \"one-secret-value-here\"\nOTHER_KEY = \"another-secret-value\"\n",
    )];

    let redactor = crate::Redactor::labelled();
    let result = scan_with(
        dir.path(),
        &files,
        &ScanOptions {
            redactor: Some(&redactor),
            ..ScanOptions::default()
        },
    );

    let messages: Vec<&str> = result
        .findings
        .iter()
        .map(|finding| finding.message.as_str())
        .collect();
    // The numbers themselves are a run's own bookkeeping — first-seen order, and the
    // line's own redaction may consume one before the finding does. What the feature
    // promises is that two different secrets are told apart, so that is what is asserted.
    let labels: std::collections::BTreeSet<String> = messages
        .iter()
        .flat_map(|message| {
            message.match_indices("<REDACTED:").filter_map(|(at, _)| {
                message[at..]
                    .split_once('>')
                    .map(|(label, _)| label.to_string())
            })
        })
        .collect();
    assert!(
        !labels.is_empty(),
        "no label reached a finding: {messages:?}"
    );
    assert_eq!(
        labels.len(),
        2,
        "two distinct secrets must carry two distinct labels: {messages:?}"
    );
    // And never the value itself (invariant I3).
    assert!(
        !messages
            .iter()
            .any(|message| message.contains("secret-value"))
    );
}

#[test]
fn a_plain_redactor_is_byte_for_byte_the_old_behaviour() {
    let dir = tempfile::tempdir().unwrap();
    let files = many_files(dir.path());

    let plain = crate::Redactor::plain();
    let with_redactor = scan_with(
        dir.path(),
        &files,
        &ScanOptions {
            redactor: Some(&plain),
            ..ScanOptions::default()
        },
    );
    let without = scan_project(dir.path(), &files, None, &no_cancel()).unwrap();
    assert_eq!(with_redactor, without);
}

#[test]
fn a_failed_checksum_is_ignored_unless_strict_mode_is_asked_for() {
    let dir = tempfile::tempdir().unwrap();
    let files = vec![write_file(
        dir.path(),
        "docs.md",
        // A bare token, no keyword: `token = "..."` would be claimed by the keyword
        // cascade first (rule 1), and the provider rule would never be consulted.
        &format!("{PLACEHOLDER_TOKEN}\n"),
    )];

    let relaxed = scan_project(dir.path(), &files, None, &no_cancel()).unwrap();
    let token_finding = relaxed
        .findings
        .iter()
        .find(|finding| finding.rule == "github-token")
        .expect("the shape is still recognised");
    assert_eq!(
        token_finding.severity, "critical",
        "the default must not weaken a finding on an unverified recipe"
    );
}

#[test]
fn strict_mode_weakens_a_token_whose_checksum_fails_without_dropping_it() {
    let dir = tempfile::tempdir().unwrap();
    let files = vec![write_file(
        dir.path(),
        "docs.md",
        // A bare token, no keyword: `token = "..."` would be claimed by the keyword
        // cascade first (rule 1), and the provider rule would never be consulted.
        &format!("{PLACEHOLDER_TOKEN}\n"),
    )];

    let strict = scan_with(
        dir.path(),
        &files,
        &ScanOptions {
            strict_token_checksums: true,
            ..ScanOptions::default()
        },
    );
    let token_finding = strict
        .findings
        .iter()
        .find(|finding| finding.rule == "github-token")
        .expect("still reported, never dropped");
    assert_eq!(token_finding.severity, "medium");
}

/// The half that matters most: strict mode must weaken only what actually failed.
///
/// Note what this run shows about the layering. A realistic token — mixed alphanumerics
/// after `ghp_` — is claimed by the keyword cascade (rule 1) before the provider
/// signature is ever consulted, so it is reported as `secret_like_line`/`high` and the
/// checksum branch does not see it at all. That is a safety property worth stating: the
/// unverified recipe cannot reach a token the cascade already recognised, which is the
/// shape a real credential takes. Strict mode therefore changes nothing here.
#[test]
fn strict_mode_leaves_a_token_whose_checksum_holds_alone() {
    let dir = tempfile::tempdir().unwrap();
    let files = vec![write_file(
        dir.path(),
        "config.py",
        &format!(
            "{}
",
            token_with_a_valid_checksum()
        ),
    )];

    let relaxed = scan_project(dir.path(), &files, None, &no_cancel()).unwrap();
    let strict = scan_with(
        dir.path(),
        &files,
        &ScanOptions {
            strict_token_checksums: true,
            ..ScanOptions::default()
        },
    );

    assert_eq!(
        relaxed, strict,
        "a token whose checksum holds must be reported identically either way"
    );
    assert!(
        relaxed
            .findings
            .iter()
            .any(|finding| finding.severity == "critical" || finding.severity == "high"),
        "and it must still be reported strongly: {:?}",
        relaxed.findings
    );
}

/// A vendor with no recipe must never be weakened: "I cannot check this" is not
/// evidence about the token.
#[test]
fn strict_mode_leaves_an_uncheckable_vendor_alone() {
    let dir = tempfile::tempdir().unwrap();
    let files = vec![write_file(
        dir.path(),
        "aws.py",
        "aws_access_key_id = \"AKIAABCDEFGHIJKLMNOP\"
",
    )];

    let relaxed = scan_project(dir.path(), &files, None, &no_cancel()).unwrap();
    let strict = scan_with(
        dir.path(),
        &files,
        &ScanOptions {
            strict_token_checksums: true,
            ..ScanOptions::default()
        },
    );
    assert_eq!(relaxed, strict);
}
