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
    let clone = work_dir(clone)?;
    let exists = path.join(".git").exists();
    let tip = branch_tip(&clone, branch)?;
    let pushed = match &tip {
        Some(_) => resolve_commit(&clone, &format!("refs/remotes/origin/{branch}"))?,
        None => None,
    };
    let unpushed = match &tip {
        Some(tip) => unpushed(&clone, tip, pushed.as_deref(), base)?,
        None => 0,
    };
    Ok(WorktreeStatus {
        exists,
        branch_exists: tip.is_some(),
        uncommitted: if exists { uncommitted(path)? } else { 0 },
        unpushed,
        upstream: pushed.is_some(),
    })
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
    let dir = work_dir(dir)?;
    let status = Git::read(&dir)
        .args([
            "status",
            "--porcelain",
            "-z",
            "--no-renames",
            "--untracked-files=all",
        ])
        .run()?;
    let entries = status.split(|b| *b == 0).filter(|e| !e.is_empty()).count();
    Ok(u32::try_from(entries).unwrap_or(u32::MAX))
}

/// Commits of `tip` that no remote has: none on its own `origin` branch
/// (`pushed`), or, without one, on any remote branch.
fn unpushed(clone: &Path, tip: &str, pushed: Option<&str>, base: Option<&str>) -> Result<u32> {
    let mut range: Vec<String> = match pushed {
        Some(pushed) => vec![tip.to_owned(), "--not".to_owned(), pushed.to_owned()],
        None => vec![tip.to_owned(), "--not".to_owned(), "--remotes".to_owned()],
    };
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
    let started = Instant::now();
    let mut total: u64 = 0;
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
            total = total.saturating_add(entry_size(&entry, &mut pending));
        }
    }
    Some(total)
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
    use crate::testing::{Sandbox, commit_all, git, write};
    use crate::{committed_changes, committed_file_diff, create_worktree, remove_worktree};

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
