//! The commit a session's changes are compared with when they are measured
//! against the branch a pull request targets, the way GitHub shows one: the
//! changes since the merge base of the target and the session's branch.
//!
//! Nothing here asks the network. The target is read from what the clone
//! already knows: `refs/remotes/<remote>/<target>` when it exists (the
//! freshest copy), else the local branch.

use std::collections::BTreeSet;
use std::path::Path;

use crate::cleanup::is_ancestor;
use crate::cmd::{Git, resolve_commit, work_dir};
use crate::delivery::{default_branch, local_ref};
use crate::error::Result;
use crate::repo::{checked_out_branch, remote_head_branch};

pub fn default_branch_tip(dir: &Path, remote: &str) -> Result<Option<String>> {
    let dir = work_dir(dir)?;
    let Some(default) = default_branch(&dir, remote)? else {
        return Ok(None);
    };
    target_commit(&dir, remote, &default)
}

/// The commit a new task's `branch` starts at: the tip of the default branch
/// the clone records for `remote` (workspace spec, section 2, "Where a task
/// starts"). A `branch` that exists was made by an attempt that was cut short
/// before any work, and keeps its commit. `None` when no default branch is
/// recorded or it has no commit.
pub fn task_start_point(dir: &Path, remote: &str, branch: &str) -> Result<Option<String>> {
    let dir = work_dir(dir)?;
    if let Some(made) = resolve_commit(&dir, &local_ref(branch)?)? {
        return Ok(Some(made));
    }
    let Some(default) = remote_head_branch(&dir, remote)? else {
        return Ok(None);
    };
    let Some(tip) = target_commit(&dir, remote, &default)? else {
        return Ok(None);
    };
    match resolve_commit(&dir, &local_ref(&default)?)? {
        Some(local) if is_ancestor(&dir, &tip, &local)? => Ok(Some(local)),
        _ => Ok(Some(tip)),
    }
}

pub(crate) fn target_commit(dir: &Path, remote: &str, target: &str) -> Result<Option<String>> {
    let Ok(local) = local_ref(target) else {
        return Ok(None);
    };
    match resolve_commit(dir, &format!("refs/remotes/{remote}/{target}"))? {
        Some(commit) => Ok(Some(commit)),
        None => resolve_commit(dir, &local),
    }
}

pub fn comparison_branches(dir: &Path, remote: &str) -> Result<BTreeSet<String>> {
    let dir = work_dir(dir)?;
    branches_in(&dir, &["refs/heads/", &format!("refs/remotes/{remote}/")])
}

/// The branches whose refs are under `prefixes`, each a full ref path ending in `/`.
pub(crate) fn branches_in(dir: &Path, prefixes: &[&str]) -> Result<BTreeSet<String>> {
    let refs = Git::read(dir)
        .args(["for-each-ref", "--format=%(refname)"])
        .args(prefixes)
        .run()?;
    Ok(refs
        .split(|byte| *byte == b'\n')
        .filter_map(|line| std::str::from_utf8(line).ok())
        .filter_map(|name| prefixes.iter().find_map(|prefix| name.strip_prefix(prefix)))
        .filter(|branch| *branch != "HEAD" && local_ref(branch).is_ok())
        .map(str::to_owned)
        .collect())
}

/// The session's side of a comparison.
#[derive(Clone, Copy, Debug)]
pub enum Tip<'a> {
    /// The `HEAD` of the work tree given: where the session's work is now.
    /// A detached `HEAD` has no answer.
    WorktreeHead,
    /// The tip of this local branch, read in the clone: the work of a session
    /// whose worktree was deleted.
    Branch(&'a str),
}

