//! What cleaning up a session's merged work needs from git (workspace spec,
//! section 2, "Cleaning up merged work"): the facts about a session's branch,
//! read only, and the one place this crate deletes a branch. Whether the
//! branch is merged and may go is the caller's decision; this module only
//! refuses what git itself can tell is unsafe.

use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

use crate::cmd::{Git, no_ssh_prompt, resolve_commit, work_dir};
use crate::delivery::{count, default_branch, has_remote, local_ref};
use crate::error::{Error, Result};
use crate::worktree::{list, prune};

/// The most of a remote's refusal that is kept, in characters.
pub const REMOTE_MESSAGE_CAP: usize = 300;

/// Why a remote branch ahead of the local one is kept.
pub const ORIGIN_AHEAD: &str = "origin has commits this machine does not";

/// A session's branch in a clone, as a clean-up plan needs it.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct BranchState {
    /// The commit the branch points at; `None` when there is no such branch.
    pub local_tip: Option<String>,
    /// The commit `<remote>/<branch>` pointed at when it was last fetched or
    /// pushed; `None` when the clone knows of no such branch there.
    pub remote_tip: Option<String>,
    /// The branch pull requests go to ([`default_branch`]).
    pub default: bool,
    /// Every work tree on the branch, the clone's own included.
    pub checked_out: Vec<PathBuf>,
    /// Commits of the branch since `start`; `None` without a start or a tip.
    pub own_commits: Option<u32>,
    /// The tip is an ancestor of the target (`<remote>/<target>` when the
    /// clone has it, else the local branch); `None` when neither exists.
    pub in_target: Option<bool>,
    /// `<remote>/<branch>` has commits the local branch does not: deleting
    /// it there would lose them.
    pub remote_ahead: bool,
}

/// Reads [`BranchState`] for `branch` of `clone`, which started at `start`
/// and is measured against the branch `target`. Nothing is fetched. A name
/// that cannot be a branch (an option, a refspec) is a branch that does not
/// exist.
pub fn branch_state(
    clone: &Path,
    remote: &str,
    branch: &str,
    start: Option<&str>,
    target: Option<&str>,
) -> Result<BranchState> {
    let dir = work_dir(clone)?;
    let Ok(full) = local_ref(branch) else {
        return Ok(BranchState::default());
    };
    let Some(tip) = resolve_commit(&dir, &full)? else {
        return Ok(BranchState::default());
    };
    let remote_tip = match has_remote(&dir, remote)? {
        true => resolve_commit(&dir, &format!("refs/remotes/{remote}/{branch}"))?,
        false => None,
    };
    let checked_out = list(&dir)?
        .into_iter()
        .filter(|worktree| !worktree.prunable && worktree.branch.as_deref() == Some(&full))
        .map(|worktree| worktree.path)
        .collect();
    let own_commits = match start.map(|start| resolve_commit(&dir, start)).transpose()? {
        Some(Some(start)) => Some(count(&dir, &format!("{start}..{tip}"))?),
        _ => None,
    };
    let in_target = match target.map(|target| target_commit(&dir, remote, target)) {
        Some(found) => match found? {
            Some(target) => Some(is_ancestor(&dir, &tip, &target)?),
            None => None,
        },
        None => None,
    };
    let remote_ahead = match &remote_tip {
        Some(remote_tip) => !is_ancestor(&dir, remote_tip, &tip)?,
        None => false,
    };
    Ok(BranchState {
        default: default_branch(&dir, remote)?.as_deref() == Some(branch),
        local_tip: Some(tip),
        remote_tip,
        checked_out,
        own_commits,
        in_target,
        remote_ahead,
    })
}

