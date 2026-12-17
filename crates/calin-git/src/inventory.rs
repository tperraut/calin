//! What a session's worktree holds that deleting it would lose: uncommitted
//! files, commits no remote has, and its size on disk (workspace spec,
//! section 2). Read-only.

use std::fs;
use std::path::Path;
use std::time::{Duration, Instant};

use crate::cmd::{Git, resolve_commit, work_dir};
use crate::error::{Error, Result};

/// A worktree of a session, as the clean-up page shows it.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct WorktreeStatus {
    /// The worktree is on disk.
    pub exists: bool,
    /// The session's branch is in the clone.
    pub branch_exists: bool,
    /// Paths with staged, unstaged or untracked (not ignored) changes.
    pub uncommitted: u32,
    /// Commits of the branch since `base` that no remote branch has: those
    /// pushed to its own remote branch, or reachable from any remote branch,
    /// do not count.
    pub unpushed: u32,
    /// The branch has its own branch on `origin`.
    pub upstream: bool,
    /// Commits of the worktree's `HEAD` that no branch and no remote has (a
    /// detached `HEAD`): removing the worktree loses them.
    pub stray: u32,
    /// Ignored paths in the worktree (a `.env`, a build folder): removing it
    /// deletes them too. Not counted as unsaved work.
    pub ignored: u32,
}

