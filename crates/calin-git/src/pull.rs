//! Pulling the home repo (workspace spec, section 8). The one thing here that
//! changes a checkout Calin does not own, so it never discards anything: no
//! reset, no forced checkout, no clean, no dropped stash.

use std::path::Path;
use std::time::{Duration, Instant};

use crate::cmd::{Done, Git, no_ssh_prompt, resolve_commit, work_dir};
use crate::error::{Error, Result};
use crate::repo::checked_out_branch;

/// What is left of git's own words in an outcome: a conflict can name
/// hundreds of files.
const MESSAGE_LINES: usize = 6;
const MESSAGE_CHARS: usize = 600;
/// How long undoing a stopped rebase may take; it is local work.
const ABORT_LIMIT: Duration = Duration::from_secs(30);

/// Work the user started in the checkout, which a pull must never get into.
const IN_PROGRESS: [(&str, &str); 5] = [
    ("rebase-merge", "a rebase"),
    ("rebase-apply", "a rebase"),
    ("MERGE_HEAD", "a merge"),
    ("CHERRY_PICK_HEAD", "a cherry-pick"),
    ("REVERT_HEAD", "a revert"),
];

/// How a pull ended.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum PullKind {
    /// The remote had nothing new.
    UpToDate,
    /// New commits came in; local ones were replayed on top, uncommitted
    /// changes are back in place.
    Pulled,
    /// There was nothing to pull from: not a repository, a detached `HEAD`,
    /// no upstream branch, work of the user's in progress.
    NothingToPull { reason: String },
    /// The pull could not be finished without the user. Either a rebase
    /// stopped and was aborted, so the checkout is as it was; or the
    /// uncommitted changes did not fit what came in, and the message says
    /// they are kept in the stash.
    Conflict { message: String },
    /// Offline, refused, timed out, or git failed otherwise; git's words.
    Failed { message: String },
}

/// A pull, and where `HEAD` is after it.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct PullOutcome {
    pub kind: PullKind,
    /// The short hash `HEAD` is on after the attempt.
    pub head: Option<String>,
    /// `HEAD` is on another commit than before the attempt.
    pub moved: bool,
}

/// `git pull --rebase --autostash` in the home repo `dir`, killed with what
/// it started at `limit`. Uncommitted changes are set aside and put back by
/// git, local commits are replayed on the remote's, untracked files stay.
/// Never an error: every way it can end is an outcome. Nothing is asked of
/// a terminal and no editor opens.
pub fn pull_home(dir: &Path, limit: Duration) -> PullOutcome {
    let dir = match work_dir(dir) {
        Ok(dir) => dir,
        Err(err) => return without_head(failure(err)),
    };
    let before = resolve_commit(&dir, "HEAD").ok().flatten();
    let kind = attempt(&dir, limit, before.as_deref()).unwrap_or_else(failure);
    let after = resolve_commit(&dir, "HEAD").ok().flatten();
    PullOutcome {
        kind,
        head: short_head(&dir),
        moved: before != after,
    }
}

fn without_head(kind: PullKind) -> PullOutcome {
    PullOutcome {
        kind,
        head: None,
        moved: false,
    }
}

fn failure(err: Error) -> PullKind {
    match err {
        Error::NotARepository { .. } => nothing("this folder is not a git repository"),
        other => PullKind::Failed {
            message: cap(&other.to_string()),
        },
    }
}

fn nothing(reason: impl Into<String>) -> PullKind {
    PullKind::NothingToPull {
        reason: reason.into(),
    }
}

