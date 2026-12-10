//! A repo's `clean` command, run in a worktree before its build folders are
//! freed (workspace spec, section 5, "Freeing build folders"). It runs as a
//! setup command does; what it changed among the tracked files is reported,
//! never undone.

use std::path::Path;
use std::sync::atomic::AtomicBool;
use std::time::Duration;

use crate::cmd::{Git, work_dir};
use crate::error::Result;
use crate::setup::{SetupEnd, run_setup};

/// A clean command that ran, however it ended.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct CleanRun {
    pub end: SetupEnd,
    /// The end of what it wrote, as [`run_setup`] keeps it.
    pub output: String,
    /// Tracked files whose state in `git status` it changed, relative to
    /// the worktree, sorted.
    pub changed_tracked: Vec<String>,
}

/// Runs `command` in the worktree `dir` as [`run_setup`] runs a setup command
/// (own process group, killed at `limit`), and compares the tracked files'
/// status before and after. A file that had changes before and was changed
/// again keeps its status line, so it is not seen.
pub fn run_clean(dir: &Path, command: &str, limit: Duration) -> Result<CleanRun> {
    let root = work_dir(dir)?;
    let before = tracked_status(&root)?;
    let ran = run_setup(&root, command, limit, &AtomicBool::new(false))?;
    let after = tracked_status(&root)?;
    let mut changed_tracked: Vec<String> = after
        .iter()
        .filter(|entry| !before.contains(entry))
        .chain(before.iter().filter(|entry| !after.contains(entry)))
        .map(|(_, path)| path.clone())
        .collect();
    changed_tracked.sort();
    changed_tracked.dedup();
    Ok(CleanRun {
        end: ran.end,
        output: ran.output,
        changed_tracked,
    })
}

/// Each tracked file with changes, as `(status, path)`.
fn tracked_status(root: &Path) -> Result<Vec<(String, String)>> {
    let listing = Git::read(root)
        .args(["status", "--porcelain", "-z", "--untracked-files=no"])
        .run()?;
    let mut entries = Vec::new();
    let mut records = listing.split(|b| *b == 0).filter(|r| !r.is_empty());
    while let Some(record) = records.next() {
        let record = String::from_utf8_lossy(record);
        let (status, path) = record.split_at(record.len().min(3));
        let status = status.trim_end().to_owned();
        // A rename or copy is followed by the path it came from.
        if status.contains(['R', 'C']) {
            records.next();
        }
        entries.push((status, path.to_owned()));
    }
    Ok(entries)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::testing::{Sandbox, commit_all, write};

    const LIMIT: Duration = Duration::from_secs(30);

    #[test]
    fn a_clean_that_deletes_a_tracked_file_says_so_and_nothing_is_restored() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("web");
        write(&repo, ".gitignore", "node_modules/\n");
        write(&repo, "yarn.lock", "lock\n");
        write(&repo, "already.txt", "one\n");
        commit_all(&repo, "lock");
        write(&repo, "node_modules/a.js", "x");
        // Changed before the clean ran: not the clean's doing.
        write(&repo, "already.txt", "two\n");

        let ran = run_clean(&repo, "rm yarn.lock && rm -rf node_modules", LIMIT).unwrap();

        assert_eq!(ran.end, SetupEnd::Succeeded);
        assert_eq!(ran.changed_tracked, ["yarn.lock"]);
        assert!(!repo.join("yarn.lock").exists());
        assert!(!repo.join("node_modules").exists());
    }

    #[test]
    fn a_clean_that_touches_only_ignored_files_changes_nothing_tracked() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("api");
        write(&repo, ".gitignore", "target/\n");
        commit_all(&repo, "ignore");
        write(&repo, "target/debug/app", "x");
        let ran = run_clean(&repo, "rm -rf target; echo done", LIMIT).unwrap();
        assert_eq!(ran.end, SetupEnd::Succeeded);
        assert_eq!(ran.output, "done\n");
        assert!(ran.changed_tracked.is_empty());
    }

    #[test]
    fn a_failing_or_slow_clean_ends_as_such() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("api");
        let failed = run_clean(&repo, "exit 4", LIMIT).unwrap();
        assert_eq!(failed.end, SetupEnd::Failed("exit status: 4".to_owned()));
        let slow = run_clean(&repo, "sleep 60", Duration::from_millis(200)).unwrap();
        assert_eq!(slow.end, SetupEnd::TimedOut);
    }
}