/// Looks at the worktree `path` of `clone` on `branch`, which started at
/// `base`. A worktree that is gone, or a branch that is gone, is described,
/// not an error.
pub fn worktree_status(
    clone: &Path,
    path: &Path,
    branch: &str,
    base: Option<&str>,
) -> Result<WorktreeStatus> {
    let exists = path.join(".git").exists();
    let summary = summary(clone, path, branch, base, exists)?;
    Ok(WorktreeStatus {
        exists,
        branch_exists: summary.branch_exists,
        uncommitted: summary.uncommitted,
        unpushed: summary.unpushed,
        upstream: summary.upstream,
        stray: if exists { stray(path)? } else { 0 },
        ignored: if exists { ignored(path)? } else { 0 },
    })
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct WorktreeSummary {
    branch_exists: bool,
    pub uncommitted: u32,
    pub unpushed: u32,
    pub upstream: bool,
}

/// Lists only worktrees on disk. Removal needs the full [`worktree_status`].
pub fn worktree_summary(
    clone: &Path,
    path: &Path,
    branch: &str,
    base: Option<&str>,
) -> Result<Option<WorktreeSummary>> {
    if !path.join(".git").exists() {
        return Ok(None);
    }
    summary(clone, path, branch, base, true).map(Some)
}

fn summary(
    clone: &Path,
    path: &Path,
    branch: &str,
    base: Option<&str>,
    exists: bool,
) -> Result<WorktreeSummary> {
    let clone = work_dir(clone)?;
    let tip = branch_tip(&clone, branch)?;
    let pushed = match &tip {
        Some(_) => resolve_commit(&clone, &format!("refs/remotes/origin/{branch}"))?,
        None => None,
    };
    let unpushed = match &tip {
        Some(tip) => unpushed(&clone, tip, base)?,
        None => 0,
    };
    Ok(WorktreeSummary {
        branch_exists: tip.is_some(),
        uncommitted: if exists { uncommitted(path)? } else { 0 },
        unpushed,
        upstream: pushed.is_some(),
    })
}

/// Commits of the work tree's `HEAD` that no branch and no remote has.
fn stray(dir: &Path) -> Result<u32> {
    let dir = work_dir(dir)?;
    if resolve_commit(&dir, "HEAD")?.is_none() {
        return Ok(0);
    }
    let text = Git::read(&dir)
        .args([
            "rev-list",
            "--count",
            "HEAD",
            "--not",
            "--branches",
            "--remotes",
        ])
        .text()?;
    text.trim().parse().map_err(|_| Error::Git {
        command: "git rev-list --count HEAD --not --branches --remotes".to_owned(),
        stderr: format!("unexpected output {text:?}"),
    })
}

/// Ignored paths, a folder counting once.
fn ignored(dir: &Path) -> Result<u32> {
    let dir = work_dir(dir)?;
    let status = Git::read(&dir)
        .args([
            "status",
            "--porcelain",
            "-z",
            "--ignored",
            "--untracked-files=normal",
        ])
        .run()?;
    let count = status
        .split(|b| *b == 0)
        .filter(|entry| entry.starts_with(b"!! "))
        .count();
    Ok(u32::try_from(count).unwrap_or(u32::MAX))
}

/// The commit `branch` points at in `clone`; `None` for no such branch, or a
/// name that is not one (empty, or an option).
fn branch_tip(clone: &Path, branch: &str) -> Result<Option<String>> {
    if branch.is_empty() || branch.starts_with('-') {
        return Ok(None);
    }
    resolve_commit(clone, &format!("refs/heads/{branch}"))
}

/// Paths `git status` lists, renames counted once.
fn uncommitted(dir: &Path) -> Result<u32> {
    let entries = status_entries(dir, None)?;
    Ok(u32::try_from(entries).unwrap_or(u32::MAX))
}

/// Whether the file at `rel` (relative to the root of the work tree `dir`)
/// has staged, unstaged or untracked changes.
pub fn has_uncommitted(dir: &Path, rel: &str) -> Result<bool> {
    let rel = crate::path::clean(rel)?.join("/");
    Ok(status_entries(dir, Some(&rel))? > 0)
}

/// How many paths `git status` lists: under `pathspec` each side of a rename
/// on its own, without it a rename once.
fn status_entries(dir: &Path, pathspec: Option<&str>) -> Result<usize> {
    let dir = work_dir(dir)?;
    let git = Git::read(&dir).literal_pathspecs().args([
        "status",
        "--porcelain",
        "-z",
        "--untracked-files=all",
    ]);
    let git = match pathspec {
        Some(pathspec) => git.args(["--no-renames", "--", pathspec]),
        None => git.arg("--find-renames"),
    };
    let status = git.run()?;
    let mut entries = status.split(|b| *b == 0).filter(|e| !e.is_empty());
    let mut count = 0;
    while let Some(entry) = entries.next() {
        count += 1;
        // `XY to\0from\0`: a rename or a copy names its source in the next field.
        if entry
            .get(..2)
            .is_some_and(|xy| xy.iter().any(|c| matches!(c, b'R' | b'C')))
        {
            entries.next();
        }
    }
    Ok(count)
}

/// Commits of `tip` since `base` that no remote branch has, its own included.
fn unpushed(clone: &Path, tip: &str, base: Option<&str>) -> Result<u32> {
    let mut range: Vec<String> = vec![tip.to_owned(), "--not".to_owned(), "--remotes".to_owned()];
    if let Some(base) = base
        .map(|base| resolve_commit(clone, base))
        .transpose()?
        .flatten()
    {
        range.push(base);
    }
    let text = Git::read(clone)
        .args(["rev-list", "--count"])
        .args(&range)
        .text()?;
    text.trim().parse().map_err(|_| Error::Git {
        command: "git rev-list --count".to_owned(),
        stderr: format!("unexpected output {text:?}"),
    })
}

/// The bytes of every regular file under `dir`, links not followed; what
/// cannot be read counts as nothing. `None` when the walk takes longer than
/// `limit`: a tree that large is told as of unknown size, not waited for.
pub fn size_within(dir: &Path, limit: Duration) -> Option<u64> {
    survey(dir, limit).map(|tree| tree.bytes)
}

/// What a walk of a folder found.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(crate) struct Survey {
    /// As [`size_within`] counts them.
    pub(crate) bytes: u64,
    /// A `.git` (a nested repository or worktree) is somewhere below.
    pub(crate) holds_git: bool,
}