fn attempt(dir: &Path, limit: Duration, before: Option<&str>) -> Result<PullKind> {
    let deadline = Instant::now() + limit;
    if before.is_none() {
        return Ok(nothing("the repository has no commits yet"));
    }
    let Some(branch) = checked_out_branch(dir)? else {
        return Ok(nothing("HEAD is detached"));
    };
    if let Some(what) = in_progress(dir)? {
        return Ok(nothing(format!("{what} is in progress here")));
    }
    if has_unmerged(dir)? {
        return Ok(PullKind::Conflict {
            message: "An earlier pull left conflicts in the working files. \
                      Resolve them; pulling goes on after that."
                .to_owned(),
        });
    }
    if !has_upstream(dir, &branch)? {
        return Ok(nothing(format!(
            "the branch {branch} has no upstream branch"
        )));
    }

    // `--no-edit` and the two editors: a merge message must never wait for a person.
    let ran = no_ssh_prompt(Git::write(dir))
        .env("GIT_EDITOR", "true")
        .env("GIT_MERGE_AUTOEDIT", "no")
        .args(["-c", "core.editor=true", "pull", "--rebase", "--autostash"])
        .arg("--no-edit")
        .exec_until(deadline, limit);

    // A pull killed at the limit may stop anywhere, so look whatever the end.
    if rebase_in_progress(dir)? {
        abort_rebase(dir)?;
        return Ok(match ran {
            Ok(done) => PullKind::Conflict {
                message: format!(
                    "The rebase stopped and was aborted, so nothing changed here. {}",
                    said_by(&done)
                ),
            },
            Err(err) => PullKind::Failed {
                message: cap(&format!("{err}; the rebase was aborted")),
            },
        });
    }
    let done = match ran {
        Ok(done) => done,
        Err(err) => return Ok(failure(err)),
    };
    if !done.status.success() {
        return Ok(PullKind::Failed {
            message: said_by(&done),
        });
    }
    if has_unmerged(dir)? {
        return Ok(PullKind::Conflict {
            message: "Pulled, but your uncommitted changes do not fit what came in. They are \
                      kept in the stash (git stash list); the working files hold conflict \
                      markers until you resolve them."
                .to_owned(),
        });
    }
    let moved = resolve_commit(dir, "HEAD")?.as_deref() != before;
    Ok(if moved {
        PullKind::Pulled
    } else {
        PullKind::UpToDate
    })
}

fn short_head(dir: &Path) -> Option<String> {
    Git::read(dir)
        .args(["rev-parse", "--short", "--verify", "--quiet", "HEAD"])
        .probe()
        .ok()
        .flatten()
}

/// True when the branch tracks another one: pulling needs where from.
fn has_upstream(dir: &Path, branch: &str) -> Result<bool> {
    let upstream = Git::read(dir)
        .args(["for-each-ref", "--format=%(upstream)"])
        .arg(format!("refs/heads/{branch}"))
        .text()?;
    Ok(!upstream.is_empty())
}

fn has_unmerged(dir: &Path) -> Result<bool> {
    Ok(!Git::read(dir)
        .args(["ls-files", "--unmerged"])
        .text()?
        .is_empty())
}

/// What the user has half done in the checkout, if anything.
fn in_progress(dir: &Path) -> Result<Option<&'static str>> {
    for (name, what) in IN_PROGRESS {
        if git_path_exists(dir, name)? {
            return Ok(Some(what));
        }
    }
    Ok(None)
}

fn rebase_in_progress(dir: &Path) -> Result<bool> {
    Ok(git_path_exists(dir, "rebase-merge")? || git_path_exists(dir, "rebase-apply")?)
}

/// `name` inside the git directory, which is elsewhere in a linked work tree.
fn git_path_exists(dir: &Path, name: &str) -> Result<bool> {
    let path = Git::read(dir)
        .args(["rev-parse", "--git-path", name])
        .text()?;
    // Relative to `dir`; `join` keeps an absolute path as it is.
    Ok(dir.join(path).exists())
}

/// Puts the checkout back as it was before the pull: git also applies the
/// autostash again as it ends the rebase.
fn abort_rebase(dir: &Path) -> Result<()> {
    Git::write(dir)
        .args(["rebase", "--abort"])
        .exec_until(Instant::now() + ABORT_LIMIT, ABORT_LIMIT)?
        .succeeded()
        .map(drop)
}

/// What a finished command said: git writes a conflict list to its standard
/// output and an error to its standard error.
fn said_by(done: &Done) -> String {
    let stdout = String::from_utf8_lossy(&done.stdout);
    // Progress and hints would fill the few lines that are kept.
    let words = [done.stderr.as_str(), stdout.trim()]
        .into_iter()
        .flat_map(str::lines)
        .filter(|line| {
            let line = line.trim_start();
            !(line.starts_with("hint:")
                || line.starts_with("From ")
                || line.starts_with("Rebasing")
                || line.starts_with("Auto-merging")
                || line.contains(" -> "))
        })
        .collect::<Vec<_>>()
        .join("\n");
    if words.trim().is_empty() {
        cap(&done.status.to_string())
    } else {
        cap(&words)
    }
}

