//! The name of a session's branch, and of its worktree folders.

const PREFIX: &str = "calin/";
const MAX_SLUG: usize = 40;
const ID_CHARS: usize = 6;

/// The branch a session works on, in every repo it is attached to:
/// `calin/<slug>-<last 6 characters of the id, lowercased>`.
///
/// The slug is the title reduced to lowercase ASCII letters and digits, with
/// every run of anything else turned into one hyphen, cut to 40 characters.
/// A title with nothing usable gives `session`. Only letters and digits of the
/// id are used, so the result is a valid ref name whatever the input.
pub fn session_branch_name(title: &str, session_id: &str) -> String {
    let id = id_chars(session_id);
    with_suffix(
        &format!("{PREFIX}{}", slug(title)),
        &id[id.len().saturating_sub(ID_CHARS)..],
    )
}

/// True when `branch` is a name [`session_branch_name`] gives for this
/// session, whatever title it was given then: `calin/<slug>-<the id's last
/// six characters>`. A session started from a pull request works on that
/// pull request's branch, which is never one (workspace spec, section 2,
/// "Cleaning up merged work").
pub fn is_session_branch(branch: &str, session_id: &str) -> bool {
    let id = id_chars(session_id);
    let suffix = &id[id.len().saturating_sub(ID_CHARS)..];
    let Some(rest) = branch.strip_prefix(PREFIX) else {
        return false;
    };
    let Some(slug) = rest.strip_suffix(suffix).and_then(|s| s.strip_suffix('-')) else {
        return false;
    };
    !suffix.is_empty()
        && !slug.is_empty()
        && slug
            .chars()
            .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-')
}

/// The folder of the session's worktree inside a repo's `.worktrees/`
/// (workspace spec, section 2): `<slug>-<the whole id, lowercased>`, only
/// `a-z`, `0-9` and `-`. The whole id, not six characters of it: two
/// sessions never share a folder, even when their branch names collide.
pub fn session_folder_name(title: &str, session_id: &str) -> String {
    with_suffix(&slug(title), &id_chars(session_id))
}

/// The end of the session's folder names: `-<the whole id, lowercased>`.
pub fn session_folder_suffix(session_id: &str) -> String {
    with_suffix("", &id_chars(session_id))
}

fn slug(title: &str) -> String {
    let mut slug = String::with_capacity(MAX_SLUG);
    for c in title.chars() {
        if slug.len() == MAX_SLUG {
            break;
        }
        if c.is_ascii_alphanumeric() {
            slug.push(c.to_ascii_lowercase());
        } else if !slug.is_empty() && !slug.ends_with('-') {
            slug.push('-');
        }
    }
    match slug.trim_end_matches('-') {
        "" => "session".to_owned(),
        slug => slug.to_owned(),
    }
}

/// The id's letters and digits, lowercased.
fn id_chars(session_id: &str) -> String {
    session_id
        .chars()
        .filter(char::is_ascii_alphanumeric)
        .map(|c| c.to_ascii_lowercase())
        .collect()
}

