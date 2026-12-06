//! What a session produced that the Artifacts view shows (design spec,
//! "Artifacts"): found by looking at the files, never by what the agent said
//! it wrote.

use std::collections::HashSet;
use std::fs;
use std::path::Path;
use std::time::UNIX_EPOCH;

use calin_proto::ArtifactKind;

use crate::cmd::{Git, require_commit, work_dir};
use crate::content::read_capped;
use crate::error::{Error, Result};
use crate::path::{is_dot_git, metadata_no_follow, resolve_no_follow};

/// Folders that hold other people's files: dependencies and build output.
/// They are ignored by every repo and are full of pages and Markdown that no
/// session wrote.
///
/// `.worktrees` is where Calin keeps other sessions' worktrees: a `live` repo is
/// the clone itself, and those checkouts are not its files.
const SKIPPED_DIRS: [&str; 10] = [
    ".worktrees",
    "node_modules",
    "target",
    "dist",
    "build",
    "vendor",
    ".venv",
    "venv",
    "__pycache__",
    ".cache",
];

/// At most this many artifacts are listed, the most recently changed first.
pub const MAX_ARTIFACTS: usize = 200;

/// The walk looks at no more than this many directory entries, files and
/// folders alike, so a huge tree cannot make one listing run for long.
const MAX_VISITED: usize = 50_000;

/// One artifact found in a work directory.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct FoundArtifact {
    /// Relative to the directory, with `/` separators.
    pub path: String,
    pub kind: ArtifactKind,
    pub size: u64,
    /// Unix milliseconds.
    pub modified: i64,
}

/// The files of `dir` that the session working in it produced: a file of an
/// artifact kind ([`ArtifactKind::of`]) that
///
/// - was last modified at or after `since` (Unix milliseconds: when the
///   session began), and
/// - is new or changed against the commit `base`, **whether or not git
///   ignores it**. An agent's tools write into ignored folders (archify's
///   `.archify/`), so `.gitignore` says nothing about whether a file is
///   the session's output. Without a `base` (a folder that is no repository)
///   every such file counts.
///
/// Dependency and build folders ([`SKIPPED_DIRS`]), `.git`, and any folder
/// that holds a `.git` of its own (a nested checkout, which is another
/// repository's files) are not entered. Symbolic links are never followed or
/// listed. At most [`MAX_VISITED`] entries are looked at. Newest first, at
/// most [`MAX_ARTIFACTS`].
///
/// With a `base`, `dir` must be the root of a work tree and `base` a commit.
pub fn find_artifacts(dir: &Path, base: Option<&str>, since: i64) -> Result<Vec<FoundArtifact>> {
    find_in(dir, base, since, MAX_VISITED)
}

fn find_in(
    dir: &Path,
    base: Option<&str>,
    since: i64,
    max_visited: usize,
) -> Result<Vec<FoundArtifact>> {
    let dir = work_dir(dir)?;
    let tracked = match base {
        Some(base) => Some(Tracked::read(&dir, &require_commit(&dir, base)?)?),
        None => None,
    };
    let mut found = Vec::new();
    let mut folders = vec![String::new()];
    let mut visited = 0usize;
    'walk: while let Some(folder) = folders.pop() {
        let here = dir.join(&folder);
        // The root has the checkout's own `.git`; below it, one marks another repository.
        if !folder.is_empty() && here.join(".git").symlink_metadata().is_ok() {
            continue;
        }
        let Ok(read) = fs::read_dir(&here) else {
            continue; // gone while we walk: an agent deletes folders
        };
        for entry in read.flatten() {
            visited += 1;
            if visited > max_visited {
                break 'walk;
            }
            let (Ok(name), Ok(kind)) = (entry.file_name().into_string(), entry.file_type()) else {
                continue;
            };
            let path = if folder.is_empty() {
                name.clone()
            } else {
                format!("{folder}/{name}")
            };
            if kind.is_dir() {
                if !is_dot_git(&name) && !SKIPPED_DIRS.contains(&name.as_str()) {
                    folders.push(path);
                }
                continue;
            }
            let (true, Some(artifact_kind), Ok(meta)) =
                (kind.is_file(), ArtifactKind::of(&name), entry.metadata())
            else {
                continue;
            };
            let modified = meta
                .modified()
                .ok()
                .and_then(|time| time.duration_since(UNIX_EPOCH).ok())
                .map_or(0, |since_epoch| {
                    i64::try_from(since_epoch.as_millis()).unwrap_or(i64::MAX)
                });
            if modified < since || tracked.as_ref().is_some_and(|t| t.is_untouched(&path)) {
                continue;
            }
            found.push(FoundArtifact {
                path,
                kind: artifact_kind,
                size: meta.len(),
                modified,
            });
        }
    }
    found.sort_by(|a, b| {
        b.modified
            .cmp(&a.modified)
            .then_with(|| a.path.cmp(&b.path))
    });
    found.truncate(MAX_ARTIFACTS);
    Ok(found)
}