/// `text` without the user and password of the addresses in it
/// (`https://user:token@host/…` → `https://host/…`): git repeats the remote's
/// address in its errors, and the message goes to the app.
fn without_credentials(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    let mut rest = text;
    while let Some(at) = rest.find("://") {
        let (before, after) = rest.split_at(at + 3);
        out.push_str(before);
        // The userinfo ends at the first `@` of the authority, which ends at `/`, a quote or a space.
        let authority = after
            .find(|c: char| c == '/' || c == '\'' || c == '"' || c.is_whitespace())
            .unwrap_or(after.len());
        rest = match after[..authority].rfind('@') {
            Some(user) => &after[user + 1..],
            None => after,
        };
    }
    out.push_str(rest);
    out
}

/// The first lines of `text`, one line each, at most a few hundred characters,
/// with no credentials.
fn cap(text: &str) -> String {
    let text = without_credentials(text);
    let lines: Vec<&str> = text
        .lines()
        .map(str::trim)
        .filter(|l| !l.is_empty())
        .collect();
    let mut said = lines
        .iter()
        .take(MESSAGE_LINES)
        .copied()
        .collect::<Vec<_>>()
        .join("\n");
    if said.chars().count() > MESSAGE_CHARS {
        said = said.chars().take(MESSAGE_CHARS).collect::<String>() + "…";
    } else if lines.len() > MESSAGE_LINES {
        said.push_str("\n…");
    }
    said
}

#[cfg(test)]
mod tests {
    use std::path::PathBuf;

    use super::*;
    use crate::testing::{Sandbox, commit_all, git, git_ok, write};

    const LIMIT: Duration = Duration::from_secs(20);

    #[test]
    fn a_message_never_carries_the_credentials_of_a_remote_address() {
        let said = cap(
            "fatal: unable to access 'https://me:s3cret-token@example.com/me/home.git/': 403\n\
             remote: see ssh://git@example.com/me/home.git and mail me@example.com",
        );
        assert!(!said.contains("s3cret-token"), "{said}");
        assert!(
            said.contains("'https://example.com/me/home.git/'"),
            "{said}"
        );
        // A user name alone is no secret, but it goes with the rest of the userinfo.
        assert!(said.contains("ssh://example.com/me/home.git"), "{said}");
        // An address that is not a URL is left alone.
        assert!(said.contains("mail me@example.com"), "{said}");
    }

    /// A bare remote, the home repo cloned from it, and a second clone that
    /// plays another machine.
    struct Pair {
        sandbox: Sandbox,
        home: PathBuf,
        other: PathBuf,
    }

    fn pair() -> Pair {
        let sandbox = Sandbox::new();
        let seed = sandbox.repo("seed");
        let remote = sandbox.dir("remote.git");
        git(&remote, &["init", "-q", "--bare", "-b", "main"]);
        git(
            &seed,
            &["remote", "add", "origin", remote.to_str().unwrap()],
        );
        git(&seed, &["push", "-q", "origin", "main"]);
        let root = sandbox.path().to_path_buf();
        for name in ["home", "other"] {
            git(&root, &["clone", "-q", remote.to_str().unwrap(), name]);
        }
        let (home, other) = (root.join("home"), root.join("other"));
        Pair {
            sandbox,
            home,
            other,
        }
    }

    impl Pair {
        /// A commit from the other machine, pushed.
        fn publish(&self, file: &str, content: &str) -> String {
            write(&self.other, file, content);
            let id = commit_all(&self.other, &format!("remote: {file}"));
            git(&self.other, &["push", "-q", "origin", "main"]);
            id
        }

        fn short(&self) -> String {
            git(&self.home, &["rev-parse", "--short", "HEAD"])
        }
    }

    fn read(dir: &Path, file: &str) -> String {
        std::fs::read_to_string(dir.join(file)).unwrap()
    }

    #[test]
    fn nothing_new_is_up_to_date() {
        let p = pair();
        let before = p.short();
        let outcome = pull_home(&p.home, LIMIT);
        assert_eq!(outcome.kind, PullKind::UpToDate);
        assert_eq!(outcome.head.as_deref(), Some(before.as_str()));
        assert!(!outcome.moved);
    }

