//! Freeing the build outputs and installed dependencies of a worktree once
//! its task is archived (workspace spec, section 5, "Freeing build folders").
//! Git names the candidates, [`decide`] is the whole rule, and only folders
//! go: never a file, a link, or anything tracked.

use std::fs;
use std::io::Read as _;
use std::path::Path;
use std::time::Duration;

use crate::cmd::{Git, work_dir};
use crate::error::Result;
use crate::inventory::{Survey, survey};
use crate::path::{is_dot_git, metadata_no_follow, resolve_no_follow};

/// Names of the folders that hold only what a build or an install makes again.
pub const BUILD_FOLDERS: &[&str] = &[
    // Rust (Cargo, Tauri).
    "target",
    // JavaScript and TypeScript: dependencies, bundler and framework outputs, test coverage.
    "node_modules",
    ".pnpm-store",
    "dist",
    ".next",
    ".nuxt",
    ".svelte-kit",
    ".turbo",
    ".parcel-cache",
    ".vite",
    ".angular",
    ".expo",
    "coverage",
    // Python: environments and tool caches.
    ".venv",
    "venv",
    "__pycache__",
    ".pytest_cache",
    ".mypy_cache",
    ".ruff_cache",
    ".tox",
    ".nox",
    // Dart and Flutter; `build` is also the output of Gradle and Create React App.
    ".dart_tool",
    "build",
    // Swift, iOS and macOS: CocoaPods, Xcode, SwiftPM.
    "Pods",
    "DerivedData",
    ".build",
    // Kotlin and Android: Gradle and the native build.
    ".gradle",
    ".cxx",
    // Zig, Haskell (Stack, Cabal), Elixir.
    ".zig-cache",
    "zig-out",
    ".stack-work",
    "dist-newstyle",
    "_build",
];

/// Caches whose own name is too generic to list: matched as the end of a path.
pub const BUILD_PATHS: &[&str] = &[
    // Yarn Berry's package cache (ignored, so not a zero-install repo).
    ".yarn/cache",
    // Flutter's generated platform files, `ios/`, `macos/`, `linux/` and `windows/`.
    "Flutter/ephemeral",
    "flutter/ephemeral",
    // Flutter's links to the pub cache for CocoaPods.
    "ios/.symlinks",
];

/// The Cache Directory Tagging marker's first bytes (bford.info/cachedir).
const CACHEDIR_SIGNATURE: &[u8] = b"Signature: 8a477f597d28d172789f06886806bc55";

/// How long the walk of one folder may take; a larger one is kept.
pub const WALK_LIMIT: Duration = Duration::from_secs(120);

/// What a candidate is on disk, its final link not followed.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Kind {
    Dir,
    Link,
    Other,
}

/// What is known of one path git listed as ignored.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct Facts {
    /// Relative to the worktree's root, `/`-separated, no trailing slash.
    pub(crate) rel: String,
    /// Git listed it as a wholly ignored directory.
    pub(crate) ignored_dir: bool,
    pub(crate) kind: Kind,
    /// Its real path is the worktree's root followed by `rel`: no link on the way.
    pub(crate) inside: bool,
    /// A `CACHEDIR.TAG` with the standard signature is at its top.
    pub(crate) cache_tag: bool,
    /// A file at its top whose name looks like a secret.
    pub(crate) secret: Option<String>,
    /// A folder between it and the worktree's root holds a `.git`.
    pub(crate) git_above: bool,
    /// The walk of it, once [`decide`] asked for one; `Some(None)` when it ran out of time.
    pub(crate) walk: Option<Option<Survey>>,
}

/// What [`decide`] says of a candidate.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) enum Verdict {
    /// Not a build folder: it stays, and is not worth a word.
    Other,
    /// A build folder that stays, and why.
    Keep(String),
    /// Everything else holds: walk it, then decide again.
    Walk,
    /// Delete it; it holds `bytes`.
    Free { bytes: u64 },
}

/// True for a top-level file name that looks like a secret.
fn looks_secret(name: &str) -> bool {
    let name = name.to_ascii_lowercase();
    [".env", "credentials", "secrets"]
        .iter()
        .any(|start| name.starts_with(start))
        || [".pem", ".key", ".p12", ".jks", ".keystore"]
            .iter()
            .any(|end| name.ends_with(end))
}