/// What git knows of the files of a work directory.
struct Tracked {
    /// Every path in the index.
    indexed: HashSet<Vec<u8>>,
    /// The indexed paths whose content differs from the base commit.
    changed: HashSet<Vec<u8>>,
}

impl Tracked {
    fn read(dir: &Path, base: &str) -> Result<Self> {
        let paths = |git: Git| -> Result<HashSet<Vec<u8>>> {
            Ok(git
                .run()?
                .split(|byte| *byte == 0)
                .filter(|path| !path.is_empty())
                .map(<[u8]>::to_vec)
                .collect())
        };
        Ok(Self {
            indexed: paths(Git::read(dir).args(["ls-files", "-z", "--"]))?,
            changed: paths(Git::read(dir).args([
                "diff",
                "--name-only",
                "-z",
                "--no-renames",
                "--no-ext-diff",
                base,
                "--",
            ]))?,
        })
    }

    /// True for a file that is in the base and has not changed since: the
    /// session did not produce it.
    fn is_untouched(&self, path: &str) -> bool {
        self.indexed.contains(path.as_bytes()) && !self.changed.contains(path.as_bytes())
    }
}

/// The bytes of the artifact `path` inside the work directory `dir`.
///
/// `path` goes through the same checks as [`resolve_path`](crate::resolve_path):
/// it cannot leave `dir`, reach `.git`, or go through a symbolic link on the
/// way that leads outside. The file itself must not be a symbolic link at
/// all, whatever it points at: a link named `x.html` to `.env` would
/// otherwise pass the kind check on its name. Only a regular file of an
/// artifact kind is read, so the route that serves it cannot be used to
/// fetch any other file of the checkout.
///
/// [`Error::InvalidPath`] for an unsafe path, a link, another kind of file or
/// a file larger than `max_bytes`; [`Error::NotFound`] when there is no such
/// file.
pub fn read_artifact(dir: &Path, path: &str, max_bytes: u64) -> Result<Vec<u8>> {
    let at = resolve_no_follow(dir, path)?;
    if ArtifactKind::of(&at.rel).is_none() {
        return Err(Error::invalid_path(path, "is not an artifact"));
    }
    let Some(meta) = metadata_no_follow(&at.abs)? else {
        return Err(Error::NotFound(at.abs.display().to_string()));
    };
    if meta.is_symlink() {
        return Err(Error::invalid_path(path, "is a symlink"));
    }
    if !meta.is_file() {
        return Err(Error::invalid_path(path, "is not a regular file"));
    }
    read_capped(&at.abs, max_bytes)?
        .ok_or_else(|| Error::invalid_path(path, "is too large to show"))
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::testing::{Sandbox, commit_all, git, write};

    fn paths(found: &[FoundArtifact]) -> Vec<&str> {
        let mut paths: Vec<&str> = found.iter().map(|f| f.path.as_str()).collect();
        paths.sort_unstable();
        paths
    }

    #[test]
    fn a_file_in_an_ignored_folder_is_found_though_changes_does_not_list_it() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("repo");
        let base = git(&repo, &["rev-parse", "HEAD"]);
        write(&repo, ".gitignore", ".archify/\n");
        write(&repo, ".archify/arch-x-1/x.html", "<html/>");

        let listed = crate::changes(&repo, &base).unwrap();
        assert!(
            listed.iter().all(|file| !file.path.contains(".archify")),
            "{listed:?}"
        );
        let found = find_artifacts(&repo, Some(&base), 0).unwrap();
        assert_eq!(paths(&found), [".archify/arch-x-1/x.html"]);
        assert_eq!(found[0].kind, ArtifactKind::Html);
        assert_eq!(found[0].size, 7);
    }

    #[test]
    fn only_what_the_session_made_or_changed_counts() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("repo");
        write(&repo, "docs/old.md", "old\n");
        write(&repo, "docs/edited.md", "v1\n");
        let base = commit_all(&repo, "docs");
        write(&repo, "docs/edited.md", "v2\n");
        write(&repo, "docs/new.md", "new\n");
        write(&repo, "docs/shot.png", "png");
        write(&repo, "docs/notes.txt", "not a kind");
        write(&repo, "node_modules/p/README.md", "dependency");
        write(&repo, "target/doc/index.html", "build output");

        let found = find_artifacts(&repo, Some(&base), 0).unwrap();
        assert_eq!(
            paths(&found),
            ["docs/edited.md", "docs/new.md", "docs/shot.png"]
        );

        // Committed work counts as much as work in progress.
        commit_all(&repo, "work");
        assert_eq!(find_artifacts(&repo, Some(&base), 0).unwrap().len(), 3);
    }

    #[test]
    fn a_file_older_than_the_session_is_not_its_output() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("repo");
        let base = git(&repo, &["rev-parse", "HEAD"]);
        write(&repo, "left-over.html", "<html/>");
        let future = i64::MAX;
        assert!(
            find_artifacts(&repo, Some(&base), future)
                .unwrap()
                .is_empty()
        );
        assert_eq!(find_artifacts(&repo, Some(&base), 0).unwrap().len(), 1);
    }

    #[test]
    fn a_folder_that_is_no_repository_lists_every_file_of_a_kind() {
        let sandbox = Sandbox::new();
        let work = sandbox.dir("work");
        write(&work, ".archify/a/a.html", "<html/>");
        write(&work, "report.md", "# r\n");
        let found = find_artifacts(&work, None, 0).unwrap();
        assert_eq!(paths(&found), [".archify/a/a.html", "report.md"]);
    }

    #[test]
    fn a_link_is_never_followed_or_listed() {
        let sandbox = Sandbox::new();
        let work = sandbox.dir("work");
        let outside = sandbox.dir("outside");
        write(&outside, "secret.html", "secret");
        std::os::unix::fs::symlink(outside.join("secret.html"), work.join("l.html")).unwrap();
        std::os::unix::fs::symlink(&outside, work.join("folder")).unwrap();
        assert!(find_artifacts(&work, None, 0).unwrap().is_empty());
    }

    #[test]
    fn at_most_the_limit_is_listed() {
        let sandbox = Sandbox::new();
        let work = sandbox.dir("work");
        for n in 0..MAX_ARTIFACTS + 5 {
            write(&work, &format!("{n}.md"), "x");
        }
        assert_eq!(find_artifacts(&work, None, 0).unwrap().len(), MAX_ARTIFACTS);
    }

    #[test]
    fn another_sessions_worktree_under_a_live_clone_is_not_entered() {
        let sandbox = Sandbox::new();
        let clone = sandbox.repo("clone");
        let base = git(&clone, &["rev-parse", "HEAD"]);
        write(&clone, ".gitignore", ".worktrees/\n");
        write(&clone, ".worktrees/other-session/page.html", "<html/>");
        write(&clone, "mine.html", "<html/>");
        let found = find_artifacts(&clone, Some(&base), 0).unwrap();
        assert_eq!(paths(&found), ["mine.html"]);
    }

    #[test]
    fn a_nested_checkout_is_not_entered() {
        let sandbox = Sandbox::new();
        let work = sandbox.dir("work");
        write(&work, "repo-a/.git", "gitdir: /elsewhere");
        write(&work, "repo-a/plan.md", "# a\n");
        write(&work, "repo-b/.git/HEAD", "ref");
        write(&work, "repo-b/plan.md", "# b\n");
        write(&work, "notes/plan.md", "# mine\n");
        let found = find_artifacts(&work, None, 0).unwrap();
        assert_eq!(paths(&found), ["notes/plan.md"]);
    }

    #[test]
    fn the_walk_stops_after_the_entries_it_may_visit() {
        let sandbox = Sandbox::new();
        let work = sandbox.dir("work");
        for n in 0..20 {
            write(&work, &format!("dir/{n}.md"), "x");
        }
        let found = find_in(&work, None, 0, 5).unwrap();
        assert!(found.len() <= 5, "{}", found.len());
        assert_eq!(find_in(&work, None, 0, 1000).unwrap().len(), 20);
    }

    #[test]
    fn a_link_inside_the_directory_is_refused_whatever_it_points_at() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("repo");
        write(&repo, ".env", "SECRET=1");
        write(&repo, "a.html", "<html/>");
        std::os::unix::fs::symlink(".env", repo.join("x.html")).unwrap();
        std::os::unix::fs::symlink("a.html", repo.join("b.html")).unwrap();
        for link in ["x.html", "b.html"] {
            assert!(
                matches!(
                    read_artifact(&repo, link, 100),
                    Err(Error::InvalidPath { .. })
                ),
                "{link}"
            );
        }
    }

    #[test]
    fn reading_refuses_what_is_not_an_artifact_or_leaves_the_directory() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("repo");
        let outside = sandbox.dir("outside");
        write(&outside, "secret.html", "secret");
        write(&repo, "a.html", "<html/>");
        write(&repo, "big.md", "0123456789");
        std::os::unix::fs::symlink(outside.join("secret.html"), repo.join("l.html")).unwrap();

        assert_eq!(read_artifact(&repo, "a.html", 100).unwrap(), b"<html/>");
        for bad in [
            "src",
            "../outside/secret.html",
            "l.html",
            ".git/x.html",
            "a.txt",
            "",
        ] {
            assert!(
                matches!(
                    read_artifact(&repo, bad, 100),
                    Err(Error::InvalidPath { .. })
                ),
                "{bad}"
            );
        }
        assert!(matches!(
            read_artifact(&repo, "big.md", 5),
            Err(Error::InvalidPath { .. })
        ));
        assert!(matches!(
            read_artifact(&repo, "absent.md", 5),
            Err(Error::NotFound(_))
        ));
    }
}
