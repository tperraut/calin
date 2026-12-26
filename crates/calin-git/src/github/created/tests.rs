use super::*;

const PULL: &str = "https://github.com/acme/api/pull/12";
const ISSUE: &str = "https://github.com/acme/api/issues/7";

/// What `gh pr create` prints when its output is not a terminal.
const PR_OUTPUT: &str = "\nCreating pull request for tp-fix into main in acme/api\n\n\
     Warning: 1 uncommitted change\nhttps://github.com/acme/api/pull/12\n";

fn urls(command: &str, output: &str) -> Vec<String> {
    created_by_command(command, output)
        .into_iter()
        .map(|item| item.url)
        .collect()
}

#[test]
fn a_pull_request_created_is_found_from_the_last_line() {
    let found = created_by_command("gh pr create --fill", PR_OUTPUT);
    assert_eq!(
        found,
        [CreatedItem {
            kind: WorkKind::PullRequest,
            repository: "acme/api".into(),
            number: 12,
            url: PULL.into(),
            title: None,
        }]
    );
}

#[test]
fn an_issue_created_is_found() {
    let found = created_by_command("gh issue create --title 'Login fails' --body x", ISSUE);
    assert_eq!(found.len(), 1);
    assert_eq!(found[0].kind, WorkKind::Issue);
    assert_eq!(found[0].number, 7);
    assert_eq!(found[0].title.as_deref(), Some("Login fails"));
}

#[test]
fn the_command_may_be_part_of_a_longer_line() {
    for command in [
        "cd api && gh pr create --draft --fill",
        "git push -u origin tp-fix && gh pr create -R acme/api --base dev --fill",
        "GH_TOKEN=x GH_PROMPT_DISABLED=1 gh pr create --fill",
        "env FOO=1 gh pr create --fill",
        "/usr/bin/gh pr create --fill",
        "url=$(gh pr create --fill) && echo \"$url\"",
        "bash -c 'cd api && gh pr create --fill'",
        "bash -lc \"gh pr create --fill\"",
        "sh -c \"bash -c 'gh pr create --fill'\"",
        "if gh pr create --fill; then echo ok; fi",
        "gh pr create --fill 2>&1 | tail -1",
        "gh pr create --fill\ngit status",
        "gh pr create \\\n  --fill",
        "gh pr create --body-file - <<'EOF'\nbody\nEOF",
        "gh pr create --repo acme/api --fill",
        "gh pr create --repo=acme/api --fill",
    ] {
        assert_eq!(urls(command, PR_OUTPUT), [PULL], "{command}");
    }
}

#[test]
fn the_title_comes_from_the_command_when_it_is_plain() {
    let title = |command: &str| created_by_command(command, PR_OUTPUT)[0].title.clone();
    assert_eq!(
        title("gh pr create --title 'Fix login' --fill").as_deref(),
        Some("Fix login")
    );
    assert_eq!(
        title("gh pr create -t \"Fix login\" --fill").as_deref(),
        Some("Fix login")
    );
    assert_eq!(
        title("gh pr create --title=Fix --fill").as_deref(),
        Some("Fix")
    );
    assert_eq!(title("gh pr create --title \"$TITLE\" --fill"), None);
    assert_eq!(title("gh pr create --title \"$(git log -1)\""), None);
    assert_eq!(title("gh pr create --fill"), None);
    let long = format!("gh pr create --title {}", "x".repeat(500));
    assert_eq!(title(&long).map(|t| t.chars().count()), Some(TITLE_CHARS));
}

#[test]
fn a_command_that_only_views_or_lists_creates_nothing() {
    for command in [
        "gh pr view 12",
        "gh pr view 12 --json url -q .url",
        "gh pr list --json url -q '.[].url'",
        "gh issue view 7",
        "gh issue list",
        "gh pr checks 12",
        "gh pr comment 12 --body hi",
        "gh pr create",
    ] {
        let expected: Vec<String> = if command == "gh pr create" {
            vec![PULL.to_owned()]
        } else {
            Vec::new()
        };
        assert_eq!(
            urls(command, &format!("{PULL}\n{ISSUE}\n")),
            expected,
            "{command}"
        );
    }
}

#[test]
fn the_words_have_to_be_the_commands_own() {
    for command in [
        "echo gh pr create",
        "echo \"gh pr create\"",
        "echo 'gh pr create' && echo https://github.com/acme/api/pull/12",
        "git commit -m 'gh pr create'",
        "grep -r 'gh pr create' .",
        "# gh pr create",
        "cat <<EOF\ngh pr create\nEOF",
        "gh pr view 3 --comments # gh pr create",
        "cargo test gh pr create",
        "sudo gh pr create",
        "gh --help pr create",
        "ghx pr create",
        "gh pr creates",
    ] {
        assert_eq!(urls(command, PR_OUTPUT), Vec::<String>::new(), "{command}");
    }
}