/// The name or the path is one of the lists.
fn listed(rel: &str) -> bool {
    let name = rel.rsplit('/').next().unwrap_or(rel);
    BUILD_FOLDERS.contains(&name)
        || BUILD_PATHS.iter().any(|path| {
            rel.strip_suffix(path)
                .is_some_and(|before| before.is_empty() || before.ends_with('/'))
        })
}

/// The rule: a folder goes only when every condition holds.
pub(crate) fn decide(facts: &Facts) -> Verdict {
    if !facts.ignored_dir || !(listed(&facts.rel) || facts.cache_tag) {
        return Verdict::Other;
    }
    let keep = |why: &str| Verdict::Keep(why.to_owned());
    match facts.kind {
        Kind::Dir => {}
        Kind::Link => return keep("it is a link"),
        Kind::Other => return keep("it is not a folder"),
    }
    if !facts.inside {
        return keep("its real path is not where git listed it");
    }
    if let Some(name) = &facts.secret {
        return Verdict::Keep(format!("it holds {name}, which looks like a secret"));
    }
    if facts.git_above {
        return keep("it is inside a nested repository");
    }
    match facts.walk {
        None => Verdict::Walk,
        Some(None) => keep("it could not be looked through in time"),
        Some(Some(found)) if found.holds_git => keep("it holds a git repository"),
        Some(Some(found)) => Verdict::Free { bytes: found.bytes },
    }
}

/// A folder deleted, relative to the worktree's root.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct FreedFolder {
    pub path: String,
    pub bytes: u64,
}

/// A build folder that stayed, and why.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct KeptFolder {
    pub path: String,
    pub reason: String,
}

/// What [`free_build_folders`] did.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct BuildFolders {
    pub freed: Vec<FreedFolder>,
    pub kept: Vec<KeptFolder>,
}

/// Deletes the build folders of the worktree `dir` that [`decide`] lets go.
/// A folder that cannot be read or deleted is kept with its reason; only a
/// worktree git cannot list is an error.
pub fn free_build_folders(dir: &Path) -> Result<BuildFolders> {
    let root = work_dir(dir)?;
    let listing = Git::read(&root)
        .args([
            "ls-files",
            "--others",
            "--ignored",
            "--exclude-standard",
            "--directory",
            "-z",
        ])
        .run()?;
    let mut done = BuildFolders::default();
    for entry in listing.split(|b| *b == 0).filter(|entry| !entry.is_empty()) {
        let Ok(entry) = std::str::from_utf8(entry) else {
            continue;
        };
        let (rel, ignored_dir) = match entry.strip_suffix('/') {
            Some(rel) => (rel, true),
            None => (entry, false),
        };
        // A file git lists is never a candidate: no need to look at it.
        if !ignored_dir && !listed(rel) {
            continue;
        }
        let kept = |reason: String| KeptFolder {
            path: rel.to_owned(),
            reason,
        };
        let (mut facts, abs) = match facts_of(&root, rel, ignored_dir) {
            Ok(found) => found,
            Err(err) => {
                done.kept.push(kept(err.to_string()));
                continue;
            }
        };
        let mut verdict = decide(&facts);
        if verdict == Verdict::Walk {
            facts.walk = Some(survey(&abs, WALK_LIMIT));
            verdict = decide(&facts);
        }
        match verdict {
            Verdict::Other => {}
            Verdict::Keep(reason) => done.kept.push(kept(reason)),
            Verdict::Walk => done.kept.push(kept("it was not walked".to_owned())),
            // The walk takes a while: a folder on the way may have become a link since.
            Verdict::Free { .. } if !unchanged(&root, rel, &facts, &abs) => {
                done.kept
                    .push(kept("it changed while it was looked through".to_owned()));
            }
            // Never follows a link inside: it unlinks it.
            Verdict::Free { bytes } => match fs::remove_dir_all(&abs) {
                Ok(()) => done.freed.push(FreedFolder {
                    path: rel.to_owned(),
                    bytes,
                }),
                Err(err) => done
                    .kept
                    .push(kept(format!("it could not be deleted: {err}"))),
            },
        }
    }
    Ok(done)
}

