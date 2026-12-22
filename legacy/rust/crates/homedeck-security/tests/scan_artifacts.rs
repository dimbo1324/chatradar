//! Behaviour of the scan result, its three writers and the labelled redactor, through
//! the public API only. The secrets here are fabricated placeholders.

use std::fs;
use std::path::{Path, PathBuf};

use homedeck_core::CancellationToken;
use homedeck_security::Redactor;
use homedeck_security::error::SecurityError;
use homedeck_security::scan::write::{write_json_report, write_sarif_report, write_txt_report};
use homedeck_security::scan::{
    Finding, FindingKind, ScanOptions, result_from_findings, scan_project,
    scan_project_with_options,
};

fn put(root: &Path, relative: &str, body: &str) -> PathBuf {
    let path = root.join(relative);
    fs::create_dir_all(path.parent().unwrap()).unwrap();
    fs::write(path, body).unwrap();
    PathBuf::from(relative)
}

fn finding(kind: FindingKind, severity: &str, file: &str, line: Option<usize>) -> Finding {
    Finding {
        kind,
        severity: severity.to_string(),
        confidence: "high".to_string(),
        file: file.to_string(),
        line,
        rule: format!("{}_rule", kind.label()),
        message: format!("{} message", kind.label()),
    }
}

fn mixed_result() -> homedeck_security::scan::ScanResult {
    result_from_findings(vec![
        finding(FindingKind::SensitiveFile, "high", ".env", None),
        finding(FindingKind::PotentialSecret, "critical", "a.py", Some(3)),
        finding(FindingKind::RiskyCode, "medium", "b.py", Some(9)),
        finding(FindingKind::PartialScan, "medium", "dump.log", None),
    ])
}

#[test]
fn finding_kind_labels_are_the_stable_machine_names() {
    assert_eq!(FindingKind::SensitiveFile.label(), "sensitive_file");
    assert_eq!(FindingKind::PotentialSecret.label(), "potential_secret");
    assert_eq!(FindingKind::RiskyCode.label(), "risky_code");
    assert_eq!(FindingKind::PartialScan.label(), "partial_scan");
}

#[test]
fn result_from_findings_counts_every_kind_including_partial_scans() {
    let result = mixed_result();
    assert_eq!(result.summary.sensitive_files, 1);
    assert_eq!(result.summary.potential_secrets, 1);
    assert_eq!(result.summary.risky_code, 1);
    assert_eq!(result.summary.partial_scans, 1);
    assert_eq!(result.summary.total_findings, 4);
    assert_eq!(result.findings.len(), 4);

    let empty = result_from_findings(Vec::new());
    assert_eq!(empty.summary.total_findings, 0);
}

#[test]
fn json_report_serializes_kind_as_type_and_keeps_partial_scan_findings() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("scan.json");
    write_json_report(&mixed_result(), &path).unwrap();
    let value: serde_json::Value =
        serde_json::from_str(&fs::read_to_string(path).unwrap()).unwrap();
    assert_eq!(value["summary"]["partial_scans"], 1);
    assert_eq!(value["summary"]["total_findings"], 4);
    let findings = value["findings"].as_array().unwrap();
    assert_eq!(findings[0]["type"], "sensitive_file");
    assert_eq!(findings[3]["type"], "partial_scan");
    assert!(findings[0]["line"].is_null());
    assert_eq!(findings[1]["line"], 3);
    assert!(value["generated_at"].as_str().unwrap().ends_with("UTC"));
}

#[test]
fn txt_report_has_a_section_for_partial_scans_and_the_advice_footer() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("scan.txt");
    write_txt_report(&mixed_result(), &path).unwrap();
    let text = fs::read_to_string(path).unwrap();
    assert!(text.contains("Partially scanned files"));
    assert!(text.contains("[medium] dump.log: partial_scan message"));
    assert!(text.contains("[medium] b.py:9: [risky_code_rule] risky_code message"));
    assert!(text.contains("Recommended actions before sharing"));
}

