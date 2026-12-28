//! What a session produced that the Artifacts view shows (design spec,
//! "Artifacts"): found by looking at the files, never by what the agent said
//! it wrote.

use std::collections::HashSet;
use std::fs;
use std::path::Path;
use std::time::UNIX_EPOCH;

use calin_proto::ArtifactKind;

use crate::cmd::{Git, work_dir};
use crate::content::read_capped;
use crate::error::{Error, Result};
use crate::path::{is_dot_git, metadata_no_follow, resolve_no_follow};

const SKIPPED_DIRS: &[&str] = &[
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
    "coverage",
    "htmlcov",
    "lcov-report",
    ".nyc_output",
    ".pytest_cache",
    "test-results",
    "test-reports",
    "playwright-report",
    "blob-report",
    "allure-results",
    "allure-report",
    "__snapshots__",
    "__image_snapshots__",
];

fn skip_directory(folder: &str, name: &str) -> bool {
    is_dot_git(name)
        || SKIPPED_DIRS.contains(&name)
        || name.ends_with("-snapshots")
        || matches!(
            (folder.rsplit('/').next(), name),
            (
                Some("e2e" | "cypress" | "tests" | "test"),
                "screenshots" | "shots"
            )
        )
}

/// Where the archify skill writes its pages by default, one folder per request.
const ARCHIFY_FOLDER: &str = ".archify";

/// At most this many files for the user are listed, and as many other files.
const MAX_PER_GROUP: usize = 200;

/// The walk looks at no more than this many directory entries, files and folders
/// alike, in each folder that can hold files for the user and as many in all the
/// rest, so a huge tree cannot make one listing run for long.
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
    /// Meant for the user to open, not an agent's working file.
    pub for_user: bool,
}

/// Sorts `files` newest first, then by path, and keeps the [`MAX_PER_GROUP`]
/// most recent of each group. `key` answers whether a file is for the user,
/// when it was modified and its path.
pub fn keep_most_recent<T>(files: &mut Vec<T>, key: impl Fn(&T) -> (bool, i64, &str)) {
    files.sort_by(|a, b| {
        let ((_, a_modified, a_path), (_, b_modified, b_path)) = (key(a), key(b));
        b_modified.cmp(&a_modified).then_with(|| a_path.cmp(b_path))
    });
    let (mut for_user, mut other) = (0, 0);
    files.retain(|file| {
        let group = if key(file).0 {
            &mut for_user
        } else {
            &mut other
        };
        *group += 1;
        *group <= MAX_PER_GROUP
    });
}

/// List untracked artifacts modified since `since` (Unix milliseconds), newest first.
/// `dir` is a worktree root or a session work folder; `user_folder` is the folder
/// directly in it, if any, whose own files are for the user. Ignored files count
/// outside skipped build, dependency and test output directories. The walk skips
/// links and nested repositories, and limits each group as [`keep_most_recent`] does.
pub fn find_artifacts(
    dir: &Path,
    user_folder: Option<&str>,
    since: i64,
) -> Result<Vec<FoundArtifact>> {
    find_in(dir, user_folder, since, MAX_VISITED)
}

fn is_for_user(path: &str, user_folder: Option<&str>) -> bool {
    let Some((folder, name)) = path.rsplit_once('/') else {
        return false;
    };
    let archify_page = matches!(folder.split_once('/'), Some((ARCHIFY_FOLDER, request)) if !request.contains('/'))
        && name.ends_with(".html")
        && !name.ends_with(".visual-check.html");
    archify_page || user_folder == Some(folder)
}

