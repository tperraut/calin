//! The default branch as the clone records it, `refs/remotes/<remote>/HEAD`:
//! reading it again from the remote, or pointing it at another branch
//! (workspace spec, section 6, "A repo's default branch").

use std::collections::BTreeSet;
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

use crate::cmd::{Git, no_ssh_prompt, work_dir};
use crate::compare::branches_in;
use crate::delivery::{has_remote, local_ref};
use crate::error::{Error, Result};

/// Asks `remote` which branch is its default, fetches that branch into its
/// remote-tracking ref and records it. Returns its name. Local branches, tags
/// and the work tree are left alone, nothing is ever asked on a terminal, and
/// git is killed once all of it has run for `limit`.
///
/// [`Error::Conflict`] when there is no such remote or it names no default
/// branch; [`Error::Git`] with git's words when it cannot be reached.
pub fn refresh_default_branch(clone: &Path, remote: &str, limit: Duration) -> Result<String> {
    let dir = dir_with_remote(clone, remote)?;
    let deadline = Instant::now() + limit;
    let run = |git: Git| git.exec_until(deadline, limit)?.succeeded();
    let answer =
        run(no_ssh_prompt(Git::read(&dir)).args(["ls-remote", "--symref", remote, "HEAD"]))?;
    let branch = head_in(&String::from_utf8_lossy(&answer.stdout)).ok_or_else(|| {
        Error::Conflict(format!("{remote} does not say which branch is its default"))
    })?;
    let tracking = format!("refs/remotes/{remote}/{branch}");
    // git writes through a symbolic ref, to the branch it names.
    let symbolic = Git::read(&dir).args(["symbolic-ref", "--quiet", &tracking]);
    if symbolic.probe()?.is_some() {
        run(Git::write(&dir).args(["symbolic-ref", "--delete", &tracking]))?;
    }
    // An empty refmap: the fetch moves this ref alone, whatever
    // `remote.<name>.fetch` says.
    run(no_ssh_prompt(Git::write(&dir))
        .args(["fetch", "--no-tags", "--no-recurse-submodules", "--refmap="])
        .args([remote, &format!("+{}:{tracking}", local_ref(&branch)?)]))?;
    run(set_head(&dir, remote, &branch))?;
    Ok(branch)
}

/// Records `branch` as the default branch, until the next
/// [`refresh_default_branch`]. Only the clone changes. [`Error::NotFound`]
/// for anything [`remote_branches`] does not list.
pub fn set_default_branch(clone: &Path, remote: &str, branch: &str) -> Result<()> {
    let dir = dir_with_remote(clone, remote)?;
    if !remote_branches(&dir, remote)?.contains(branch) {
        return Err(Error::NotFound(format!(
            "branch {branch:?} on {remote}, as this clone last fetched it"
        )));
    }
    set_head(&dir, remote, branch).run().map(drop)
}

/// The branches of `remote` the clone has fetched, by name. Asks no network.
pub fn remote_branches(clone: &Path, remote: &str) -> Result<BTreeSet<String>> {
    let dir = dir_with_remote(clone, remote)?;
    branches_in(&dir, &[&format!("refs/remotes/{remote}/")])
}

fn dir_with_remote(clone: &Path, remote: &str) -> Result<PathBuf> {
    let dir = work_dir(clone)?;
    if has_remote(&dir, remote)? {
        Ok(dir)
    } else {
        Err(Error::Conflict(format!(
            "this clone has no remote named {remote}, so its default branch is the one checked out"
        )))
    }
}

fn set_head(dir: &Path, remote: &str, branch: &str) -> Git {
    Git::write(dir).args(["remote", "set-head", remote, branch])
}

/// The branch in `ref: refs/heads/<branch>\tHEAD`, a line of `git ls-remote --symref`.
fn head_in(answer: &str) -> Option<String> {
    answer
        .lines()
        .filter_map(|line| line.strip_suffix("\tHEAD"))
        .find_map(|head| head.strip_prefix("ref: refs/heads/"))
        .map(str::to_owned)
}

#[cfg(test)]
mod tests {
    use std::path::PathBuf;
    use std::time::Instant;

    use super::*;
    use crate::default_branch;
    use crate::error::Error;
    use crate::testing::{Sandbox, commit_all, git, write, write_executable};

    const LIMIT: Duration = Duration::from_secs(30);

    fn current(clone: &Path) -> Option<String> {
        default_branch(clone, "origin").unwrap()
    }

    /// Makes `branch`, with a commit of its own, the default of `remote`.
    fn move_default(sandbox: &Sandbox, remote: &Path, branch: &str) -> String {
        let other = sandbox.path().join("other");
        git(
            sandbox.path(),
            &["clone", "-q", remote.to_str().unwrap(), "other"],
        );
        git(&other, &["checkout", "-q", "-b", branch]);
        write(&other, "new.txt", "n\n");
        let tip = commit_all(&other, "on the new default");
        git(&other, &["push", "-q", "origin", "HEAD"]);
        git(
            remote,
            &["symbolic-ref", "HEAD", &format!("refs/heads/{branch}")],
        );
        tip
    }