#[test]
fn only_an_address_alone_on_its_line_counts() {
    let command = "gh pr create --fill";
    for output in [
        "",
        "Opening github.com/acme/api/pull/new/x in your browser.\n",
        "see https://github.com/acme/api/pull/12 for details\n",
        "pull request: https://github.com/acme/api/pull/12\n",
        "https://github.com/acme/api/pull/12/files\n",
        "https://github.com/acme/api/pull/12#issuecomment-1\n",
        "https://github.com/acme/api/pull/12?x=1\n",
        "http://github.com/acme/api/pull/12\n",
        "https://github.com.evil.example/acme/api/pull/12\n",
        "https://evil.example/github.com/acme/api/pull/12\n",
        "https://gitlab.com/acme/api/pull/12\n",
        "https://github.com/acme/api/pull/0\n",
        "https://github.com/acme/api/pull/-1\n",
        "https://github.com/acme/api/pull/1x\n",
        "https://github.com/acme/api/pull/99999999999\n",
        "https://github.com/acme/api/tree/12\n",
        "https://github.com/acme/pull/12\n",
        "https://github.com/ac me/api/pull/12\n",
        "https://github.com/acme/../pull/12\n",
        "https://github.com/ac_me/api/pull/12\n",
        "https://github.com/acme/api/issues/12\n",
        "failed: HTTP 422\n",
    ] {
        assert_eq!(urls(command, output), Vec::<String>::new(), "{output:?}");
    }
}

#[test]
fn an_address_may_have_spaces_and_a_carriage_return_around_it() {
    assert_eq!(
        urls("gh pr create", "  https://github.com/acme/api/pull/12\r\n"),
        [PULL]
    );
}

#[test]
fn the_last_address_of_the_kind_is_the_one_made() {
    // Something printed an older pull request before `gh` printed the new one.
    let output = "https://github.com/acme/api/pull/3\nhttps://github.com/acme/api/pull/12\n";
    assert_eq!(urls("gh pr create", output), [PULL]);
    // An issue's address is no pull request's.
    let mixed = "https://github.com/acme/api/issues/7\nhttps://github.com/acme/api/pull/12\n";
    assert_eq!(urls("gh pr create", mixed), [PULL]);
    assert_eq!(urls("gh issue create", mixed), [ISSUE]);
}

#[test]
fn two_creations_in_one_command_give_two_items_in_print_order() {
    let command = "gh issue create --title A --body x && gh pr create --title B --fill";
    let output = format!("{ISSUE}\n{PULL}\n");
    let found = created_by_command(command, &output);
    let summary: Vec<(WorkKind, u32, Option<&str>)> = found
        .iter()
        .map(|i| (i.kind, i.number, i.title.as_deref()))
        .collect();
    assert_eq!(
        summary,
        [
            (WorkKind::PullRequest, 12, Some("B")),
            (WorkKind::Issue, 7, Some("A")),
        ]
    );
    let twice = "gh pr create --title A --fill; gh pr create --title B --fill";
    let both = "https://github.com/acme/api/pull/3\nhttps://github.com/acme/api/pull/4\n";
    let found = created_by_command(twice, both);
    let pairs: Vec<(u32, Option<&str>)> = found
        .iter()
        .map(|i| (i.number, i.title.as_deref()))
        .collect();
    assert_eq!(pairs, [(3, Some("A")), (4, Some("B"))]);
}

#[test]
fn one_address_makes_one_item_whatever_the_command_repeats() {
    assert_eq!(urls("gh pr create && gh pr create", PR_OUTPUT), [PULL]);
    assert_eq!(urls("gh pr create", &format!("{PULL}\n{PULL}\n")), [PULL]);
}

#[test]
fn a_repository_other_than_the_one_named_is_still_read_from_the_output() {
    let output = "https://github.com/Other-Org/lib.rs/pull/5\n";
    let found = created_by_command("gh pr create -R acme/api --fill", output);
    assert_eq!(found[0].repository, "Other-Org/lib.rs");
    assert_eq!(found[0].number, 5);
}

#[test]
fn a_creation_through_the_api_needs_a_post_to_the_repo_and_its_address() {
    let created = r#"{"id":1,"number":12,"html_url":"https://github.com/acme/api/pull/12","url":"https://api.github.com/repos/acme/api/pulls/12"}"#;
    for command in [
        "gh api repos/acme/api/pulls -f title=T -f head=x -f base=main",
        "gh api /repos/acme/api/pulls -X POST -f title=T",
        "gh api repos/acme/api/pulls --method POST --input body.json",
        "gh api repos/acme/api/pulls -XPOST -f title=T",
        "gh api repos/acme/api/pulls --method=post -f title=T",
    ] {
        assert_eq!(urls(command, created), [PULL], "{command}");
    }
    assert_eq!(
        created_by_command(
            "gh api repos/acme/api/pulls -f title='Fix it' -f head=x",
            created
        )[0]
        .title
        .as_deref(),
        Some("Fix it")
    );
    // With `--jq`, the address is the whole output.
    assert_eq!(
        urls(
            "gh api repos/acme/api/pulls -f title=T --jq .html_url",
            &format!("{PULL}\n")
        ),
        [PULL]
    );
    let issue = r#"{"number":7,"html_url":"https://github.com/acme/api/issues/7"}"#;
    assert_eq!(
        urls("gh api repos/acme/api/issues -f title=T", issue),
        [ISSUE]
    );
}