fn find_in(
    dir: &Path,
    user_folder: Option<&str>,
    since: i64,
    max_visited: usize,
) -> Result<Vec<FoundArtifact>> {
    let dir = work_dir(dir)?;
    let tracked = tracked_paths(&dir)?;
    let mut found = Vec::new();
    let mut first: Vec<&str> = Vec::new();
    for folder in [user_folder, Some(ARCHIFY_FOLDER)].into_iter().flatten() {
        if metadata_no_follow(&dir.join(folder))?.is_some_and(|meta| meta.is_dir()) {
            first.push(folder);
        }
    }
    let mut later = Vec::new();
    for start in first.iter().copied().chain([""]) {
        let whole = start.is_empty();
        let mut folders = if whole {
            std::mem::take(&mut later)
        } else {
            Vec::new()
        };
        folders.push(start.to_owned());
        let mut visited = 0usize;
        'walk: while let Some(folder) = folders.pop() {
            let Some(read) = folder_entries(&dir, &folder) else {
                continue;
            };
            for entry in read.flatten() {
                visited += 1;
                if visited > max_visited {
                    break 'walk;
                }
                let (Ok(name), Ok(kind)) = (entry.file_name().into_string(), entry.file_type())
                else {
                    continue;
                };
                let path = if folder.is_empty() {
                    name.clone()
                } else {
                    format!("{folder}/{name}")
                };
                if kind.is_dir() {
                    if skip_directory(&folder, &name) || first.contains(&path.as_str()) {
                        continue;
                    }
                    if whole || folder == ARCHIFY_FOLDER {
                        folders.push(path);
                    } else {
                        later.push(path);
                    }
                } else if kind.is_file() {
                    found.extend(untracked_artifact(
                        &entry,
                        path,
                        &tracked,
                        user_folder,
                        since,
                    ));
                }
            }
        }
    }
    keep_most_recent(&mut found, |one| (one.for_user, one.modified, &one.path));
    Ok(found)
}

fn folder_entries(root: &Path, folder: &str) -> Option<fs::ReadDir> {
    let here = root.join(folder);
    if !folder.is_empty() && here.join(".git").symlink_metadata().is_ok() {
        return None;
    }
    fs::read_dir(here).ok()
}

fn untracked_artifact(
    entry: &fs::DirEntry,
    path: String,
    tracked: &HashSet<Vec<u8>>,
    user_folder: Option<&str>,
    since: i64,
) -> Option<FoundArtifact> {
    let kind = ArtifactKind::of(&path)?;
    if tracked.contains(path.as_bytes()) {
        return None;
    }
    let meta = entry.metadata().ok()?;
    let modified = meta
        .modified()
        .ok()
        .and_then(|time| time.duration_since(UNIX_EPOCH).ok())
        .map_or(0, |since_epoch| {
            i64::try_from(since_epoch.as_millis()).unwrap_or(i64::MAX)
        });
    (modified >= since).then(|| FoundArtifact {
        for_user: is_for_user(&path, user_folder),
        path,
        kind,
        size: meta.len(),
        modified,
    })
}

