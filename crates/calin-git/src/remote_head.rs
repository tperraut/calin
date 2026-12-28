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
    let full_ref = local_ref(&branch)?;
    run(no_ssh_prompt(Git::write(&dir))
        .args(["fetch", "--no-tags", "--no-recurse-submodules", remote])
        .arg(format!("+{full_ref}:refs/remotes/{remote}/{branch}")))?;
    set_head(&dir, remote, &branch)?;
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
    set_head(&dir, remote, branch)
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

fn set_head(dir: &Path, remote: &str, branch: &str) -> Result<()> {
    Git::write(dir)
        .args(["remote", "set-head", remote, branch])
        .run()
        .map(drop)
}

/// The branch in `ref: refs/heads/<branch>\tHEAD`, a line of `git ls-remote --symref`.
fn head_in(answer: &str) -> Option<String> {
    answer
        .lines()
        .filter_map(|line| line.strip_prefix("ref: refs/heads/"))
        .find_map(|line| line.strip_suffix("\tHEAD"))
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
        git(&other, &["push", "-q", "origin", branch]);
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
}