/// The facts of `rel` under the canonical `root`, and its absolute path; the walk is left to
/// [`decide`]'s asking.
fn facts_of(root: &Path, rel: &str, ignored_dir: bool) -> Result<(Facts, std::path::PathBuf)> {
    let resolved = resolve_no_follow(root, rel)?;
    let abs = resolved.abs;
    let kind = match metadata_no_follow(&abs)? {
        Some(meta) if meta.file_type().is_symlink() => Kind::Link,
        Some(meta) if meta.is_dir() => Kind::Dir,
        _ => Kind::Other,
    };
    let inside = abs == resolved.root.join(&resolved.rel);
    let parts: Vec<&str> = resolved.rel.split('/').collect();
    let git_above = (1..parts.len()).any(|depth| {
        let mut folder = resolved.root.clone();
        folder.extend(&parts[..depth]);
        folder.join(".git").symlink_metadata().is_ok()
    });
    let (mut cache_tag, mut secret) = (false, None);
    if kind == Kind::Dir {
        for entry in fs::read_dir(&abs)
            .map_err(|e| crate::Error::io(&abs, e))?
            .flatten()
        {
            let is_file = entry.file_type().is_ok_and(|kind| !kind.is_dir());
            let Some(name) = entry.file_name().to_str().map(str::to_owned) else {
                continue;
            };
            if name == "CACHEDIR.TAG" && is_file {
                cache_tag = has_signature(&entry.path());
            } else if is_file && secret.is_none() && looks_secret(&name) && !is_dot_git(&name) {
                secret = Some(name);
            }
        }
    }
    let facts = Facts {
        rel: resolved.rel,
        ignored_dir,
        kind,
        inside,
        cache_tag,
        secret,
        git_above,
        walk: None,
    };
    Ok((facts, abs))
}

/// The facts of `rel` read again give the same folder the same verdict.
fn unchanged(root: &Path, rel: &str, before: &Facts, abs: &Path) -> bool {
    facts_of(root, rel, before.ignored_dir).is_ok_and(|(again, at)| {
        let again = Facts {
            walk: before.walk,
            ..again
        };
        at == abs && matches!(decide(&again), Verdict::Free { .. })
    })
}