/// [`size_within`], also telling whether a `.git` is below; `None` past `limit`.
pub(crate) fn survey(dir: &Path, limit: Duration) -> Option<Survey> {
    let started = Instant::now();
    let mut found = Survey::default();
    let mut pending = vec![dir.to_path_buf()];
    while let Some(next) = pending.pop() {
        let Ok(entries) = fs::read_dir(&next) else {
            continue;
        };
        // Checked on every entry: one folder may hold millions.
        for entry in entries.flatten() {
            if started.elapsed() > limit {
                return None;
            }
            if entry
                .file_name()
                .to_str()
                .is_some_and(crate::path::is_dot_git)
            {
                found.holds_git = true;
            }
            found.bytes = found.bytes.saturating_add(entry_size(&entry, &mut pending));
        }
    }
    Some(found)
}

/// A file's bytes; a folder is queued and counts as nothing itself.
fn entry_size(entry: &fs::DirEntry, pending: &mut Vec<std::path::PathBuf>) -> u64 {
    match entry.file_type() {
        Ok(kind) if kind.is_dir() => {
            pending.push(entry.path());
            0
        }
        Ok(kind) if kind.is_file() => entry.metadata().map(|meta| meta.len()).unwrap_or(0),
        _ => 0,
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::testing::GIT_CALLS;
    use crate::testing::{Sandbox, commit_all, git, write};
    use crate::{committed_changes, committed_file_diff, create_worktree, remove_worktree};

    #[test]
    fn listing_a_missing_worktree_runs_no_git() {
        let sandbox = Sandbox::new();
        let clone = sandbox.repo("api");
        let path = sandbox.path().join("gone");
        GIT_CALLS.set(0);
        assert!(
            worktree_summary(&clone, &path, "main", None)
                .unwrap()
                .is_none()
        );
        assert_eq!(GIT_CALLS.get(), 0);
        assert!(
            worktree_status(&clone, &path, "main", None)
                .unwrap()
                .branch_exists
        );
    }

    #[test]
    fn listing_a_worktree_only_reads_its_branch_and_uncommitted_files() {
        let sandbox = Sandbox::new();
        let clone = sandbox.repo("api");
        let path = sandbox.path().join("work/api");
        let tree = create_worktree(&clone, &path, "calin/fix", None).unwrap();
        write(&path, "new.txt", "a");
        commit_all(&path, "one change");
        write(&path, "new.txt", "b");
        GIT_CALLS.set(0);
        let summary = worktree_summary(&clone, &path, "calin/fix", Some(&tree.base_ref))
            .unwrap()
            .unwrap();
        assert_eq!(
            (summary.uncommitted, summary.unpushed, summary.upstream),
            (1, 1, false)
        );
        assert!(GIT_CALLS.get() <= 5, "{} git calls", GIT_CALLS.get());
    }

    #[test]
    fn one_file_is_told_uncommitted_whatever_else_is() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("home");
        let file = ".calin/repos.yaml";
        assert!(!has_uncommitted(&repo, file).unwrap());
        write(&repo, "other.txt", "x");
        assert!(!has_uncommitted(&repo, file).unwrap());
        write(&repo, file, "repos:\n");
        assert!(has_uncommitted(&repo, file).unwrap());
        commit_all(&repo, "add");
        assert!(!has_uncommitted(&repo, file).unwrap());
        write(&repo, file, "repos:\n  api: {}\n");
        assert!(has_uncommitted(&repo, file).unwrap());
        assert!(has_uncommitted(&repo, "../x").is_err());
    }

    #[test]
    fn a_worktree_is_counted_until_it_is_gone_and_its_branch_stays() {
        let sandbox = Sandbox::new();
        let clone = sandbox.repo("api");
        let remote = sandbox.dir("remote.git");
        git(&remote, &["init", "-q", "--bare"]);
        git(
            &clone,
            &["remote", "add", "origin", remote.to_str().unwrap()],
        );
        git(&clone, &["push", "-q", "origin", "main"]);
        let path = sandbox.path().join("work/api");
        create_worktree(&clone, &path, "calin/fix", None).unwrap();

        let fresh = worktree_status(&clone, &path, "calin/fix", None).unwrap();
        assert!(fresh.exists && fresh.branch_exists);
        assert_eq!((fresh.uncommitted, fresh.unpushed), (0, 0));
        let size = size_within(&path, Duration::from_secs(30)).unwrap();
        assert!(size > 0);
        // A walk that may take no time at all says it does not know.
        assert_eq!(size_within(&path, Duration::ZERO), None);

        write(&path, "a.txt", "a\n");
        write(&path, "b/c.txt", "c\n");
        let dirty = worktree_status(&clone, &path, "calin/fix", None).unwrap();
        assert_eq!(dirty.uncommitted, 2);
        commit_all(&path, "two files");
        write(&path, "d.txt", "d\n");
        commit_all(&path, "one more");
        let committed = worktree_status(&clone, &path, "calin/fix", None).unwrap();
        assert_eq!((committed.uncommitted, committed.unpushed), (0, 2));
        assert!(!fresh.upstream && !committed.upstream);

        git(&path, &["push", "-q", "origin", "calin/fix"]);
        write(&path, "e.txt", "e\n");
        commit_all(&path, "after the push");
        let pushed = worktree_status(&clone, &path, "calin/fix", None).unwrap();
        assert_eq!(pushed.unpushed, 1);
        assert!(pushed.upstream, "the branch has its own branch on origin");

        remove_worktree(&clone, &path).unwrap();
        let gone = worktree_status(&clone, &path, "calin/fix", None).unwrap();
        assert!(!gone.exists && gone.branch_exists);
        assert_eq!((gone.uncommitted, gone.unpushed), (0, 1));
        assert_eq!(size_within(&path, Duration::from_secs(30)), Some(0));
        let unknown = worktree_status(&clone, &path, "calin/none", None).unwrap();
        assert!(!unknown.branch_exists);
        assert!(
            !worktree_status(&clone, &path, "--all", None)
                .unwrap()
                .branch_exists
        );
    }

    #[test]
    fn commits_another_remote_branch_has_are_pushed_though_the_own_branch_is_behind() {
        let sandbox = Sandbox::new();
        let clone = sandbox.repo("api");
        let remote = sandbox.dir("remote.git");
        git(&remote, &["init", "-q", "--bare"]);
        git(
            &clone,
            &["remote", "add", "origin", remote.to_str().unwrap()],
        );
        git(&clone, &["push", "-q", "origin", "main"]);
        let path = sandbox.path().join("work/api");
        let tree = create_worktree(&clone, &path, "calin/fix", None).unwrap();
        let base = Some(tree.base_ref.as_str());
        write(&path, "a.txt", "a\n");
        commit_all(&path, "pushed on its own branch");
        git(&path, &["push", "-q", "origin", "calin/fix"]);
        write(&path, "b.txt", "b\n");
        commit_all(&path, "merged through main");
        write(&path, "c.txt", "c\n");
        commit_all(&path, "on no remote");
        git(&path, &["push", "-q", "origin", "HEAD~1:refs/heads/main"]);
        git(&clone, &["fetch", "-q", "origin"]);

        let status = worktree_status(&clone, &path, "calin/fix", base).unwrap();
        assert_eq!((status.unpushed, status.upstream), (1, true));
        git(&path, &["push", "-q", "origin", "HEAD:refs/heads/other"]);
        git(&clone, &["fetch", "-q", "origin"]);
        let status = worktree_status(&clone, &path, "calin/fix", base).unwrap();
        assert_eq!((status.unpushed, status.upstream), (0, true));
    }

    #[test]
    fn commits_before_the_base_never_count_as_unpushed() {
        let sandbox = Sandbox::new();
        let clone = sandbox.repo("api");
        write(&clone, "local.txt", "on main only\n");
        commit_all(&clone, "never pushed, before the session");
        let path = sandbox.path().join("work/api");
        let tree = create_worktree(&clone, &path, "calin/fix", None).unwrap();
        write(&path, "a.txt", "a\n");
        commit_all(&path, "the session's");
        let status = worktree_status(&clone, &path, "calin/fix", Some(&tree.base_ref)).unwrap();
        assert_eq!((status.unpushed, status.upstream), (1, false));
    }

    #[test]
    fn a_staged_rename_is_one_uncommitted_path() {
        let sandbox = Sandbox::new();
        let clone = sandbox.repo("api");
        let path = sandbox.path().join("work/api");
        create_worktree(&clone, &path, "calin/fix", None).unwrap();
        write(&path, "old.txt", "same content\nacross the rename\n");
        commit_all(&path, "add");
        git(&path, &["mv", "old.txt", "new.txt"]);
        let status = worktree_status(&clone, &path, "calin/fix", None).unwrap();
        assert_eq!(status.uncommitted, 1);
        assert!(has_uncommitted(&path, "old.txt").unwrap());
        assert!(has_uncommitted(&path, "new.txt").unwrap());
        write(&path, "other.txt", "x\n");
        let status = worktree_status(&clone, &path, "calin/fix", None).unwrap();
        assert_eq!(status.uncommitted, 2);
    }

    #[test]
    fn commits_only_the_worktrees_head_has_and_ignored_paths_are_counted() {
        let sandbox = Sandbox::new();
        let clone = sandbox.repo("api");
        let path = sandbox.path().join("work/api");
        create_worktree(&clone, &path, "calin/fix", None).unwrap();
        let fresh = worktree_status(&clone, &path, "calin/fix", None).unwrap();
        assert_eq!((fresh.stray, fresh.ignored), (0, 0));
        // An ignored file (a `.env`) and a build folder, and a commit on a detached HEAD.
        write(&path, ".gitignore", ".env\ntarget/\n");
        commit_all(&path, "ignore");
        write(&path, ".env", "SECRET=1\n");
        write(&path, "target/app", "bin");
        git(&path, &["checkout", "-q", "--detach"]);
        write(&path, "lost.txt", "lost\n");
        commit_all(&path, "on no branch");
        let status = worktree_status(&clone, &path, "calin/fix", None).unwrap();
        assert_eq!((status.stray, status.ignored), (1, 2));
        // On another branch of its own, its commits stay with that branch.
        git(&path, &["switch", "-q", "-c", "tp-own"]);
        let own = worktree_status(&clone, &path, "calin/fix", None).unwrap();
        assert_eq!(own.stray, 0);
    }

    #[test]
    fn the_changes_of_a_deleted_worktree_are_read_from_its_branch() {
        let sandbox = Sandbox::new();
        let clone = sandbox.repo("api");
        let path = sandbox.path().join("work/api");
        let tree = create_worktree(&clone, &path, "calin/x", None).unwrap();
        write(&path, "README.md", "# readme\nmore\n");
        write(&path, "new.txt", "new\n");
        commit_all(&path, "work");
        write(&path, "lost.txt", "never committed\n");
        remove_worktree(&clone, &path).unwrap();

        let files = committed_changes(&clone, &tree.base_ref, "calin/x").unwrap();
        let listed: Vec<(&str, u32, u32)> = files
            .iter()
            .map(|f| (f.path.as_str(), f.added, f.removed))
            .collect();
        assert_eq!(listed, vec![("README.md", 1, 0), ("new.txt", 1, 0)]);
        let diff = committed_file_diff(&clone, &tree.base_ref, "calin/x", "README.md", None, 1024)
            .unwrap();
        assert_eq!(diff.old.as_deref(), Some("# readme\n"));
        assert_eq!(diff.new.as_deref(), Some("# readme\nmore\n"));
        assert!(
            committed_file_diff(&clone, &tree.base_ref, "calin/x", "lost.txt", None, 1024).is_err()
        );
        assert!(
            committed_file_diff(&clone, &tree.base_ref, "calin/x", "../x", None, 1024).is_err()
        );
        assert!(committed_changes(&clone, &tree.base_ref, "calin/gone").is_err());
    }
}