    #[test]
    fn a_new_remote_commit_is_fast_forwarded() {
        let p = pair();
        let before = p.short();
        let tip = p.publish("workflows.yaml", "new\n");
        let outcome = pull_home(&p.home, LIMIT);
        assert_eq!(outcome.kind, PullKind::Pulled);
        assert!(outcome.moved);
        assert_ne!(outcome.head.as_deref(), Some(before.as_str()));
        assert!(tip.starts_with(outcome.head.as_deref().unwrap()));
        assert_eq!(read(&p.home, "workflows.yaml"), "new\n");
    }

    #[test]
    fn uncommitted_changes_do_not_block_and_are_kept() {
        let p = pair();
        write(&p.home, "README.md", "# readme\nmine\n");
        write(&p.home, "untracked.txt", "u\n");
        p.publish("other.txt", "theirs\n");
        let outcome = pull_home(&p.home, LIMIT);
        assert_eq!(outcome.kind, PullKind::Pulled);
        assert!(outcome.moved);
        assert_eq!(read(&p.home, "other.txt"), "theirs\n");
        assert_eq!(read(&p.home, "README.md"), "# readme\nmine\n");
        assert_eq!(read(&p.home, "untracked.txt"), "u\n");
        assert_eq!(git(&p.home, &["stash", "list"]), "");
    }

    #[test]
    fn local_commits_are_replayed_on_the_remote_ones() {
        let p = pair();
        write(&p.home, "local.txt", "l\n");
        commit_all(&p.home, "local");
        p.publish("remote.txt", "r\n");
        let outcome = pull_home(&p.home, LIMIT);
        assert_eq!(outcome.kind, PullKind::Pulled);
        assert!(outcome.moved);
        assert_eq!(read(&p.home, "local.txt"), "l\n");
        assert_eq!(read(&p.home, "remote.txt"), "r\n");
        // A rebase, not a merge: the history stays a line.
        assert_eq!(git(&p.home, &["log", "--merges", "--format=%h"]), "");
        assert_eq!(
            git(&p.home, &["log", "--format=%s", "-3"]),
            "local\nremote: remote.txt\ninitial"
        );
    }

    #[test]
    fn a_conflicting_local_commit_aborts_and_leaves_the_checkout_as_it_was() {
        let p = pair();
        write(&p.home, "README.md", "# local\n");
        commit_all(&p.home, "local");
        write(&p.home, "dirty.txt", "d\n");
        git(&p.home, &["add", "dirty.txt"]);
        let before = p.short();
        p.publish("README.md", "# remote\n");
        let outcome = pull_home(&p.home, LIMIT);
        let PullKind::Conflict { message } = &outcome.kind else {
            panic!("expected a conflict, got {:?}", outcome.kind);
        };
        assert!(message.contains("README.md"), "{message}");
        assert!(!outcome.moved);
        assert_eq!(outcome.head.as_deref(), Some(before.as_str()));
        assert_eq!(read(&p.home, "README.md"), "# local\n");
        // The staged change that was set aside came back too.
        assert_eq!(git(&p.home, &["status", "--short"]), "A  dirty.txt");
        assert_eq!(git(&p.home, &["stash", "list"]), "");
        assert!(!rebase_in_progress(&p.home).unwrap());
    }

    #[test]
    fn a_conflicting_uncommitted_change_is_kept_in_the_stash_and_said_so() {
        let p = pair();
        write(&p.home, "README.md", "# mine\n");
        p.publish("README.md", "# theirs\n");
        let outcome = pull_home(&p.home, LIMIT);
        let PullKind::Conflict { message } = &outcome.kind else {
            panic!("expected a conflict, got {:?}", outcome.kind);
        };
        assert!(message.contains("stash"), "{message}");
        // The pull itself went through.
        assert!(outcome.moved);
        assert_eq!(git(&p.home, &["stash", "list"]).lines().count(), 1);
        assert_eq!(git(&p.home, &["show", "stash@{0}:README.md"]), "# mine");

        // The next attempt leaves the unresolved files alone and says so.
        let again = pull_home(&p.home, LIMIT);
        assert!(matches!(again.kind, PullKind::Conflict { .. }), "{again:?}");
        assert!(!again.moved);
        assert_eq!(git(&p.home, &["stash", "list"]).lines().count(), 1);
    }