fn tracked_paths(dir: &Path) -> Result<HashSet<Vec<u8>>> {
    if metadata_no_follow(&dir.join(".git"))?.is_none() {
        return Ok(HashSet::new());
    }
    Ok(Git::read(dir)
        .args(["ls-files", "-z", "--"])
        .run()?
        .split(|byte| *byte == 0)
        .filter(|path| !path.is_empty())
        .map(<[u8]>::to_vec)
        .collect())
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
        let found = find_artifacts(&repo, None, 0).unwrap();
        assert_eq!(paths(&found), [".archify/arch-x-1/x.html"]);
        assert_eq!(found[0].kind, ArtifactKind::Html);
        assert_eq!(found[0].size, 7);
    }

    #[test]
    fn only_untracked_files_are_listed_even_after_staging_and_committing() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("repo");
        write(&repo, "AGENTS.md", "v1\n");
        write(&repo, "docs/diagram.svg", "v1\n");
        commit_all(&repo, "docs");
        write(&repo, "README.md", "edited\n");
        write(&repo, "AGENTS.md", "v2\n");
        write(&repo, "docs/diagram.svg", "v2\n");
        write(&repo, "docs/README.md", "new\n");
        write(&repo, "docs/shot.png", "png");
        write(&repo, "docs/notes.txt", "not a kind");
        write(&repo, "node_modules/p/README.md", "dependency");
        write(&repo, "target/doc/index.html", "build output");

        let found = find_artifacts(&repo, None, 0).unwrap();
        assert_eq!(paths(&found), ["docs/README.md", "docs/shot.png"]);
        git(&repo, &["add", "docs/shot.png"]);
        let staged = find_artifacts(&repo, None, 0).unwrap();
        assert_eq!(paths(&staged), ["docs/README.md"]);
        commit_all(&repo, "work");
        assert!(find_artifacts(&repo, None, 0).unwrap().is_empty());
    }

    #[test]
    fn test_output_is_skipped_without_hiding_ordinary_reports_or_screenshots() {
        let sandbox = Sandbox::new();
        let work = sandbox.dir("work");
        for path in [
            "app/coverage/index.html",
            "app/htmlcov/index.html",
            "app/test-results/run/failure.png",
            "playwright-report/index.html",
            "tests/__snapshots__/example.md",
            "app/login.spec.ts-snapshots/desktop.png",
            "app/cypress/screenshots/login.png",
            "e2e/shots/desktop.png",
            "app/e2e/screenshots/phone.png",
            "docs/screenshots/manual.png",
            "tests/notes.md",
        ] {
            write(&work, path, "output");
        }
        let found = find_artifacts(&work, None, 0).unwrap();
        assert_eq!(
            paths(&found),
            ["docs/screenshots/manual.png", "tests/notes.md"]
        );
    }

    #[test]
    fn a_file_counts_from_the_exact_millisecond_the_session_starts() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("repo");
        write(&repo, "left-over.html", "<html/>");
        let modified = find_artifacts(&repo, None, 0).unwrap()[0].modified;
        assert_eq!(find_artifacts(&repo, None, modified).unwrap().len(), 1);
        assert!(
            find_artifacts(&repo, None, modified + 1)
                .unwrap()
                .is_empty()
        );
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

    fn for_user(found: &[FoundArtifact]) -> Vec<&str> {
        let mut paths: Vec<&str> = found
            .iter()
            .filter(|f| f.for_user)
            .map(|f| f.path.as_str())
            .collect();
        paths.sort_unstable();
        paths
    }

    fn set_modified(dir: &Path, path: &str, seconds: u64) {
        let at = UNIX_EPOCH + std::time::Duration::from_secs(seconds);
        let file = fs::File::options()
            .write(true)
            .open(dir.join(path))
            .unwrap();
        file.set_modified(at).unwrap();
    }

    #[test]
    fn files_directly_in_the_user_folder_and_archify_pages_are_for_the_user() {
        let sandbox = Sandbox::new();
        let work = sandbox.dir("work");
        for path in [
            "artifacts/report.md",
            "artifacts/shots/login.png",
            "artifacts/.archify/a/nested.html",
            ".archify/a/page.html",
            ".archify/a/page.visual-check.html",
            ".archify/a/page.svg",
            ".archify/a/notes.md",
            ".archify/a/deep/page.html",
            ".archify/index.html",
            "app/.archify/a/page.html",
            "app/artifacts/report.md",
            "draft.md",
        ] {
            write(&work, path, "x");
        }
        let found = find_artifacts(&work, Some("artifacts"), 0).unwrap();
        assert_eq!(found.len(), 12, "{found:?}");
        assert_eq!(
            for_user(&found),
            [".archify/a/page.html", "artifacts/report.md"]
        );
    }

    #[test]
    fn an_artifacts_folder_in_a_repo_holds_other_files() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("repo");
        write(&repo, "artifacts/report.md", "x");
        write(&repo, ".archify/a/page.html", "x");
        let found = find_artifacts(&repo, None, 0).unwrap();
        assert_eq!(
            paths(&found),
            [".archify/a/page.html", "artifacts/report.md"]
        );
        assert_eq!(for_user(&found), [".archify/a/page.html"]);
    }

    #[test]
    fn each_group_has_its_own_limit_and_keeps_its_newest() {
        let sandbox = Sandbox::new();
        let work = sandbox.dir("work");
        write(&work, "artifacts/old.md", "x");
        set_modified(&work, "artifacts/old.md", 1);
        write(&work, "oldest-other.md", "x");
        set_modified(&work, "oldest-other.md", 2);
        for n in 0..MAX_PER_GROUP {
            write(&work, &format!("scratch/{n}.md"), "x");
        }
        let found = find_artifacts(&work, Some("artifacts"), 0).unwrap();
        assert_eq!(for_user(&found), ["artifacts/old.md"]);
        assert_eq!(found.len(), MAX_PER_GROUP + 1);
        assert!(found.iter().all(|f| f.path != "oldest-other.md"));

        for n in 0..MAX_PER_GROUP {
            write(&work, &format!("artifacts/{n}.md"), "x");
        }
        let found = find_artifacts(&work, Some("artifacts"), 0).unwrap();
        assert_eq!(for_user(&found).len(), MAX_PER_GROUP);
        assert_eq!(found.len(), 2 * MAX_PER_GROUP);
        assert!(found.iter().all(|f| f.path != "artifacts/old.md"));
    }

    #[test]
    fn the_visit_limit_never_hides_the_files_for_the_user() {
        let sandbox = Sandbox::new();
        let work = sandbox.dir("work");
        for n in 0..30 {
            write(&work, &format!("{n}.md"), "x");
            write(&work, &format!("app-{n}/x.md"), "x");
            write(&work, &format!("artifacts/shots/{n}.png"), "x");
        }
        write(&work, "artifacts/report.md", "x");
        write(&work, ".archify/a/page.html", "x");
        // artifacts/ holds 2 entries, .archify/ and .archify/a one each.
        let found = find_in(&work, Some("artifacts"), 0, 2).unwrap();
        assert_eq!(
            for_user(&found),
            [".archify/a/page.html", "artifacts/report.md"]
        );
    }

    #[test]
    fn a_full_folder_for_the_user_leaves_the_others_their_own_visits() {
        for (full, kept) in [
            ("artifacts", ".archify/a/page.html"),
            (".archify", "artifacts/report.md"),
        ] {
            let sandbox = Sandbox::new();
            let work = sandbox.dir("work");
            for n in 0..10 {
                write(&work, &format!("{full}/{n}/x.json"), "x");
            }
            write(&work, kept, "x");
            write(&work, "draft.md", "x");
            let found = find_in(&work, Some("artifacts"), 0, 5).unwrap();
            assert_eq!(paths(&found), [kept, "draft.md"], "{full}");
        }
    }

    #[test]
    fn a_link_or_a_checkout_in_place_of_a_folder_for_the_user_is_not_entered() {
        let sandbox = Sandbox::new();
        let work = sandbox.dir("work");
        let outside = sandbox.dir("outside");
        write(&outside, "secret.html", "secret");
        write(&outside, "a/secret.html", "secret");
        std::os::unix::fs::symlink(&outside, work.join(".archify")).unwrap();
        std::os::unix::fs::symlink(&outside, work.join("artifacts")).unwrap();
        assert!(
            find_artifacts(&work, Some("artifacts"), 0)
                .unwrap()
                .is_empty()
        );

        let other = sandbox.dir("other");
        write(&other, "artifacts/.git", "gitdir: /elsewhere");
        write(&other, "artifacts/theirs.md", "x");
        assert!(
            find_artifacts(&other, Some("artifacts"), 0)
                .unwrap()
                .is_empty()
        );
    }

    #[test]
    fn another_sessions_worktree_under_a_live_clone_is_not_entered() {
        let sandbox = Sandbox::new();
        let clone = sandbox.repo("clone");
        write(&clone, ".gitignore", ".worktrees/\n");
        write(&clone, ".worktrees/other-session/page.html", "<html/>");
        write(&clone, "mine.html", "<html/>");
        let found = find_artifacts(&clone, None, 0).unwrap();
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