/// The merge base of the branch `target` and the session's side `tip`, to
/// measure the session's changes against.
///
/// `target` is untrusted (it comes from GitHub or from git): it only ever
/// reaches git as part of a full ref name, and a name git would read as an
/// option is refused. `None`, never an error, when there is nothing to
/// compare with: the target exists neither on `remote` nor locally, `tip` is
/// a detached `HEAD` or names no commit, or the two share no history.
pub fn target_merge_base(
    dir: &Path,
    remote: &str,
    target: &str,
    tip: Tip<'_>,
) -> Result<Option<String>> {
    let dir = work_dir(dir)?;
    let Some(target) = target_commit(&dir, remote, target)? else {
        return Ok(None);
    };
    let tip = match tip {
        Tip::WorktreeHead => {
            if checked_out_branch(&dir)?.is_none() {
                return Ok(None);
            }
            resolve_commit(&dir, "HEAD")?
        }
        Tip::Branch(branch) => match local_ref(branch) {
            Ok(full) => resolve_commit(&dir, &full)?,
            Err(_) => None,
        },
    };
    let Some(tip) = tip else {
        return Ok(None);
    };
    // Both are full commit ids, which git cannot read as an option.
    Git::read(&dir).args(["merge-base", &target, &tip]).probe()
}

#[cfg(test)]
mod tests {
    use std::path::PathBuf;

    use super::*;
    use crate::testing::{Sandbox, commit_all, git, write};
    use crate::{changes, create_worktree};

    /// A clone on `main` with a session worktree, `origin/main` recorded
    /// where `main` is, as after a fetch.
    fn session(sandbox: &Sandbox) -> (PathBuf, PathBuf, String) {
        let repo = sandbox.repo("repo");
        git(&repo, &["update-ref", "refs/remotes/origin/main", "main"]);
        let wt = create_worktree(&repo, &sandbox.path().join("wt"), "calin/s", None).unwrap();
        (repo, wt.path, wt.base_ref)
    }

    /// Lands a commit on `main` and on `origin/main`, as a merged pull request would.
    fn land(repo: &Path, file: &str) -> String {
        write(repo, file, "landed\n");
        let commit = commit_all(repo, "landed");
        git(repo, &["update-ref", "refs/remotes/origin/main", &commit]);
        commit
    }

    fn paths(dir: &Path, base: &str) -> Vec<String> {
        changes(dir, base)
            .unwrap()
            .into_iter()
            .map(|file| file.path)
            .collect()
    }

    #[test]
    fn commits_that_landed_on_the_target_after_the_start_are_not_changes() {
        let sandbox = Sandbox::new();
        let (repo, wt, started) = session(&sandbox);
        write(&wt, "mine.txt", "mine\n");
        commit_all(&wt, "mine");
        land(&repo, "theirs.txt");
        // The new commits are on the session's side of the old base only once merged.
        git(&wt, &["merge", "-q", "--no-edit", "main"]);

        let base = target_merge_base(&wt, "origin", "main", Tip::WorktreeHead)
            .unwrap()
            .unwrap();
        assert_ne!(base, started);
        assert_eq!(paths(&wt, &base), ["mine.txt"]);
        // Measured against the commit the session started from, the target's file shows too.
        assert_eq!(paths(&wt, &started), ["mine.txt", "theirs.txt"]);
    }

    #[test]
    fn a_session_rebased_onto_the_target_shows_only_its_own_work() {
        let sandbox = Sandbox::new();
        let (repo, wt, started) = session(&sandbox);
        write(&wt, "mine.txt", "mine\n");
        commit_all(&wt, "mine");
        land(&repo, "theirs.txt");
        git(&wt, &["rebase", "-q", "main"]);

        let base = target_merge_base(&wt, "origin", "main", Tip::WorktreeHead)
            .unwrap()
            .unwrap();
        assert_eq!(paths(&wt, &base), ["mine.txt"]);
        assert_eq!(paths(&wt, &started), ["mine.txt", "theirs.txt"]);
    }