    #[test]
    fn a_branch_without_an_upstream_has_nothing_to_pull() {
        let p = pair();
        git(&p.home, &["checkout", "-q", "-b", "lone"]);
        let outcome = pull_home(&p.home, LIMIT);
        let PullKind::NothingToPull { reason } = &outcome.kind else {
            panic!("expected nothing to pull, got {:?}", outcome.kind);
        };
        assert!(reason.contains("no upstream"), "{reason}");
        assert!(!outcome.moved);
        assert!(outcome.head.is_some());
    }

    #[test]
    fn a_detached_head_has_nothing_to_pull() {
        let p = pair();
        git(&p.home, &["checkout", "-q", "--detach"]);
        let outcome = pull_home(&p.home, LIMIT);
        assert_eq!(
            outcome.kind,
            PullKind::NothingToPull {
                reason: "HEAD is detached".to_owned()
            }
        );
    }

    #[test]
    fn work_the_user_started_is_left_alone() {
        let p = pair();
        write(&p.home, "README.md", "# local\n");
        commit_all(&p.home, "local");
        p.publish("README.md", "# remote\n");
        // A merge of the user's own that stopped on a conflict.
        assert!(!git_ok(&p.home, &["pull", "--no-rebase", "--no-edit"]));
        let outcome = pull_home(&p.home, LIMIT);
        assert!(
            matches!(outcome.kind, PullKind::NothingToPull { .. }),
            "{outcome:?}"
        );
        assert!(git_path_exists(&p.home, "MERGE_HEAD").unwrap());
    }

    #[test]
    fn a_folder_that_is_not_a_repository_has_nothing_to_pull() {
        let sandbox = Sandbox::new();
        let plain = sandbox.dir("plain");
        let outcome = pull_home(&plain, LIMIT);
        assert!(
            matches!(outcome.kind, PullKind::NothingToPull { .. }),
            "{outcome:?}"
        );
        assert_eq!(outcome.head, None);
        assert!(!outcome.moved);
        let missing = pull_home(&sandbox.path().join("missing"), LIMIT);
        assert!(
            matches!(missing.kind, PullKind::Failed { .. }),
            "{missing:?}"
        );
    }

    #[test]
    fn an_unreachable_remote_fails_with_gits_words() {
        let p = pair();
        let gone = p.sandbox.path().join("gone.git");
        git(
            &p.home,
            &["remote", "set-url", "origin", gone.to_str().unwrap()],
        );
        let before = p.short();
        let started = Instant::now();
        let outcome = pull_home(&p.home, LIMIT);
        assert!(started.elapsed() < Duration::from_secs(10));
        let PullKind::Failed { message } = &outcome.kind else {
            panic!("expected a failure, got {:?}", outcome.kind);
        };
        assert!(!message.is_empty());
        assert!(!outcome.moved);
        assert_eq!(outcome.head.as_deref(), Some(before.as_str()));
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn a_remote_that_never_answers_is_cut_off_at_the_limit() {
        let p = pair();
        let silent = p.sandbox.path().join("silent-upload-pack");
        crate::testing::write_executable(&silent, "#!/bin/sh\nexec sleep 30\n");
        git(
            &p.home,
            &[
                "config",
                "remote.origin.uploadpack",
                silent.to_str().unwrap(),
            ],
        );
        let started = Instant::now();
        let outcome = pull_home(&p.home, Duration::from_millis(400));
        assert!(started.elapsed() < Duration::from_secs(5));
        let PullKind::Failed { message } = &outcome.kind else {
            panic!("expected a timeout, got {:?}", outcome.kind);
        };
        assert!(message.contains("timed out"), "{message}");
    }

    #[test]
    fn a_long_message_is_cut_to_a_few_lines() {
        let many = (0..20)
            .map(|n| format!("line {n}"))
            .collect::<Vec<_>>()
            .join("\n");
        let said = cap(&many);
        assert_eq!(said.lines().count(), MESSAGE_LINES + 1);
        assert!(said.ends_with('…'));
        assert!(cap(&"x".repeat(5000)).chars().count() <= MESSAGE_CHARS + 1);
    }
}
