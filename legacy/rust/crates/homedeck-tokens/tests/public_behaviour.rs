use homedeck_tokens::{
    BudgetCandidate, ExclusionReason, ModelContextLimits, estimate_tokens_fallback, fit_to_budget,
    format_bytes,
};

fn candidate(id: &str, importance: f64, tokens: u64) -> BudgetCandidate {
    BudgetCandidate {
        id: id.to_string(),
        importance,
        tokens,
    }
}

#[test]
fn format_bytes_parity_table() {
    let cases: [(u64, &str); 12] = [
        (1, "1 B"),
        (512, "512 B"),
        (1000, "1000 B"),
        (1025, "1.00 KB"),
        (1536, "1.50 KB"),
        (10 * 1024, "10.00 KB"),
        (1024 * 1024, "1.00 MB"),
        (1024 * 1024 + 1024 * 512, "1.50 MB"),
        (1024 * 1024 * 1024, "1.00 GB"),
        (5 * 1024u64.pow(3) / 2, "2.50 GB"),
        (1024u64.pow(4) - 1, "1024.00 GB"),
        (1024u64.pow(4) * 3, "3.00 TB"),
    ];
    for (size, expected) in cases {
        assert_eq!(format_bytes(size), expected, "size {size}");
    }
}

#[test]
fn format_bytes_handles_the_largest_value_without_a_pb_tier() {
    let text = format_bytes(u64::MAX);
    assert!(text.ends_with(" TB"), "{text}");
}

#[test]
fn fallback_estimate_is_monotonic_and_never_zero() {
    let mut previous = 0;
    for bytes in (0..5000).step_by(7) {
        let tokens = estimate_tokens_fallback(bytes);
        assert!(tokens >= 1);
        assert!(tokens >= previous, "estimate dropped at {bytes} bytes");
        previous = tokens;
    }
}

#[test]
fn fallback_estimate_of_a_huge_file_does_not_overflow() {
    assert!(estimate_tokens_fallback(u64::MAX) > 1_000_000_000_000_000);
}

#[test]
fn empty_candidate_list_selects_nothing() {
    let selection = fit_to_budget(&[], 1000);
    assert!(selection.included.is_empty());
    assert!(selection.excluded.is_empty());
    assert_eq!(selection.total_tokens, 0);
}

#[test]
fn zero_budget_admits_only_free_candidates() {
    let candidates = [candidate("costly", 100.0, 1), candidate("free", 0.5, 0)];
    let selection = fit_to_budget(&candidates, 0);
    assert_eq!(selection.included, vec!["free".to_string()]);
    assert_eq!(selection.excluded.len(), 1);
    assert_eq!(selection.excluded[0].0, "costly");
    assert_eq!(selection.total_tokens, 0);
}

#[test]
fn budget_is_never_exceeded_and_a_candidate_exactly_filling_it_fits() {
    let candidates = [
        candidate("a", 9.0, 30),
        candidate("b", 6.0, 40),
        candidate("c", 3.0, 30),
    ];
    let selection = fit_to_budget(&candidates, 100);
    assert_eq!(selection.total_tokens, 100);
    assert_eq!(selection.included.len(), 3);

    let tight = fit_to_budget(&candidates, 99);
    assert!(tight.total_tokens <= 99);
    assert_eq!(tight.excluded.len(), 1);
}

#[test]
fn a_big_early_candidate_does_not_block_smaller_later_ones() {
    let candidates = [
        candidate("dense", 100.0, 10),
        candidate("huge", 50.0, 200),
        candidate("small", 1.0, 10),
    ];
    let selection = fit_to_budget(&candidates, 25);
    assert_eq!(
        selection.included,
        vec!["dense".to_string(), "small".to_string()]
    );
    let ExclusionReason::OverBudget {
        tokens,
        remaining_budget,
        ..
    } = selection.excluded[0].1;
    assert_eq!(tokens, 200);
    assert_eq!(remaining_budget, 15);
}

#[test]
fn zero_token_candidates_rank_first_even_with_negative_importance() {
    let candidates = [candidate("normal", 1000.0, 1), candidate("free", -5.0, 0)];
    let selection = fit_to_budget(&candidates, 1);
    assert_eq!(selection.included, vec!["free", "normal"]);
}

#[test]
fn nan_importance_does_not_panic_and_budget_still_holds() {
    let candidates = [candidate("nan", f64::NAN, 10), candidate("ok", 1.0, 10)];
    let selection = fit_to_budget(&candidates, 10);
    assert!(selection.total_tokens <= 10);
    assert_eq!(selection.included.len() + selection.excluded.len(), 2);
}

#[test]
fn many_equal_rank_candidates_keep_input_order() {
    let candidates: Vec<_> = (0..20)
        .map(|index| candidate(&format!("c{index:02}"), 2.0, 4))
        .collect();
    let selection = fit_to_budget(&candidates, 40);
    let expected: Vec<String> = (0..10).map(|index| format!("c{index:02}")).collect();
    assert_eq!(selection.included, expected);
    let excluded: Vec<&str> = selection
        .excluded
        .iter()
        .map(|(id, _)| id.as_str())
        .collect();
    assert_eq!(excluded.len(), 10);
    assert_eq!(excluded[0], "c10");
    assert_eq!(excluded[9], "c19");
}

#[test]
fn override_file_that_is_an_empty_object_keeps_the_builtins() {
    let dir = tempfile::tempdir().unwrap();
    let file = dir.path().join("limits.json");
    std::fs::write(&file, "{}").unwrap();
    let limits = ModelContextLimits::load_or_default(&file).unwrap();
    assert_eq!(limits, ModelContextLimits::default());
}

#[test]
fn override_file_with_wrong_value_types_is_a_parse_error() {
    let dir = tempfile::tempdir().unwrap();
    for body in [
        r#"["a", 1]"#,
        r#"{"Model": "lots"}"#,
        r#"{"Model": -5}"#,
        r#"{"Model": 1.5}"#,
        "",
    ] {
        let file = dir.path().join("limits.json");
        std::fs::write(&file, body).unwrap();
        let error = ModelContextLimits::load_or_default(&file).unwrap_err();
        let text = error.to_string();
        assert!(text.contains("is not a JSON object"), "{body}: {text}");
        assert!(text.contains("limits.json"), "{body}: {text}");
    }
}

#[test]
fn override_path_that_is_a_directory_is_a_read_error() {
    let dir = tempfile::tempdir().unwrap();
    let error = ModelContextLimits::load_or_default(dir.path()).unwrap_err();
    assert!(error.to_string().contains("could not read"), "{}", error);
}

#[test]
fn iteration_is_in_key_order_and_covers_every_entry() {
    let limits = ModelContextLimits::default();
    let names: Vec<&str> = limits.iter().map(|(name, _)| name).collect();
    let mut sorted = names.clone();
    sorted.sort_unstable();
    assert_eq!(names, sorted);
    assert_eq!(names.len(), limits.len());
    assert!(!limits.is_empty());
}