    #[test]
    fn uncommitted_work_is_still_there_against_the_merge_base() {
        let sandbox = Sandbox::new();
        let (repo, wt, _) = session(&sandbox);
        land(&repo, "theirs.txt");
        write(&wt, "staged.txt", "s\n");
        git(&wt, &["add", "staged.txt"]);
        write(&wt, "README.md", "# edited\n");
        write(&wt, "untracked.txt", "u\n");

        let base = target_merge_base(&wt, "origin", "main", Tip::WorktreeHead)
            .unwrap()
            .unwrap();
        // `theirs.txt` is not in the worktree (not merged), so it is not a change of the session
        // only because the base is the merge base.
        assert_eq!(
            paths(&wt, &base),
            ["README.md", "staged.txt", "untracked.txt"]
        );
    }

    #[test]
    fn the_remote_tracking_branch_wins_over_the_local_one() {
        let sandbox = Sandbox::new();
        let (repo, wt, started) = session(&sandbox);
        // Only `origin/main` moved; local `main` was never updated.
        write(&repo, "theirs.txt", "t\n");
        let ahead = commit_all(&repo, "ahead");
        git(&repo, &["update-ref", "refs/remotes/origin/main", &ahead]);
        git(&repo, &["reset", "-q", "--hard", &started]);
        git(&wt, &["merge", "-q", "--no-edit", &ahead]);

        let base = target_merge_base(&wt, "origin", "main", Tip::WorktreeHead)
            .unwrap()
            .unwrap();
        assert_eq!(base, ahead);
    }