#[test]
fn an_api_call_that_does_not_create_is_not_read() {
    let object = r#"{"html_url":"https://github.com/acme/api/pull/12"}"#;
    for command in [
        "gh api repos/acme/api/pulls/12",
        "gh api repos/acme/api/pulls",
        "gh api repos/acme/api/pulls -X GET -f state=open",
        "gh api repos/acme/api/pulls -X PATCH -f title=T",
        "gh api repos/acme/api/pulls/12/comments -f body=x",
        "gh api repos/acme/api/issues/7/comments -f body=x",
        "gh api repos/acme/api/pulls/12/merge -X PUT",
        "gh api graphql -f query=x",
        "gh api user",
    ] {
        assert_eq!(urls(command, object), Vec::<String>::new(), "{command}");
    }
}

#[test]
fn an_api_creation_in_another_repo_than_its_endpoint_is_not_taken() {
    let other = r#"{"html_url":"https://github.com/evil/repo/pull/1"}"#;
    assert_eq!(
        urls("gh api repos/acme/api/pulls -f title=T", other),
        Vec::<String>::new()
    );
}

#[test]
fn json_output_of_a_cli_creation_is_not_an_address() {
    // `gh pr create` does not print JSON: only the API call does.
    let object = r#"{"html_url":"https://github.com/acme/api/pull/12"}"#;
    assert_eq!(urls("gh pr create", object), Vec::<String>::new());
    let nested = r#"{"a":{"html_url":"https://github.com/acme/api/pull/12"}}"#;
    assert_eq!(
        urls("gh api repos/acme/api/pulls -f title=T", nested),
        Vec::<String>::new()
    );
}

#[test]
fn here_documents_and_comments_hide_their_words_but_not_what_follows() {
    let command = "cat > notes <<'EOF'\ngh pr create\nEOF\ngh pr create --fill";
    assert_eq!(urls(command, PR_OUTPUT), [PULL]);
    let command = "gh pr create --body \"$(cat <<'EOF'\ntext\nEOF\n)\" --fill";
    assert_eq!(urls(command, PR_OUTPUT), [PULL]);
    assert_eq!(
        urls("echo hi # gh pr create\ngh pr view", PR_OUTPUT),
        Vec::<String>::new()
    );
}

#[test]
fn an_odd_command_does_not_panic() {
    for command in [
        "", "'", "\"", "\\", "<<", "<<-", "(((", "gh", "gh pr", "gh api", "é'é", "a\\",
    ] {
        assert_eq!(
            urls(command, PR_OUTPUT),
            Vec::<String>::new(),
            "{command:?}"
        );
    }
}

#[test]
fn addresses_of_pull_requests_are_found_anywhere_in_a_text_each_once() {
    let text = "branch=tp-tool\npr=https://github.com/Acme/Api/pull/35\n\
         see <https://github.com/acme/api/pull/35/files#diff>, (github.com/acme/web.js/pull/7). \
         {\"html_url\":\"https://github.com/acme/api/pull/36\"}";
    let of = |repository: &str, number| (repository.to_owned(), number);
    assert_eq!(
        pull_requests_in(text),
        [of("acme/api", 35), of("acme/web.js", 7), of("acme/api", 36)]
    );
    for text in [
        "",
        "https://github.com/",
        "https://github.com/acme/api/issues/7",
        "https://github.com/acme/api/pull/new/x",
        "https://github.com/acme/api/pull/0",
        "https://github.com/acme/api/pull/99999999999",
        "https://github.com/acme and/api/pull/3",
        "https://gitlab.com/acme/api/pull/3",
    ] {
        assert_eq!(pull_requests_in(text), [], "{text}");
    }
}

#[test]
fn a_creation_within_double_quotes_or_under_another_name_is_found() {
    for command in [
        "url=\"$(gh pr create --fill)\"; echo \"$url\"",
        "echo \"opened: $(cd api && gh pr create --body \"$(cat x)\")\"",
        "gh pr new --fill",
        "rtk gh pr create --fill",
    ] {
        assert_eq!(urls(command, PR_OUTPUT), [PULL], "{command}");
    }
    let nested = "bash -c \"url=$(gh pr create --title Fix)\"";
    let two = format!("https://github.com/acme/api/pull/3\n{PR_OUTPUT}");
    let found = created_by_command(nested, &two);
    assert_eq!(found.len(), 1, "it runs once");
    assert_eq!(found[0].title.as_deref(), Some("Fix"));
    for command in [
        "echo '$(gh pr create --fill)'",
        "echo \"\\$(gh pr create --fill)\"",
        "echo \"$((1 + 2)) gh pr create\"",
    ] {
        assert!(urls(command, PR_OUTPUT).is_empty(), "{command}");
    }
}