#[test]
fn txt_report_of_a_clean_scan_still_renders_the_footer() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("scan.txt");
    write_txt_report(&result_from_findings(Vec::new()), &path).unwrap();
    let text = fs::read_to_string(path).unwrap();
    assert!(text.contains(
        "Partially scanned files ---
None detected."
    ));
    assert!(text.contains("Recommended actions before sharing"));
}

#[test]
fn txt_report_caps_a_flood_of_findings_instead_of_listing_all() {
    let findings: Vec<Finding> = (1..=600)
        .map(|line| finding(FindingKind::RiskyCode, "medium", "big.py", Some(line)))
        .collect();
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("scan.txt");
    write_txt_report(&result_from_findings(findings), &path).unwrap();
    let text = fs::read_to_string(path).unwrap();
    assert_eq!(text.matches("big.py:").count(), 500);
    assert!(text.contains("... and 100 more"));
}

#[test]
fn sarif_levels_follow_severity_and_rules_are_deduplicated() {
    let mut findings = vec![
        finding(FindingKind::PotentialSecret, "critical", "a.py", Some(1)),
        finding(FindingKind::PotentialSecret, "high", "b.py", Some(2)),
        finding(FindingKind::RiskyCode, "low", "c.py", Some(3)),
        finding(FindingKind::PartialScan, "medium", "dump.log", None),
    ];
    findings[1].message = "second message must not replace the first".to_string();
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("scan.sarif");
    write_sarif_report(&result_from_findings(findings), &path).unwrap();
    let value: serde_json::Value =
        serde_json::from_str(&fs::read_to_string(path).unwrap()).unwrap();
    let run = &value["runs"][0];
    let results = run["results"].as_array().unwrap();
    assert_eq!(results.len(), 4);
    assert_eq!(results[0]["level"], "error");
    assert_eq!(results[1]["level"], "error");
    assert_eq!(results[2]["level"], "warning");
    assert_eq!(results[3]["level"], "warning");
    let rules = run["tool"]["driver"]["rules"].as_array().unwrap();
    assert_eq!(rules.len(), 3, "one rule per distinct rule id");
    let secret_rule = rules
        .iter()
        .find(|r| r["id"] == "potential_secret_rule")
        .unwrap();
    assert_eq!(
        secret_rule["shortDescription"]["text"],
        "potential_secret message"
    );
}

#[test]
fn sarif_truncates_a_long_rule_description_to_120_characters() {
    let mut long = finding(FindingKind::RiskyCode, "low", "a.py", Some(1));
    long.message = "é".repeat(300);
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("scan.sarif");
    write_sarif_report(&result_from_findings(vec![long]), &path).unwrap();
    let value: serde_json::Value =
        serde_json::from_str(&fs::read_to_string(path).unwrap()).unwrap();
    let text = value["runs"][0]["tool"]["driver"]["rules"][0]["shortDescription"]["text"]
        .as_str()
        .unwrap();
    assert_eq!(text.chars().count(), 120);
}

#[test]
fn every_writer_reports_a_write_error_for_an_unwritable_target() {
    let dir = tempfile::tempdir().unwrap();
    let target = dir.path().join("missing_dir").join("out");
    let result = mixed_result();
    assert!(matches!(
        write_json_report(&result, &target),
        Err(SecurityError::Write { .. })
    ));
    assert!(matches!(
        write_txt_report(&result, &target),
        Err(SecurityError::Write { .. })
    ));
    assert!(matches!(
        write_sarif_report(&result, &target),
        Err(SecurityError::Write { .. })
    ));
}

#[test]
fn a_missing_file_is_skipped_and_cancellation_wins_over_work() {
    let dir = tempfile::tempdir().unwrap();
    let missing = scan_project(
        dir.path(),
        &[PathBuf::from("ghost.py")],
        None,
        &CancellationToken::new(),
    );
    assert!(
        missing.unwrap().findings.is_empty(),
        "an unreadable-by-metadata file is skipped, as in legacy"
    );

    let present = put(dir.path(), "a.py", "eval(x)\n");
    let token = CancellationToken::new();
    token.cancel();
    let cancelled = scan_project(dir.path(), &[present], None, &token);
    assert!(matches!(cancelled, Err(SecurityError::Cancelled)));
}