    #[test]
    fn a_target_without_a_remote_uses_the_local_branch() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("repo");
        let wt = create_worktree(&repo, &sandbox.path().join("wt"), "calin/s", None).unwrap();
        assert_eq!(
            target_merge_base(&wt.path, "origin", "main", Tip::WorktreeHead).unwrap(),
            Some(wt.base_ref)
        );
    }

    #[test]
    fn a_non_default_target_is_its_own_base() {
        let sandbox = Sandbox::new();
        let (repo, _, _) = session(&sandbox);
        git(&repo, &["checkout", "-q", "-b", "dev"]);
        write(&repo, "dev.txt", "d\n");
        let dev = commit_all(&repo, "dev work");
        git(&repo, &["update-ref", "refs/remotes/origin/dev", &dev]);
        git(&repo, &["checkout", "-q", "main"]);
        let wt =
            create_worktree(&repo, &sandbox.path().join("wt2"), "calin/t", Some("dev")).unwrap();
        write(&wt.path, "mine.txt", "m\n");
        commit_all(&wt.path, "mine");

        let base = target_merge_base(&wt.path, "origin", "dev", Tip::WorktreeHead)
            .unwrap()
            .unwrap();
        assert_eq!(base, dev);
        assert_eq!(paths(&wt.path, &base), ["mine.txt"]);
    }

    #[test]
    fn a_deleted_worktree_is_read_from_its_branch() {
        let sandbox = Sandbox::new();
        let (repo, wt, _) = session(&sandbox);
        write(&wt, "mine.txt", "m\n");
        commit_all(&wt, "mine");
        land(&repo, "theirs.txt");
        git(&wt, &["rebase", "-q", "main"]);

        let base = target_merge_base(&repo, "origin", "main", Tip::Branch("calin/s"))
            .unwrap()
            .unwrap();
        assert_eq!(base, git(&repo, &["rev-parse", "main"]));
    }

    #[test]
    fn nothing_to_compare_with_is_none_not_an_error() {
        let sandbox = Sandbox::new();
        let (_, wt, _) = session(&sandbox);
        let head = |target: &str| target_merge_base(&wt, "origin", target, Tip::WorktreeHead);
        // A branch that exists nowhere.
        assert_eq!(head("nope").unwrap(), None);
        // A name that git would read as an option, and others it must refuse.
        for hostile in [
            "--output=/tmp/x",
            "-x",
            "",
            "a b",
            "a:b",
            "+main",
            "main\nx",
        ] {
            assert_eq!(head(hostile).unwrap(), None, "{hostile:?}");
        }
        // A detached head.
        git(&wt, &["checkout", "-q", "--detach"]);
        assert_eq!(head("main").unwrap(), None);
        // A branch that does not exist, for a deleted worktree.
        let clone = wt.parent().unwrap().join("repo");
        assert_eq!(
            target_merge_base(&clone, "origin", "main", Tip::Branch("calin/missing")).unwrap(),
            None
        );
    }

    /// A clone checked out on another branch, with `origin/main` one commit
    /// ahead of the `main` it was cloned at. Returns that newer commit.
    fn elsewhere(sandbox: &Sandbox) -> (PathBuf, String) {
        let (_, clone) = sandbox.cloned();
        let ahead = land(&clone, "theirs.txt");
        git(&clone, &["reset", "-q", "--hard", "HEAD~1"]);
        git(&clone, &["checkout", "-q", "-b", "feature"]);
        write(&clone, "feature.txt", "f\n");
        commit_all(&clone, "feature work");
        (clone, ahead)
    }

    fn start(clone: &Path) -> Option<String> {
        task_start_point(clone, "origin", "calin/new").unwrap()
    }

    #[test]
    fn a_task_starts_at_the_remote_tip_of_the_default_branch_whatever_is_checked_out() {
        let sandbox = Sandbox::new();
        let (clone, ahead) = elsewhere(&sandbox);
        assert_eq!(start(&clone), Some(ahead));
    }

    #[test]
    fn a_task_starts_at_the_local_tip_only_when_it_holds_the_remote_one() {
        let sandbox = Sandbox::new();
        let (clone, ahead) = elsewhere(&sandbox);
        git(&clone, &["checkout", "-q", "main"]);
        write(&clone, "mine.txt", "m\n");
        commit_all(&clone, "diverged");
        assert_eq!(start(&clone), Some(ahead.clone()));

        git(&clone, &["reset", "-q", "--hard", &ahead]);
        write(&clone, "mine.txt", "m\n");
        let unpushed = commit_all(&clone, "unpushed");
        git(&clone, &["checkout", "-q", "feature"]);
        assert_eq!(start(&clone), Some(unpushed));
    }

    #[test]
    fn a_clone_with_no_remote_names_no_start() {
        let sandbox = Sandbox::new();
        assert_eq!(start(&sandbox.repo("repo")), None);
    }

    #[test]
    fn a_diverged_checkout_is_not_taken_for_the_default_branch() {
        let sandbox = Sandbox::new();
        let (_, clone) = sandbox.cloned();
        git(&clone, &["checkout", "-q", "-b", "feature"]);
        write(&clone, "pushed.txt", "p\n");
        commit_all(&clone, "pushed");
        git(&clone, &["push", "-q", "origin", "feature"]);
        git(&clone, &["reset", "-q", "--hard", "HEAD~1"]);
        write(&clone, "local.txt", "l\n");
        commit_all(&clone, "only here");
        git(&clone, &["remote", "set-head", "origin", "--delete"]);
        assert_eq!(start(&clone), None);
    }

    #[test]
    fn a_default_branch_with_no_commit_here_is_no_start() {
        let sandbox = Sandbox::new();
        let (_, clone) = sandbox.cloned();
        git(&clone, &["checkout", "-q", "-b", "feature"]);
        git(&clone, &["branch", "-q", "-D", "main"]);
        git(&clone, &["update-ref", "-d", "refs/remotes/origin/main"]);
        assert_eq!(start(&clone), None);
    }

    #[test]
    fn a_branch_made_before_keeps_its_commit_when_the_base_changed() {
        let sandbox = Sandbox::new();
        let (clone, ahead) = elsewhere(&sandbox);
        git(&clone, &["branch", "calin/new", "HEAD"]);
        let made = git(&clone, &["rev-parse", "calin/new"]);
        assert_ne!(made, ahead);
        assert_eq!(start(&clone), Some(made));
    }
}