    /// What a refresh must leave alone: the local branches, what is checked
    /// out, and the files.
    fn local_state(clone: &Path) -> [String; 3] {
        [
            git(clone, &["for-each-ref", "refs/heads", "refs/tags"]),
            git(clone, &["symbolic-ref", "HEAD"]),
            git(clone, &["status", "--porcelain"]),
        ]
    }

    #[test]
    fn a_refresh_follows_the_remote_to_a_branch_the_clone_never_fetched() {
        let sandbox = Sandbox::new();
        let (remote, clone) = sandbox.cloned();
        write(&clone, "README.md", "# edited\n");
        let before = local_state(&clone);
        let tip = move_default(&sandbox, &remote, "release/next");
        assert_eq!(current(&clone).as_deref(), Some("main"));

        let found = refresh_default_branch(&clone, "origin", LIMIT).unwrap();
        assert_eq!(found, "release/next");
        assert_eq!(current(&clone).as_deref(), Some("release/next"));
        assert_eq!(
            git(&clone, &["rev-parse", "refs/remotes/origin/release/next"]),
            tip
        );
        assert_eq!(local_state(&clone), before);
        // Again, with nothing to change.
        assert_eq!(
            refresh_default_branch(&clone, "origin", LIMIT).unwrap(),
            "release/next"
        );
    }

    fn advance_main(sandbox: &Sandbox, remote: &Path) -> String {
        let tip = move_default(sandbox, remote, "ahead");
        git(remote, &["update-ref", "refs/heads/main", &tip]);
        git(remote, &["symbolic-ref", "HEAD", "refs/heads/main"]);
        tip
    }

    #[test]
    fn a_refresh_ignores_other_places_the_clone_fetches_the_branch_to() {
        let sandbox = Sandbox::new();
        let (remote, clone) = sandbox.cloned();
        for place in ["refs/heads/main", "refs/tags/kept"] {
            let mapping = format!("+refs/heads/main:{place}");
            git(
                &clone,
                &["config", "--add", "remote.origin.fetch", &mapping],
            );
        }
        git(&clone, &["tag", "kept"]);
        write(&clone, "mine.txt", "m\n");
        commit_all(&clone, "unpushed");
        git(&clone, &["checkout", "-q", "-b", "feature"]);
        let before = local_state(&clone);
        let tip = advance_main(&sandbox, &remote);

        refresh_default_branch(&clone, "origin", LIMIT).unwrap();
        assert_eq!(local_state(&clone), before);
        assert_eq!(git(&clone, &["rev-parse", "refs/remotes/origin/main"]), tip);
    }

    #[test]
    fn a_refresh_never_writes_through_a_tracking_ref_that_names_a_local_branch() {
        let sandbox = Sandbox::new();
        let (remote, clone) = sandbox.cloned();
        git(
            &clone,
            &[
                "symbolic-ref",
                "refs/remotes/origin/main",
                "refs/heads/main",
            ],
        );
        let before = local_state(&clone);
        let tip = advance_main(&sandbox, &remote);

        refresh_default_branch(&clone, "origin", LIMIT).unwrap();
        assert_eq!(local_state(&clone), before);
        assert_eq!(git(&clone, &["rev-parse", "refs/remotes/origin/main"]), tip);
        assert_eq!(current(&clone).as_deref(), Some("main"));
    }

    #[test]
    fn a_refresh_records_what_it_fetched_when_the_remote_moves_meanwhile() {
        let sandbox = Sandbox::new();
        let (remote, clone) = sandbox.cloned();
        let tip = move_default(&sandbox, &remote, "ahead");
        git(&remote, &["symbolic-ref", "HEAD", "refs/heads/main"]);
        let asked = sandbox.path().join("asked");
        let moving = sandbox.path().join("moving");
        write_executable(
            &moving,
            &format!(
                "#!/bin/sh\nif [ -e '{asked}' ]; then\n  git -C '{remote}' update-ref refs/heads/main {tip}\nfi\ntouch '{asked}'\nexec git-upload-pack \"$@\"\n",
                asked = asked.display(),
                remote = remote.display(),
            ),
        );
        git(
            &clone,
            &[
                "config",
                "remote.origin.uploadpack",
                moving.to_str().unwrap(),
            ],
        );
        refresh_default_branch(&clone, "origin", LIMIT).unwrap();
        assert_eq!(git(&clone, &["rev-parse", "refs/remotes/origin/main"]), tip);
    }

    #[test]
    fn a_branch_whose_name_starts_with_a_plus_is_a_branch_like_any_other() {
        let sandbox = Sandbox::new();
        let (remote, clone) = sandbox.cloned();
        let tip = move_default(&sandbox, &remote, "+next");
        assert_eq!(
            refresh_default_branch(&clone, "origin", LIMIT).unwrap(),
            "+next"
        );
        assert!(remote_branches(&clone, "origin").unwrap().contains("+next"));
        assert_eq!(
            crate::task_start_point(&clone, "origin", "calin/s").unwrap(),
            Some(tip)
        );
        set_default_branch(&clone, "origin", "main").unwrap();
        set_default_branch(&clone, "origin", "+next").unwrap();
        assert_eq!(current(&clone).as_deref(), Some("+next"));
    }