/// How many commits of `branch` here and of `<remote>/<branch>` are not in
/// `head` (a pull request's last commit, a full id). `None` when `head` is
/// not a commit id or not a commit this clone has: then nothing is known.
pub fn commits_after(clone: &Path, remote: &str, branch: &str, head: &str) -> Result<Option<u32>> {
    let dir = work_dir(clone)?;
    let Ok(head) = commit_id(head) else {
        return Ok(None);
    };
    if resolve_commit(&dir, head)?.is_none() {
        return Ok(None);
    }
    let Ok(full) = local_ref(branch) else {
        return Ok(None);
    };
    let mut tips: Vec<String> = resolve_commit(&dir, &full)?.into_iter().collect();
    if has_remote(&dir, remote)? {
        tips.extend(resolve_commit(
            &dir,
            &format!("refs/remotes/{remote}/{branch}"),
        )?);
    }
    if tips.is_empty() {
        return Ok(Some(0));
    }
    // Full commit ids only: nothing here can be read as an option.
    let text = Git::read(&dir)
        .args(["rev-list", "--count"])
        .args(&tips)
        .args(["--not", head])
        .text()?;
    text.trim().parse().map(Some).map_err(|_| Error::Git {
        command: "git rev-list --count".to_owned(),
        stderr: format!("unexpected output {text:?}"),
    })
}

/// True when `branch` is the default branch, or when its tip
/// (`<remote>/<branch>`, else the local one) is in the default branch
/// (`<remote>/<default>`, else the local one). False when either is unknown.
pub fn in_default(clone: &Path, remote: &str, branch: &str) -> Result<bool> {
    let dir = work_dir(clone)?;
    let Some(default) = default_branch(&dir, remote)? else {
        return Ok(false);
    };
    if default == branch {
        return Ok(true);
    }
    match (
        target_commit(&dir, remote, branch)?,
        target_commit(&dir, remote, &default)?,
    ) {
        (Some(tip), Some(default)) => is_ancestor(&dir, &tip, &default),
        _ => Ok(false),
    }
}

/// The commit of `<remote>/<target>` when the clone has it, else of the local
/// branch `target`; `None` for neither, or a name that is not a branch's.
fn target_commit(dir: &Path, remote: &str, target: &str) -> Result<Option<String>> {
    let Ok(local) = local_ref(target) else {
        return Ok(None);
    };
    match resolve_commit(dir, &format!("refs/remotes/{remote}/{target}"))? {
        Some(commit) => Ok(Some(commit)),
        None => resolve_commit(dir, &local),
    }
}

/// `git merge-base --is-ancestor` on two full commit ids.
fn is_ancestor(dir: &Path, commit: &str, of: &str) -> Result<bool> {
    Ok(Git::read(dir)
        .args(["merge-base", "--is-ancestor", commit, of])
        .probe()?
        .is_some())
}

/// A full commit id, which git cannot read as an option or a revision
/// expression; anything else is refused before git sees it.
fn commit_id(commit: &str) -> Result<&str> {
    let hex = matches!(commit.len(), 40 | 64) && commit.bytes().all(|b| b.is_ascii_hexdigit());
    if hex {
        Ok(commit)
    } else {
        Err(Error::Conflict(format!("{commit:?} is not a commit id")))
    }
}

/// True when the commit `commit` (a full id) is in `branch` of `clone`;
/// `None` when there is no such branch.
pub fn commit_in_branch(clone: &Path, commit: &str, branch: &str) -> Result<Option<bool>> {
    let dir = work_dir(clone)?;
    let commit = commit_id(commit)?;
    let Ok(full) = local_ref(branch) else {
        return Ok(None);
    };
    match resolve_commit(&dir, &full)? {
        Some(tip) => Ok(Some(is_ancestor(&dir, commit, &tip)?)),
        None => Ok(None),
    }
}

/// What became of a session branch's copy on the remote.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum RemoteDeletion {
    /// No remote branch was named: only the local one went.
    NotAsked,
    Deleted,
    /// The remote said no (a protected branch, no permission, offline, or a
    /// commit pushed since): its words, at most [`REMOTE_MESSAGE_CAP`]
    /// characters. The local branch is deleted all the same.
    Refused(String),
}