fn with_suffix(base: &str, suffix: &str) -> String {
    if suffix.is_empty() {
        base.to_owned()
    } else {
        format!("{base}-{suffix}")
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::testing::{Sandbox, git_ok};

    const ID: &str = "01KB2M5S7Q9ZC4X8HVTPA3DWEN";

    #[test]
    fn a_folder_name_holds_the_whole_id_so_two_sessions_never_share_one() {
        assert_eq!(
            session_folder_name("Fix the login bug", ID),
            "fix-the-login-bug-01kb2m5s7q9zc4x8hvtpa3dwen"
        );
        // Same title, same last six characters: same branch name, two folders.
        let other = "01KB2M5S7Q9ZC4X8HVTPA3DWEN".replace("01KB", "01KC");
        assert_eq!(
            session_branch_name("x", ID),
            session_branch_name("x", &other)
        );
        assert_ne!(
            session_folder_name("x", ID),
            session_folder_name("x", &other)
        );
        assert!(session_folder_name("x", ID).ends_with(&session_folder_suffix(ID)));
    }

    #[test]
    fn slugs() {
        let name = |title| session_branch_name(title, ID);
        assert_eq!(name("Fix the login bug"), "calin/fix-the-login-bug-a3dwen");
        assert_eq!(name("  Fix -- the   bug!! "), "calin/fix-the-bug-a3dwen");
        assert_eq!(name(""), "calin/session-a3dwen");
        assert_eq!(name("?!... ///"), "calin/session-a3dwen");
        assert_eq!(
            name("Ünïcödé café ☕ naïve"),
            "calin/n-c-d-caf-na-ve-a3dwen"
        );
        assert_eq!(name("日本語のタイトル"), "calin/session-a3dwen");
        assert_eq!(name("feat/api: add v2"), "calin/feat-api-add-v2-a3dwen");
        assert_eq!(name("...hidden.lock"), "calin/hidden-lock-a3dwen");
    }

    #[test]
    fn slug_is_at_most_40_characters_and_never_ends_with_a_hyphen() {
        let long = session_branch_name(&"abcdefghi ".repeat(20), ID);
        let slug = long
            .strip_prefix("calin/")
            .and_then(|rest| rest.strip_suffix("-a3dwen"))
            .unwrap();
        // Cut at 40 lands on a hyphen here, which is then dropped.
        assert_eq!(slug, "abcdefghi-abcdefghi-abcdefghi-abcdefghi");
        assert_eq!(session_branch_name(&"x".repeat(200), ID).len(), 6 + 40 + 7);
    }

    #[test]
    fn a_session_branch_is_known_by_its_prefix_and_the_ids_end_whatever_the_title() {
        for title in ["Fix the login bug", "", "日本語", &"long ".repeat(30)] {
            assert!(is_session_branch(&session_branch_name(title, ID), ID));
        }
        // Another session's, a pull request's own branch, and look-alikes.
        let other = ID.replace("A3DWEN", "B3DWEN");
        for branch in [
            session_branch_name("x", &other).as_str(),
            "feature/login",
            "main",
            "calin/a3dwen",
            "calin/-a3dwen",
            "calin/x-a3dwenx",
            "calin/X-a3dwen",
            "calin/x/y-a3dwen",
            "x-a3dwen",
            "",
        ] {
            assert!(!is_session_branch(branch, ID), "{branch:?}");
        }
        assert!(!is_session_branch("calin/x", ""));
    }

    #[test]
    fn id_suffix() {
        assert_eq!(session_branch_name("t", "AbC"), "calin/t-abc");
        assert_eq!(session_branch_name("t", ""), "calin/t");
        assert_eq!(session_branch_name("t", "../~^:x y?"), "calin/t-xy");
        assert_eq!(
            session_branch_name("t", "7c9e6679-7425-40de-944b-e07fc1f90ae7"),
            "calin/t-f90ae7"
        );
    }

    #[test]
    fn every_name_is_a_valid_ref() {
        let sandbox = Sandbox::new();
        let titles = [
            "",
            " ",
            "?!...",
            ".",
            "..",
            ".hidden",
            "...leading dots",
            "trailing.lock",
            "a/b/c",
            "/leading/slash/",
            "back\\slash",
            "-leading-hyphen",
            "@{-1}",
            "HEAD",
            "tilde~caret^colon:",
            "tab\tand\nnewline",
            "Ünïcödé",
            "日本語",
            "emoji 🚀 launch",
            "a..b",
            "x.lock",
            &"very long title ".repeat(30),
        ];
        for title in titles {
            for id in [ID, "", "-", "a/b..c"] {
                let name = session_branch_name(title, id);
                assert!(
                    git_ok(sandbox.path(), &["check-ref-format", "--branch", &name]),
                    "{title:?} / {id:?} gave the invalid branch name {name:?}"
                );
                let slug = name.strip_prefix("calin/").unwrap();
                assert!(
                    slug.chars()
                        .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-'),
                    "{name:?}"
                );
                assert!(!slug.contains("--") && !slug.starts_with('-') && !slug.ends_with('-'));
            }
        }
    }
}