    #[test]
    fn a_refresh_replaces_a_choice_and_finds_a_missing_head() {
        let sandbox = Sandbox::new();
        let (_, clone) = sandbox.cloned();
        git(&clone, &["checkout", "-q", "-b", "dev"]);
        git(&clone, &["push", "-q", "origin", "dev"]);
        set_default_branch(&clone, "origin", "dev").unwrap();
        assert_eq!(current(&clone).as_deref(), Some("dev"));
        refresh_default_branch(&clone, "origin", LIMIT).unwrap();
        assert_eq!(current(&clone).as_deref(), Some("main"));

        git(&clone, &["remote", "set-head", "origin", "--delete"]);
        assert_eq!(current(&clone).as_deref(), Some("dev"));
        refresh_default_branch(&clone, "origin", LIMIT).unwrap();
        assert_eq!(current(&clone).as_deref(), Some("main"));
    }

    #[test]
    fn every_branch_offered_can_be_set_and_nothing_else() {
        let sandbox = Sandbox::new();
        let (_, clone) = sandbox.cloned();
        git(&clone, &["push", "-q", "origin", "main:dev"]);
        git(&clone, &["branch", "only-here"]);
        let offered = remote_branches(&clone, "origin").unwrap();
        assert_eq!(
            offered.iter().map(String::as_str).collect::<Vec<_>>(),
            ["dev", "main"]
        );
        for branch in &offered {
            set_default_branch(&clone, "origin", branch).unwrap();
            assert_eq!(current(&clone).as_ref(), Some(branch));
        }

        for refused in [
            "only-here",
            "nope",
            "HEAD",
            "",
            "--delete",
            "-d",
            "origin/dev",
            "refs/heads/dev",
            "dev\n",
            "../dev",
        ] {
            let err = set_default_branch(&clone, "origin", refused).unwrap_err();
            assert!(matches!(err, Error::NotFound(_)), "{refused:?}: {err:?}");
        }
        assert_eq!(current(&clone).as_deref(), Some("main"));
    }

    #[test]
    fn a_clone_with_no_remote_is_told_so() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("repo");
        let no_remote = |result: Result<()>| {
            let err = result.unwrap_err();
            assert!(
                matches!(&err, Error::Conflict(why) if why.contains("no remote named origin")),
                "{err:?}"
            );
        };
        no_remote(refresh_default_branch(&repo, "origin", LIMIT).map(drop));
        no_remote(set_default_branch(&repo, "origin", "main"));
        no_remote(remote_branches(&repo, "origin").map(drop));
    }

    #[test]
    fn a_remote_that_names_no_default_branch_changes_nothing() {
        let sandbox = Sandbox::new();
        let (remote, clone) = sandbox.cloned();
        let tip = git(&remote, &["rev-parse", "HEAD"]);
        git(&remote, &["update-ref", "--no-deref", "HEAD", &tip]);
        let err = refresh_default_branch(&clone, "origin", LIMIT).unwrap_err();
        assert!(matches!(err, Error::Conflict(_)), "{err:?}");
        assert_eq!(current(&clone).as_deref(), Some("main"));

        std::fs::remove_dir_all(&remote).unwrap();
        let err = refresh_default_branch(&clone, "origin", LIMIT).unwrap_err();
        assert!(matches!(err, Error::Git { .. }), "{err:?}");
        assert_eq!(current(&clone).as_deref(), Some("main"));
    }

    #[test]
    fn a_remote_that_never_answers_is_given_up_at_the_limit() {
        let sandbox = Sandbox::new();
        let (_, clone) = sandbox.cloned();
        let stuck: PathBuf = sandbox.path().join("stuck");
        write_executable(&stuck, "#!/bin/sh\nsleep 60\n");
        git(
            &clone,
            &[
                "config",
                "remote.origin.uploadpack",
                stuck.to_str().unwrap(),
            ],
        );
        let started = Instant::now();
        let limit = Duration::from_millis(300);
        let err = refresh_default_branch(&clone, "origin", limit).unwrap_err();
        assert!(err.to_string().contains("timed out after 300 ms"), "{err}");
        assert!(started.elapsed() < Duration::from_secs(20));
        assert_eq!(current(&clone).as_deref(), Some("main"));
    }

    #[test]
    fn a_hook_that_never_ends_is_given_up_at_the_limit_while_the_choice_is_recorded() {
        let sandbox = Sandbox::new();
        let (_, clone) = sandbox.cloned();
        write_executable(
            &clone.join(".git/hooks/reference-transaction"),
            "#!/bin/sh\nif grep -q refs/remotes/origin/HEAD; then sleep 5; fi\n",
        );
        let started = Instant::now();
        let limit = Duration::from_secs(2);
        let err = refresh_default_branch(&clone, "origin", limit).unwrap_err();
        assert!(
            err.to_string().contains("timed out after 2 seconds"),
            "{err}"
        );
        assert!(started.elapsed() < Duration::from_secs(4));
    }
}