#[test]
fn an_empty_file_list_scans_clean() {
    let dir = tempfile::tempdir().unwrap();
    let result = scan_project(dir.path(), &[], None, &CancellationToken::new()).unwrap();
    assert!(result.findings.is_empty());
    assert_eq!(result.summary.total_findings, 0);
}

#[test]
fn a_binary_file_yields_no_content_findings() {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("blob.dat");
    let mut bytes = b"password = \"hunter2hunter2hunter2\"".to_vec();
    bytes.insert(3, 0);
    fs::write(&path, bytes).unwrap();
    let result = scan_project(
        dir.path(),
        &[PathBuf::from("blob.dat")],
        None,
        &CancellationToken::new(),
    )
    .unwrap();
    assert_eq!(result.summary.potential_secrets, 0);
}

#[test]
fn invalid_utf8_text_is_still_scanned_through_the_lossy_fallback() {
    let dir = tempfile::tempdir().unwrap();
    let mut body = b"# caf\xe9\n".to_vec();
    body.extend_from_slice(b"password = \"hunter2hunter2hunter2\"\n");
    fs::write(dir.path().join("legacy.py"), body).unwrap();
    let result = scan_project(
        dir.path(),
        &[PathBuf::from("legacy.py")],
        None,
        &CancellationToken::new(),
    )
    .unwrap();
    assert_eq!(result.summary.potential_secrets, 1);
    assert_eq!(result.findings[0].line, Some(2));
    assert!(!result.findings[0].message.contains("hunter2hunter2hunter2"));
}

#[test]
fn a_labelled_redactor_gives_one_secret_one_label_across_findings() {
    let dir = tempfile::tempdir().unwrap();
    let files = [
        put(
            dir.path(),
            "one.py",
            "password = \"hunter2hunter2hunter2\"\npassword = \"correcthorsebattery\"\n",
        ),
        put(
            dir.path(),
            "two.py",
            "password = \"hunter2hunter2hunter2\"\n",
        ),
    ];
    let redactor = Redactor::labelled();
    let options = ScanOptions {
        redactor: Some(&redactor),
        ..ScanOptions::default()
    };
    let result = scan_project_with_options(
        dir.path(),
        &files,
        None,
        &CancellationToken::new(),
        &options,
    )
    .unwrap();
    assert_eq!(result.summary.potential_secrets, 3);
    for finding in &result.findings {
        assert!(
            finding.message.contains("<REDACTED:s"),
            "{}",
            finding.message
        );
        assert!(!finding.message.contains("hunter2"));
        assert!(!finding.message.contains("correcthorse"));
    }
    assert_eq!(redactor.distinct_secrets(), 2);
    assert!(redactor.is_labelled());
}

#[test]
fn redactor_constructors_agree_and_plain_counts_nothing() {
    assert!(!Redactor::new(false).is_labelled());
    assert!(Redactor::new(true).is_labelled());
    assert!(!Redactor::default().is_labelled());
    let plain = Redactor::plain();
    let _ = plain.redact_secrets("password = \"hunter2hunter2hunter2\"");
    assert_eq!(plain.distinct_secrets(), 0);
}

#[test]
fn plain_and_labelled_redactors_cover_the_same_text() {
    let line = "api_key = \"abcd1234efgh5678ijkl\"";
    let plain = Redactor::plain().redact_secrets(line);
    let labelled = Redactor::labelled().redact_secrets(line);
    assert!(!plain.contains("abcd1234efgh5678ijkl"));
    assert!(!labelled.contains("abcd1234efgh5678ijkl"));
    assert!(plain.contains("<REDACTED"));
    assert!(labelled.contains("<REDACTED:s1>"));
    assert!(
        !Redactor::plain()
            .redacted_line(line)
            .contains("abcd1234efgh5678ijkl")
    );
}