/// A regular file that starts with the Cache Directory Tagging signature; a link never counts.
fn has_signature(path: &Path) -> bool {
    if !fs::symlink_metadata(path).is_ok_and(|meta| meta.is_file()) {
        return false;
    }
    let mut start = [0u8; CACHEDIR_SIGNATURE.len()];
    fs::File::open(path)
        .and_then(|mut file| file.read_exact(&mut start))
        .is_ok_and(|()| start == CACHEDIR_SIGNATURE)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::testing::{Sandbox, commit_all, git, write};

    /// A build folder that passes every rule but the walk.
    fn candidate(rel: &str) -> Facts {
        Facts {
            rel: rel.to_owned(),
            ignored_dir: true,
            kind: Kind::Dir,
            inside: true,
            cache_tag: false,
            secret: None,
            git_above: false,
            walk: None,
        }
    }

    fn walked(facts: Facts, bytes: u64, holds_git: bool) -> Facts {
        Facts {
            walk: Some(Some(Survey { bytes, holds_git })),
            ..facts
        }
    }

    fn kept(verdict: Verdict) -> bool {
        matches!(verdict, Verdict::Keep(_))
    }

    #[test]
    fn a_listed_ignored_folder_is_walked_then_freed() {
        let facts = candidate("node_modules");
        assert_eq!(decide(&facts), Verdict::Walk);
        assert_eq!(
            decide(&walked(facts, 42, false)),
            Verdict::Free { bytes: 42 }
        );
        for rel in [
            "apps/app/node_modules",
            "ios/Pods",
            "android/app/.cxx",
            "a/target",
        ] {
            assert_eq!(decide(&candidate(rel)), Verdict::Walk, "{rel}");
        }
    }

    #[test]
    fn a_path_entry_matches_whole_segments_at_the_end_only() {
        for rel in [
            ".yarn/cache",
            "web/.yarn/cache",
            "ios/Flutter/ephemeral",
            "ios/.symlinks",
        ] {
            assert_eq!(decide(&candidate(rel)), Verdict::Walk, "{rel}");
        }
        for rel in [
            "cache",
            "x.yarn/cache",
            "macos/.symlinks",
            "lib",
            "keys",
            "releases",
        ] {
            assert_eq!(decide(&candidate(rel)), Verdict::Other, "{rel}");
        }
    }

    #[test]
    fn an_unlisted_name_goes_only_with_a_cache_tag() {
        let facts = candidate("weird-cache-name");
        assert_eq!(decide(&facts), Verdict::Other);
        let tagged = Facts {
            cache_tag: true,
            ..facts
        };
        assert_eq!(decide(&tagged), Verdict::Walk);
    }

    #[test]
    fn what_git_did_not_list_as_a_wholly_ignored_folder_stays() {
        let facts = Facts {
            ignored_dir: false,
            cache_tag: true,
            ..candidate("target")
        };
        assert_eq!(decide(&walked(facts, 1, false)), Verdict::Other);
    }

    #[test]
    fn a_link_a_file_or_a_folder_reached_through_a_link_stays() {
        let link = Facts {
            kind: Kind::Link,
            ..candidate("node_modules")
        };
        assert!(kept(decide(&walked(link, 1, false))));
        let file = Facts {
            kind: Kind::Other,
            ..candidate("build")
        };
        assert!(kept(decide(&walked(file, 1, false))));
        let elsewhere = Facts {
            inside: false,
            ..candidate("target")
        };
        assert!(kept(decide(&walked(elsewhere, 1, false))));
    }

    #[test]
    fn a_folder_with_a_secret_at_its_top_stays() {
        for name in [
            ".env",
            ".env.local",
            "key.pem",
            "upload.jks",
            "release.keystore",
            "Credentials.json",
            "secrets.yaml",
            "a.p12",
            "id.key",
        ] {
            let facts = Facts {
                secret: Some(name.to_owned()),
                ..candidate("build")
            };
            assert!(kept(decide(&walked(facts, 1, false))), "{name}");
        }
        assert!(looks_secret(".env.production") && looks_secret("server.KEY"));
        assert!(!looks_secret("index.js") && !looks_secret("keyboard.js"));
    }

    #[test]
    fn a_folder_in_or_holding_a_repository_stays_and_so_does_one_too_big_to_walk() {
        let holding = walked(candidate("target"), 1, true);
        assert!(kept(decide(&holding)));
        let above = Facts {
            git_above: true,
            ..candidate(".worktrees/x/target")
        };
        assert!(kept(decide(&walked(above, 1, false))));
        let slow = Facts {
            walk: Some(None),
            ..candidate("node_modules")
        };
        assert!(kept(decide(&slow)));
    }

    fn mkdir(dir: &Path, rel: &str) {
        fs::create_dir_all(dir.join(rel)).unwrap();
    }

    fn tag(dir: &Path, rel: &str) {
        write(
            dir,
            &format!("{rel}/CACHEDIR.TAG"),
            "Signature: 8a477f597d28d172789f06886806bc55\n# made by a build\n",
        );
    }

    #[test]
    fn only_ignored_build_folders_go_and_every_file_and_other_folder_stays() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("api");
        write(
            &repo,
            ".gitignore",
            "/target/\nnode_modules/\n.env\n.worktrees/\n/keys/\nbuild/\n/ui/node_modules\n/weird/\n/deps/\n/config/\n.venv\n",
        );
        // A tracked `build/`: some of it ignored, so it is not wholly ignored.
        write(&repo, "build/keep.txt", "tracked\n");
        git(&repo, &["add", "-f", "build/keep.txt"]);
        commit_all(&repo, "ignore");
        write(&repo, "build/out.o", "x");
        // Freed: a tagged `target/`, a `node_modules/` at two depths, an unlisted tagged folder.
        write(&repo, "target/debug/app", "0123456789");
        tag(&repo, "target");
        write(&repo, "node_modules/left-pad/index.js", "x");
        write(&repo, "web/node_modules/a.js", "x");
        write(&repo, "weird/blob", "x");
        tag(&repo, "weird");
        // Kept: files, a plain untracked folder, unlisted ignored folders, a secret in a `.venv`.
        write(&repo, ".env", "TOKEN=1\n");
        write(&repo, "keys/upload.jks", "x");
        write(&repo, "config/app.json", "{}");
        write(&repo, "deps/thing.ex", "x");
        write(&repo, "dist/bundle.js", "untracked, not ignored\n");
        write(&repo, ".venv/.env", "SECRET=1\n");
        // A link named like a build folder, pointing outside.
        let outside = sandbox.dir("outside");
        write(&outside, "precious.txt", "x");
        fs::create_dir_all(repo.join("ui")).unwrap();
        std::os::unix::fs::symlink(&outside, repo.join("ui/node_modules")).unwrap();
        // A nested worktree of another session: ignored, with its own build folders.
        let nested = repo.join(".worktrees/other");
        git(
            &repo,
            &[
                "worktree",
                "add",
                "-q",
                "-b",
                "other",
                nested.to_str().unwrap(),
            ],
        );
        write(&nested, "target/debug/app", "x");
        tag(&nested, "target");
        write(&nested, "node_modules/a.js", "x");

        let done = free_build_folders(&repo).unwrap();

        let mut freed: Vec<&str> = done.freed.iter().map(|f| f.path.as_str()).collect();
        freed.sort_unstable();
        assert_eq!(
            freed,
            ["node_modules", "target", "web/node_modules", "weird"]
        );
        let target = done.freed.iter().find(|f| f.path == "target").unwrap();
        assert!(target.bytes >= 10, "{target:?}");
        for gone in ["target", "node_modules", "web/node_modules", "weird"] {
            assert!(!repo.join(gone).exists(), "{gone}");
        }
        for stays in [
            ".env",
            "keys/upload.jks",
            "config/app.json",
            "deps/thing.ex",
            "dist/bundle.js",
            ".venv/.env",
            "build/keep.txt",
            "build/out.o",
            "ui/node_modules",
            ".worktrees/other/target/debug/app",
            ".worktrees/other/node_modules/a.js",
        ] {
            assert!(repo.join(stays).exists(), "{stays} should stay");
        }
        assert!(outside.join("precious.txt").exists());
        let venv = done.kept.iter().find(|k| k.path == ".venv").unwrap();
        assert!(venv.reason.contains(".env"), "{venv:?}");
        // The commit and the index are untouched.
        assert_eq!(
            git(&repo, &["status", "--porcelain", "--untracked-files=no"]),
            ""
        );
    }

    #[test]
    fn a_folder_whose_parent_became_a_link_after_the_walk_is_not_deleted() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("api");
        write(&repo, "zz/target/CACHEDIR.TAG", "x");
        let root = work_dir(&repo).unwrap();
        let (mut facts, abs) = facts_of(&root, "zz/target", true).unwrap();
        facts.walk = Some(Some(Survey::default()));
        assert!(unchanged(&root, "zz/target", &facts, &abs));
        // Swapped for a link to a folder elsewhere with the same name inside.
        let elsewhere = sandbox.dir("elsewhere");
        write(&elsewhere, "target/precious.txt", "x");
        fs::rename(repo.join("zz"), repo.join("zz.real")).unwrap();
        std::os::unix::fs::symlink(&elsewhere, repo.join("zz")).unwrap();
        assert!(!unchanged(&root, "zz/target", &facts, &abs));
    }

    #[test]
    fn a_folder_holding_a_nested_repository_stays() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("api");
        write(&repo, ".gitignore", "build/\n");
        commit_all(&repo, "ignore");
        let inner = repo.join("build/vendored");
        fs::create_dir_all(&inner).unwrap();
        git(&inner, &["init", "-q"]);
        write(&inner, "work.txt", "x");
        let done = free_build_folders(&repo).unwrap();
        assert!(done.freed.is_empty(), "{done:?}");
        assert!(inner.join("work.txt").exists());
        assert_eq!(done.kept[0].reason, "it holds a git repository");
    }

    #[test]
    fn a_wholly_ignored_folder_of_the_lists_is_found_with_its_folders_inside() {
        let sandbox = Sandbox::new();
        let repo = sandbox.repo("app");
        write(&repo, ".gitignore", "ios/Pods/\n.dart_tool/\n");
        commit_all(&repo, "ignore");
        mkdir(&repo, "ios/Pods/Target Support Files");
        write(&repo, ".dart_tool/package_config.json", "{}");
        let done = free_build_folders(&repo).unwrap();
        let mut freed: Vec<&str> = done.freed.iter().map(|f| f.path.as_str()).collect();
        freed.sort_unstable();
        assert_eq!(freed, [".dart_tool", "ios/Pods"]);
        assert!(repo.join("ios").exists());
    }
}