/// Deletes the session branch `branch` of `clone`, which must still be at
/// `tip`, and, when `remote_tip` is given, the branch of the same name on
/// `remote`, which must still be at that commit there.
///
/// The caller decided that the branch is merged and that the user confirmed
/// these commits. This refuses, before anything is deleted, with
/// [`Error::Conflict`]: the repository's default branch, a branch checked
/// out in any work tree (the clone's own included), a local tip that is not
/// `tip`, and a `<remote>/<branch>` that is not `remote_tip` as the clone
/// knows it. [`Error::NotFound`] when the branch is gone, [`Error::Git`] for
/// a name that cannot be a branch.
///
/// The remote branch goes first, with a lease (`--force-with-lease`) on
/// `remote_tip`, so a branch someone pushed to since is kept; a refusal
/// there is [`RemoteDeletion::Refused`] and the local branch is deleted all
/// the same, with `git update-ref -d`, which fails when the tip moved, never
/// `git branch -D`. The push gets no input, asks nothing on a terminal and
/// is killed after `limit`, as a push of the session's branch is.
pub fn delete_session_branch(
    clone: &Path,
    remote: &str,
    branch: &str,
    tip: &str,
    remote_tip: Option<&str>,
    limit: Duration,
) -> Result<RemoteDeletion> {
    let dir = work_dir(clone)?;
    let full = local_ref(branch)?;
    let tip = commit_id(tip)?;
    let remote_tip = remote_tip.map(commit_id).transpose()?;
    if !has_remote(&dir, remote)? && remote_tip.is_some() {
        return Err(Error::Conflict(format!("there is no remote {remote}")));
    }
    if default_branch(&dir, remote)?.as_deref() == Some(branch) {
        return Err(Error::Conflict(format!(
            "{branch} is the default branch of this repository and is never deleted"
        )));
    }
    // A worktree whose folder was deleted by hand no longer holds the branch.
    prune(&dir)?;
    if let Some(user) = list(&dir)?
        .into_iter()
        .find(|worktree| worktree.branch.as_deref() == Some(&full))
    {
        return Err(Error::Conflict(format!(
            "{branch} is checked out at {}",
            user.path.display()
        )));
    }
    match resolve_commit(&dir, &full)? {
        None => return Err(Error::NotFound(format!("branch {branch}"))),
        Some(now) if now != tip => {
            return Err(Error::Conflict(format!(
                "{branch} moved since it was read: it is at {now}, not {tip}"
            )));
        }
        Some(_) => {}
    }
    if let Some(expected) = remote_tip {
        let tracking = format!("refs/remotes/{remote}/{branch}");
        let known = resolve_commit(&dir, &tracking)?;
        if known.as_deref() != Some(expected) {
            return Err(Error::Conflict(format!(
                "{remote}/{branch} moved since it was read: it is at {}, not {expected}",
                known.as_deref().unwrap_or("nothing")
            )));
        }
    }
    let on_remote = match remote_tip {
        // Only what the local branch holds goes: commits only origin has stay there.
        Some(expected) if !is_ancestor(&dir, expected, tip)? => {
            RemoteDeletion::Refused(ORIGIN_AHEAD.to_owned())
        }
        Some(expected) => delete_on_remote(&dir, remote, &full, expected, limit),
        None => RemoteDeletion::NotAsked,
    };
    // Compare-and-delete: git refuses when the branch no longer points at `tip`.
    Git::write(&dir)
        .args(["update-ref", "-d", &full, tip])
        .exec()?
        .succeeded()
        .map_err(|err| Error::Conflict(format!("{branch} was not deleted: {err}")))?;
    // What `git branch -D` also forgets: its upstream, so a later branch of
    // that name tracks nothing by accident. There may be none.
    let _ = Git::write(&dir)
        .args(["config", "--remove-section"])
        .arg(format!("branch.{branch}"))
        .exec();
    Ok(on_remote)
}

/// Deletes `full` on `remote` only while it is at `expected` there.
fn delete_on_remote(
    dir: &Path,
    remote: &str,
    full: &str,
    expected: &str,
    limit: Duration,
) -> RemoteDeletion {
    // The lease makes the remote refuse when its branch moved since; the
    // refspec has no `+` and deletes this one ref, nothing else.
    let pushed = no_ssh_prompt(Git::write(dir))
        .arg("push")
        .arg(format!("--force-with-lease={full}:{expected}"))
        .arg(remote)
        .arg(format!(":{full}"))
        .exec_until(Instant::now() + limit, limit)
        .and_then(|done| done.succeeded());
    match pushed {
        Ok(_) => RemoteDeletion::Deleted,
        Err(Error::Git { stderr, .. }) => RemoteDeletion::Refused(capped(&stderr)),
        Err(err) => RemoteDeletion::Refused(capped(&err.to_string())),
    }
}

