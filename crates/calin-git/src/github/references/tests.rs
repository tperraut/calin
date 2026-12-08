use super::*;

const OWN: &str = "pony-lab/pony-chaser-app";

fn refer(number: u32, title: &str, body: &str) -> Vec<(String, u32)> {
    of(Some(OWN), number, Vec::new(), title, body)
}

fn of(
    repository: Option<&str>,
    number: u32,
    closing: Vec<IssueReference>,
    title: &str,
    body: &str,
) -> Vec<(String, u32)> {
    issue_references(repository, number, closing, title, body)
        .into_iter()
        .map(|one| (one.repository, one.number))
        .collect()
}

fn own(number: u32) -> (String, u32) {
    (OWN.to_owned(), number)
}

#[test]
fn a_closing_word_in_the_body_and_a_number_in_the_title_name_the_issue_once() {
    let found = refer(
        174,
        "fix(ops): logout button size and repair card wording #173",
        "Closes #173\n\nMore text.",
    );
    assert_eq!(found, [own(173)]);
}

#[test]
fn a_number_in_the_title_counts_without_a_keyword() {
    assert_eq!(
        refer(10696, "feat(hint): show a hint #9977", ""),
        [own(9977)]
    );
}

#[test]
fn a_reference_to_another_repository_keeps_its_repository() {
    let found = refer(
        129,
        "fix(data): drop the stale rows pony-lab/pony-core#9737",
        "",
    );
    assert_eq!(found, [("pony-lab/pony-core".to_owned(), 9737)]);
}

#[test]
fn every_closing_word_in_any_case_with_an_optional_colon_counts() {
    for word in [
        "close", "closes", "closed", "fix", "fixes", "fixed", "resolve", "resolves", "resolved",
        "CLOSES", "Fixes", "rEsOlVeD",
    ] {
        assert_eq!(refer(1, "t", &format!("{word} #5")), [own(5)], "{word}");
        assert_eq!(refer(1, "t", &format!("{word}: #5")), [own(5)], "{word}:");
    }
}

#[test]
fn several_references_after_one_word_count_when_commas_separate_them() {
    let found = refer(
        1,
        "t",
        "Closes #2, #3,owner/repo#4, https://github.com/o/r/issues/5.",
    );
    assert_eq!(
        found,
        [
            own(2),
            own(3),
            ("owner/repo".to_owned(), 4),
            ("o/r".to_owned(), 5)
        ]
    );
}

#[test]
fn an_issue_link_after_a_closing_word_counts_and_a_bare_one_does_not() {
    assert_eq!(
        refer(
            1,
            "t",
            "Fixes https://github.com/pony-lab/pony-core/issues/9737#issuecomment-1"
        ),
        [("pony-lab/pony-core".to_owned(), 9737)]
    );
    assert_eq!(
        refer(1, "t", "See https://github.com/o/r/issues/5"),
        Vec::<(String, u32)>::new()
    );
    assert_eq!(
        refer(1, "t", "Closes https://github.com/o/r/pull/5"),
        Vec::<(String, u32)>::new()
    );
}

#[test]
fn a_number_in_the_body_without_a_closing_word_does_not_count() {
    assert!(refer(1, "t", "Related to #5 and see #6").is_empty());
}

#[test]
fn a_second_number_after_something_else_than_a_comma_does_not_count() {
    assert_eq!(refer(1, "t", "Closes #2 and #3"), [own(2)]);
}

#[test]
fn a_word_that_only_contains_a_closing_word_does_not_count() {
    assert!(refer(1, "t", "prefix #2, closer #3, fixture #4, unfixed #5").is_empty());
}

#[test]
fn markdown_code_spans_are_not_special() {
    assert_eq!(refer(1, "Fix `#7`", "Closes `#8`"), [own(7)]);
}

#[test]
fn a_number_inside_a_word_or_a_link_fragment_does_not_count() {
    assert!(refer(1, "abc#12 and x/y/z#13 and a_b#14", "Closes abc#15").is_empty());
    assert!(refer(1, "see https://example.com/page#12 and /docs#13", "").is_empty());
    assert!(refer(1, "https://github.com/o/r#12", "").is_empty());
    assert!(refer(1, "&#39; entity", "").is_empty());
}

#[test]
fn a_colour_or_a_number_followed_by_letters_does_not_count() {
    assert!(refer(1, "make it #fff and #a1b2c3", "Closes #fff").is_empty());
    assert!(refer(1, "#12abc and #0 and #1234567890", "").is_empty());
}

#[test]
fn a_reference_next_to_punctuation_counts() {
    assert_eq!(refer(1, "(#5) [#6]: #7.", ""), [own(5), own(6), own(7)]);
}

#[test]
fn the_pull_request_never_refers_to_itself_but_may_to_that_number_elsewhere() {
    let found = refer(
        174,
        "t #174 other-org/other#174 PONY-LAB/PONY-CHASER-APP#174",
        "",
    );
    assert_eq!(found, [("other-org/other".to_owned(), 174)]);
}

#[test]
fn github_references_the_body_and_the_title_are_merged_each_once() {
    let closing = vec![
        IssueReference {
            repository: "Pony-Lab/Pony-Chaser-App".to_owned(),
            number: 173,
        },
        IssueReference {
            repository: "pony-lab/pony-core".to_owned(),
            number: 9,
        },
    ];
    let found = of(Some(OWN), 174, closing, "t #173 #8", "Fixes #8, #7");
    assert_eq!(
        found,
        [
            ("Pony-Lab/Pony-Chaser-App".to_owned(), 173),
            ("pony-lab/pony-core".to_owned(), 9),
            own(8),
            own(7),
        ]
    );
}

#[test]
fn without_a_known_repository_only_named_references_count() {
    let found = of(None, 1, Vec::new(), "t #5 o/r#6", "Closes #7");
    assert_eq!(found, [("o/r".to_owned(), 6)]);
}

#[test]
fn the_references_kept_are_capped() {
    let body = (1..=50)
        .map(|n| format!("#{n}"))
        .collect::<Vec<_>>()
        .join(", ");
    let found = refer(99, "t", &format!("Closes {body}"));
    assert_eq!(found.len(), MAX_REFERENCES);
    assert_eq!(found[0], own(1));
}

#[test]
fn text_with_other_scripts_and_odd_bytes_is_read_without_panicking() {
    assert_eq!(refer(1, "é #5 日本 #6é", "Closes é #7"), [own(5)]);
    assert!(refer(1, "", "").is_empty());
}