/// The first [`REMOTE_MESSAGE_CAP`] characters of `text`.
fn capped(text: &str) -> String {
    match text.char_indices().nth(REMOTE_MESSAGE_CAP - 1) {
        Some((end, _)) => format!("{}…", &text[..end]),
        None => text.to_owned(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::testing::{Sandbox, commit_all, git, git_ok, write, write_executable};
    use crate::{create_worktree, push_branch, remove_worktree};

    const BRANCH: &str = "calin/fix-abc123";
    const LIMIT: Duration = Duration::from_secs(30);

    /// A bare `origin`, a clone of it, and a session worktree on [`BRANCH`]
    /// with one commit.
    struct Repos {
        sandbox: Sandbox,
        origin: PathBuf,
        clone: PathBuf,
        worktree: PathBuf,
        start: String,
    }

    fn repos() -> Repos {
        let sandbox = Sandbox::new();
        let seed = sandbox.repo("seed");
        let origin = sandbox.path().join("origin.git");
        git(
            sandbox.path(),
            &[
                "clone",
                "-q",
                "--bare",
                seed.to_str().unwrap(),
                "origin.git",
            ],
        );
        git(
            sandbox.path(),
            &["clone", "-q", origin.to_str().unwrap(), "clone"],
        );
        let clone = sandbox.path().join("clone");
        let worktree = sandbox.path().join("clone/.worktrees/fix-abc123");
        let made = create_worktree(&clone, &worktree, BRANCH, None).unwrap();
        write(&worktree, "fix.txt", "fixed\n");
        commit_all(&worktree, "the fix");
        Repos {
            sandbox,
            origin,
            clone,
            worktree,
            start: made.base_ref,
        }
    }

    impl Repos {
        fn tip(&self) -> String {
            git(&self.clone, &["rev-parse", &format!("refs/heads/{BRANCH}")])
        }

        fn push(&self) -> String {
            push_branch(&self.worktree, "origin", BRANCH, LIMIT).unwrap();
            self.tip()
        }

        fn state(&self, target: Option<&str>) -> BranchState {
            branch_state(&self.clone, "origin", BRANCH, Some(&self.start), target).unwrap()
        }

        fn local_exists(&self) -> bool {
            git_ok(
                &self.clone,
                &[
                    "rev-parse",
                    "--verify",
                    "--quiet",
                    &format!("refs/heads/{BRANCH}"),
                ],
            )
        }

        fn remote_exists(&self) -> bool {
            git_ok(
                &self.origin,
                &[
                    "rev-parse",
                    "--verify",
                    "--quiet",
                    &format!("refs/heads/{BRANCH}"),
                ],
            )
        }

        /// Merges the branch into `main` with a merge commit, on the remote,
        /// and fetches it, as GitHub's merge button and a later fetch would.
        fn merge_on_origin(&self) {
            let other = self.sandbox.path().join("merger");
            git(
                self.sandbox.path(),
                &["clone", "-q", self.origin.to_str().unwrap(), "merger"],
            );
            git(
                &other,
                &[
                    "merge",
                    "-q",
                    "--no-ff",
                    "-m",
                    "merge",
                    &format!("origin/{BRANCH}"),
                ],
            );
            git(&other, &["push", "-q", "origin", "main"]);
            git(&self.clone, &["fetch", "-q", "origin"]);
        }

        /// What a squash merge on GitHub leaves: one new commit on `main`
        /// with the same files, and the branch's tip in no ancestry of it.
        fn squash_on_origin(&self) {
            let other = self.sandbox.path().join("squasher");
            git(
                self.sandbox.path(),
                &["clone", "-q", self.origin.to_str().unwrap(), "squasher"],
            );
            git(
                &other,
                &["merge", "-q", "--squash", &format!("origin/{BRANCH}")],
            );
            git(&other, &["commit", "-q", "-m", "squashed"]);
            git(&other, &["push", "-q", "origin", "main"]);
            git(&self.clone, &["fetch", "-q", "origin"]);
        }
    }

    #[test]
    fn a_branch_merged_into_its_target_is_in_it_and_a_squashed_one_is_not() {
        let r = repos();
        r.push();
        let before = r.state(Some("main"));
        assert_eq!(before.in_target, Some(false));
        assert_eq!(before.own_commits, Some(1));
        assert_eq!(before.local_tip.as_deref(), Some(r.tip().as_str()));
        assert_eq!(before.remote_tip.as_deref(), Some(r.tip().as_str()));
        assert!(!before.default);
        assert_eq!(before.checked_out.len(), 1);

        r.merge_on_origin();
        assert_eq!(r.state(Some("main")).in_target, Some(true));

        // A squash merge leaves the tip out of `main`: only the pull request can say.
        let s = repos();
        s.push();
        s.squash_on_origin();
        assert_eq!(s.state(Some("main")).in_target, Some(false));
        // A target that exists nowhere, or no target at all, says nothing.
        assert_eq!(s.state(Some("nope")).in_target, None);
        assert_eq!(s.state(None).in_target, None);
        assert_eq!(s.state(Some("--all")).in_target, None);
    }

    #[test]
    fn a_branch_with_no_commit_of_its_own_says_so_and_a_missing_one_has_no_tip() {
        let r = repos();
        let sandbox = &r.sandbox;
        let empty = sandbox.path().join("clone/.worktrees/empty-abc123");
        let made = create_worktree(&r.clone, &empty, "calin/empty-abc123", None).unwrap();
        let state = branch_state(
            &r.clone,
            "origin",
            "calin/empty-abc123",
            Some(&made.base_ref),
            Some("main"),
        )
        .unwrap();
        assert_eq!(state.own_commits, Some(0));
        assert_eq!(state.remote_tip, None);
        // Without a remote branch, the tip is in `main` when nothing was added.
        assert_eq!(state.in_target, Some(true));

        let gone = branch_state(
            &r.clone,
            "origin",
            "calin/never",
            Some(&r.start),
            Some("main"),
        )
        .unwrap();
        assert_eq!(
            gone,
            BranchState {
                default: false,
                ..BranchState::default()
            }
        );
        for hostile in ["-x", "--all", "+x", "a:b", "a b", ""] {
            let state = branch_state(&r.clone, "origin", hostile, None, Some("main")).unwrap();
            assert_eq!(state.local_tip, None, "{hostile:?}");
        }
    }

    #[test]
    fn a_commit_is_found_in_a_branch_that_has_it() {
        let r = repos();
        let tip = r.tip();
        assert_eq!(
            commit_in_branch(&r.clone, &tip, BRANCH).unwrap(),
            Some(true)
        );
        assert_eq!(
            commit_in_branch(&r.clone, &tip, "main").unwrap(),
            Some(false)
        );
        assert_eq!(
            commit_in_branch(&r.clone, &tip, "calin/none").unwrap(),
            None
        );
        assert!(commit_in_branch(&r.clone, "--all", "main").is_err());
    }

    #[test]
    fn a_merged_branch_is_deleted_here_and_on_origin_once_its_worktree_is_gone() {
        let r = repos();
        let tip = r.push();
        r.merge_on_origin();
        // Checked out in its worktree: refused, nothing deleted.
        let refused = delete_session_branch(&r.clone, "origin", BRANCH, &tip, Some(&tip), LIMIT);
        assert!(
            matches!(&refused, Err(Error::Conflict(m)) if m.contains("checked out")),
            "{refused:?}"
        );
        assert!(r.local_exists() && r.remote_exists());

        remove_worktree(&r.clone, &r.worktree).unwrap();
        let done =
            delete_session_branch(&r.clone, "origin", BRANCH, &tip, Some(&tip), LIMIT).unwrap();
        assert_eq!(done, RemoteDeletion::Deleted);
        assert!(!r.local_exists() && !r.remote_exists());
        // The tracking ref and the branch's configuration went with it.
        assert!(!git_ok(
            &r.clone,
            &[
                "rev-parse",
                "--verify",
                "--quiet",
                &format!("refs/remotes/origin/{BRANCH}")
            ]
        ));
        assert!(!git(&r.clone, &["config", "--list"]).contains(&format!("branch.{BRANCH}.")));
        // `main` is untouched, here and there.
        assert!(git_ok(
            &r.origin,
            &["rev-parse", "--verify", "--quiet", "refs/heads/main"]
        ));
        // Gone is not found.
        assert!(matches!(
            delete_session_branch(&r.clone, "origin", BRANCH, &tip, None, LIMIT),
            Err(Error::NotFound(_))
        ));
    }

    #[test]
    fn a_squash_merged_branch_is_deleted_when_the_caller_says_it_is_merged() {
        let r = repos();
        let tip = r.push();
        r.squash_on_origin();
        remove_worktree(&r.clone, &r.worktree).unwrap();
        let done =
            delete_session_branch(&r.clone, "origin", BRANCH, &tip, Some(&tip), LIMIT).unwrap();
        assert_eq!(done, RemoteDeletion::Deleted);
        assert!(!r.local_exists() && !r.remote_exists());
    }

    #[test]
    fn a_tip_that_moved_since_the_plan_deletes_nothing() {
        let r = repos();
        let planned = r.push();
        // One more commit lands on the branch after the dialog read it.
        write(&r.worktree, "late.txt", "late\n");
        let moved = commit_all(&r.worktree, "late");
        remove_worktree(&r.clone, &r.worktree).unwrap();
        let refused =
            delete_session_branch(&r.clone, "origin", BRANCH, &planned, Some(&planned), LIMIT);
        assert!(
            matches!(&refused, Err(Error::Conflict(m)) if m.contains("moved")),
            "{refused:?}"
        );
        assert_eq!(r.tip(), moved);
        assert!(r.remote_exists());

        // `origin/<branch>` as the clone knows it moved (a fetch since): nothing deleted either.
        let s = repos();
        let tip = s.push();
        let other = s.sandbox.path().join("other");
        git(
            s.sandbox.path(),
            &["clone", "-q", s.origin.to_str().unwrap(), "other"],
        );
        git(&other, &["switch", "-q", BRANCH]);
        write(&other, "theirs.txt", "theirs\n");
        let theirs = commit_all(&other, "theirs");
        git(&other, &["push", "-q", "origin", BRANCH]);
        git(&s.clone, &["fetch", "-q", "origin"]);
        remove_worktree(&s.clone, &s.worktree).unwrap();
        let refused = delete_session_branch(&s.clone, "origin", BRANCH, &tip, Some(&tip), LIMIT);
        assert!(
            matches!(&refused, Err(Error::Conflict(m)) if m.contains("moved")),
            "{refused:?}"
        );
        assert!(s.local_exists());
        assert_eq!(
            git(&s.origin, &["rev-parse", &format!("refs/heads/{BRANCH}")]),
            theirs
        );
    }

    #[test]
    fn a_push_to_the_remote_branch_since_keeps_it_there_and_the_local_one_still_goes() {
        let r = repos();
        let tip = r.push();
        // Someone pushes to the branch; this clone never fetches it.
        let other = r.sandbox.path().join("other");
        git(
            r.sandbox.path(),
            &["clone", "-q", r.origin.to_str().unwrap(), "other"],
        );
        git(&other, &["switch", "-q", BRANCH]);
        write(&other, "theirs.txt", "theirs\n");
        let theirs = commit_all(&other, "theirs");
        git(&other, &["push", "-q", "origin", BRANCH]);
        remove_worktree(&r.clone, &r.worktree).unwrap();

        let done =
            delete_session_branch(&r.clone, "origin", BRANCH, &tip, Some(&tip), LIMIT).unwrap();
        let RemoteDeletion::Refused(words) = &done else {
            panic!("expected the lease to refuse, got {done:?}");
        };
        assert!(words.chars().count() <= REMOTE_MESSAGE_CAP, "{words}");
        assert!(!r.local_exists());
        assert_eq!(
            git(&r.origin, &["rev-parse", &format!("refs/heads/{BRANCH}")]),
            theirs
        );
    }

    #[test]
    fn a_remote_that_refuses_keeps_its_branch_and_says_why_in_a_few_words() {
        let r = repos();
        let tip = r.push();
        let hook = r.origin.join("hooks/pre-receive");
        let long = "x".repeat(2000);
        write_executable(
            &hook,
            &format!("#!/bin/sh\necho 'protected branch {long}' >&2\nexit 1\n"),
        );
        remove_worktree(&r.clone, &r.worktree).unwrap();
        let done =
            delete_session_branch(&r.clone, "origin", BRANCH, &tip, Some(&tip), LIMIT).unwrap();
        let RemoteDeletion::Refused(words) = &done else {
            panic!("expected a refusal, got {done:?}");
        };
        assert!(words.contains("protected branch"), "{words}");
        assert!(
            words.chars().count() <= REMOTE_MESSAGE_CAP,
            "{}",
            words.len()
        );
        assert!(!r.local_exists());
        assert!(r.remote_exists());
    }

    #[test]
    fn without_a_remote_branch_only_the_local_one_goes() {
        let r = repos();
        let tip = r.tip();
        remove_worktree(&r.clone, &r.worktree).unwrap();
        let done = delete_session_branch(&r.clone, "origin", BRANCH, &tip, None, LIMIT).unwrap();
        assert_eq!(done, RemoteDeletion::NotAsked);
        assert!(!r.local_exists());
        // A remote branch named but unknown to the clone: nothing deleted.
        let s = repos();
        let tip = s.tip();
        remove_worktree(&s.clone, &s.worktree).unwrap();
        let refused = delete_session_branch(&s.clone, "origin", BRANCH, &tip, Some(&tip), LIMIT);
        assert!(matches!(refused, Err(Error::Conflict(_))), "{refused:?}");
        assert!(s.local_exists());
    }

    #[test]
    fn the_default_branch_and_a_branch_checked_out_elsewhere_are_never_deleted() {
        let r = repos();
        let main = git(&r.clone, &["rev-parse", "main"]);
        let refused = delete_session_branch(&r.clone, "origin", "main", &main, Some(&main), LIMIT);
        assert!(
            matches!(&refused, Err(Error::Conflict(m)) if m.contains("default branch")),
            "{refused:?}"
        );
        assert!(git_ok(
            &r.origin,
            &["rev-parse", "--verify", "--quiet", "refs/heads/main"]
        ));

        // Checked out in a second worktree, at another path than the session's.
        let tip = r.tip();
        remove_worktree(&r.clone, &r.worktree).unwrap();
        let elsewhere = r.sandbox.path().join("elsewhere");
        git(
            &r.clone,
            &["worktree", "add", "-q", elsewhere.to_str().unwrap(), BRANCH],
        );
        let refused = delete_session_branch(&r.clone, "origin", BRANCH, &tip, None, LIMIT);
        assert!(
            matches!(&refused, Err(Error::Conflict(m)) if m.contains("checked out")),
            "{refused:?}"
        );
        assert!(r.local_exists());
        // Checked out in the clone itself.
        git(
            &r.clone,
            &["worktree", "remove", "--force", elsewhere.to_str().unwrap()],
        );
        git(&r.clone, &["switch", "-q", BRANCH]);
        let refused = delete_session_branch(&r.clone, "origin", BRANCH, &tip, None, LIMIT);
        assert!(matches!(refused, Err(Error::Conflict(_))), "{refused:?}");
        assert!(r.local_exists());
    }

    #[test]
    fn hostile_names_and_commits_never_reach_git_as_options() {
        let r = repos();
        let tip = r.tip();
        remove_worktree(&r.clone, &r.worktree).unwrap();
        for name in ["-d", "--delete", "+calin/x", "a:b", "a b", "x\ny", ""] {
            let refused = delete_session_branch(&r.clone, "origin", name, &tip, None, LIMIT);
            assert!(refused.is_err(), "{name:?}");
        }
        for commit in ["--all", "HEAD", "main", "-1", ""] {
            let refused = delete_session_branch(&r.clone, "origin", BRANCH, commit, None, LIMIT);
            assert!(refused.is_err(), "{commit:?}");
            let refused =
                delete_session_branch(&r.clone, "origin", BRANCH, &tip, Some(commit), LIMIT);
            assert!(refused.is_err(), "{commit:?}");
        }
        for remote in ["-f", "--upload-pack=x", "nope"] {
            let refused = delete_session_branch(&r.clone, remote, BRANCH, &tip, Some(&tip), LIMIT);
            assert!(refused.is_err(), "{remote:?}");
        }
        assert!(r.local_exists());
    }

    /// Someone else pushes one commit to the branch on origin, and this
    /// clone fetches it: `origin/<branch>` is now ahead of the local branch.
    fn push_from_elsewhere(r: &Repos) -> String {
        let other = r.sandbox.path().join("elsewhere");
        git(
            r.sandbox.path(),
            &["clone", "-q", r.origin.to_str().unwrap(), "elsewhere"],
        );
        git(&other, &["switch", "-q", BRANCH]);
        write(&other, "theirs.txt", "theirs\n");
        let theirs = commit_all(&other, "theirs");
        git(&other, &["push", "-q", "origin", BRANCH]);
        git(&r.clone, &["fetch", "-q", "origin"]);
        theirs
    }

    #[test]
    fn commits_after_a_pull_requests_head_are_counted_here_and_on_origin() {
        let r = repos();
        let head = r.push();
        assert_eq!(
            commits_after(&r.clone, "origin", BRANCH, &head).unwrap(),
            Some(0)
        );
        // One more commit here after the merge, and one more on origin.
        write(&r.worktree, "late.txt", "late\n");
        commit_all(&r.worktree, "late");
        assert_eq!(
            commits_after(&r.clone, "origin", BRANCH, &head).unwrap(),
            Some(1)
        );
        push_from_elsewhere(&r);
        assert_eq!(
            commits_after(&r.clone, "origin", BRANCH, &head).unwrap(),
            Some(2)
        );
        // A head this clone does not have, or that is no commit id, says nothing.
        let unknown = "1".repeat(40);
        assert_eq!(
            commits_after(&r.clone, "origin", BRANCH, &unknown).unwrap(),
            None
        );
        assert_eq!(
            commits_after(&r.clone, "origin", BRANCH, "--all").unwrap(),
            None
        );
        // The head of another branch: none of the three is in it.
        let main = git(&r.clone, &["rev-parse", "main"]);
        assert_eq!(
            commits_after(&r.clone, "origin", BRANCH, &main).unwrap(),
            Some(3)
        );
    }

    #[test]
    fn a_base_branch_is_merged_only_when_it_is_in_the_default_branch() {
        let r = repos();
        r.push();
        assert!(in_default(&r.clone, "origin", "main").unwrap());
        // A pull request stacked on the session's branch merges into it, not into main.
        assert!(!in_default(&r.clone, "origin", BRANCH).unwrap());
        r.merge_on_origin();
        assert!(in_default(&r.clone, "origin", BRANCH).unwrap());
        // A branch that exists nowhere is not known to be merged.
        assert!(!in_default(&r.clone, "origin", "calin/none").unwrap());
        assert!(!in_default(&r.clone, "origin", "--all").unwrap());
    }

    #[test]
    fn origin_ahead_of_the_local_branch_is_said_and_kept_there() {
        let r = repos();
        let tip = r.push();
        let theirs = push_from_elsewhere(&r);
        let state = r.state(Some("main"));
        assert!(state.remote_ahead, "{state:?}");
        assert_eq!(state.remote_tip.as_deref(), Some(theirs.as_str()));
        // A caller that names origin's tip anyway: origin keeps it, with the reason.
        remove_worktree(&r.clone, &r.worktree).unwrap();
        let done =
            delete_session_branch(&r.clone, "origin", BRANCH, &tip, Some(&theirs), LIMIT).unwrap();
        assert_eq!(
            done,
            RemoteDeletion::Refused("origin has commits this machine does not".to_owned())
        );
        assert!(!r.local_exists());
        assert_eq!(
            git(&r.origin, &["rev-parse", &format!("refs/heads/{BRANCH}")]),
            theirs
        );
        // Behind origin is not ahead of it.
        let s = repos();
        s.push();
        assert!(!s.state(Some("main")).remote_ahead);
    }
}
