//! Who answers a permission request: the policy at once, or the user.
//!
//! An agent only works without being asked in the directories it was started
//! with. A repo attached later is outside them, so the agent asks about every
//! file in it; the policy answers those requests from the session's repo set
//! and permission mode (design spec, section 4, "Permissions").

use std::path::{Component, Path, PathBuf};

use calin_agents::ToolAccess;
use calin_proto::{PermissionMode, RepoMode, SessionRepo};

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) enum Verdict {
    Allow,
    /// With what to tell the agent.
    Deny(String),
    /// The user decides.
    Ask,
}

/// What a request reaches for, placed in the session's repo set.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) enum Target {
    /// One of Calin's own tools.
    Orchestrator,
    /// A file tool, with where each path it names lies.
    Files {
        write: bool,
        places: Vec<Place>,
        guarded: bool,
    },
    Other,
    /// A request to widen the agent's own rights or sandbox.
    Escalation,
}

/// Where a path lies in what the session may touch.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Place {
    /// In the repo at this index of the session's repo set.
    Repo(usize),
    /// In the session's artifacts folder (workspace spec, section 7).
    Artifacts,
    Outside,
}

impl Place {
    pub(crate) fn repo(&self) -> Option<usize> {
        match self {
            Self::Repo(index) => Some(*index),
            Self::Artifacts | Self::Outside => None,
        }
    }
}

/// Whether every path lies in a repo of the session or its artifacts folder.
fn all_inside(places: &[Place]) -> bool {
    !places.is_empty() && !places.contains(&Place::Outside)
}

/// Whether a session-wide allow of a tool covers this request: never a
/// widening of the agent's rights, and for a file tool only paths inside
/// the session's repos or its artifacts folder, none of them under `.git`.
/// What the policy would ask about for those is asked again.
pub(crate) fn covered_by_session_allow(target: &Target) -> bool {
    match target {
        Target::Escalation => false,
        Target::Files {
            places, guarded, ..
        } => !guarded && all_inside(places),
        Target::Orchestrator | Target::Other => true,
    }
}

/// Decides one request.
///
/// - Calin's own tools are always allowed: they do nothing the session could
///   not already do.
/// - A file tool whose every path is inside the session's repos or its
///   artifacts folder reads freely and writes when the mode accepts edits.
///   Writing to a repo attached `read` is refused in every mode.
/// - Everything else is as before repos could be attached mid-session:
///   `autonomous` allows, the other modes ask.
pub(crate) fn decide(mode: PermissionMode, target: &Target, repos: &[SessionRepo]) -> Verdict {
    if let Target::Files {
        write,
        places,
        guarded,
    } = target
        && let Some(verdict) = files_verdict(mode, *write, places, *guarded, repos)
    {
        return verdict;
    }
    match (target, mode) {
        (Target::Orchestrator, _) | (_, PermissionMode::Autonomous) => Verdict::Allow,
        _ => Verdict::Ask,
    }
}

/// The verdict on a file tool from where its paths are, when that settles
/// it: a write to a `read` repo, or paths all inside what the session may touch.
fn files_verdict(
    mode: PermissionMode,
    write: bool,
    places: &[Place],
    guarded: bool,
    repos: &[SessionRepo],
) -> Option<Verdict> {
    if let Some(read_only) = places
        .iter()
        .filter_map(|place| repos.get(place.repo()?))
        .find(|repo| write && repo.mode == RepoMode::Read)
    {
        let way_out = if read_only.primary {
            "tell the user: it is the session's primary repo, so only a new session can write \
             to it"
        } else {
            "attach it again in write mode with Calin's attach_repo tool, or ask the user to"
        };
        return Some(Verdict::Deny(format!(
            "{} is attached to this session read-only: its files cannot be changed. If the \
             change is needed, {way_out}.",
            read_only.name
        )));
    }
    // What is inside `.git` is the repository itself, not one of its
    // files: Calin's own file routes never write there either.
    let may_write = !guarded && mode != PermissionMode::Ask;
    (all_inside(places) && (!write || may_write)).then_some(Verdict::Allow)
}

/// Blocking: resolves links on disk. The verdict on a file tool that reaches
/// into the session's attachments folder (workspace spec, section 1), when
/// that settles it: reading only there is allowed in every mode, and any
/// write there is refused. `None` for everything else.
pub(crate) fn attachments_verdict(access: &ToolAccess, dir: &Path) -> Option<Verdict> {
    let ToolAccess::Files { paths, write } = access else {
        return None;
    };
    // `real` takes `..` out by name before links are resolved; through a
    // planted link that could name another session's folder. Such a path
    // gets no free pass here.
    let climbs = |path: &PathBuf| path.components().any(|c| c == Component::ParentDir);
    if !*write && paths.iter().any(climbs) {
        return None;
    }
    let dir = real(dir);
    let inside: Vec<bool> = paths
        .iter()
        .map(|path| real(path).starts_with(&dir))
        .collect();
    if *write && inside.contains(&true) {
        return Some(Verdict::Deny(
            "the files the user attached are read-only: copy one into a repo to change it"
                .to_owned(),
        ));
    }
    (!*write && !inside.is_empty() && !inside.contains(&false)).then_some(Verdict::Allow)
}

/// Blocking: resolves links on disk. Places what a request reaches for.
pub(crate) fn place(access: &ToolAccess, repos: &[SessionRepo], artifacts: &Path) -> Target {
    let (paths, write) = match access {
        ToolAccess::Orchestrator => return Target::Orchestrator,
        ToolAccess::Files { paths, write } if !paths.is_empty() => (paths, *write),
        ToolAccess::Files { .. } | ToolAccess::Other => return Target::Other,
        ToolAccess::Escalation => return Target::Escalation,
    };
    let roots: Vec<(Place, PathBuf)> = repos
        .iter()
        .enumerate()
        .map(|(index, repo)| (Place::Repo(index), real(Path::new(&repo.path))))
        .chain([(Place::Artifacts, real_but_last(artifacts))])
        .collect();
    let real_paths: Vec<PathBuf> = paths.iter().map(|path| real(path)).collect();
    Target::Files {
        write,
        places: real_paths.iter().map(|path| holder(path, &roots)).collect(),
        guarded: real_paths.iter().chain(paths).any(|path| in_git_dir(path)),
    }
}

/// Where `path` lies: in the longest root that is a prefix of it, so a repo
/// nested in another one wins. The root itself is inside.
fn holder(path: &Path, roots: &[(Place, PathBuf)]) -> Place {
    roots
        .iter()
        .filter(|(_, root)| path.starts_with(root))
        .max_by_key(|(_, root)| root.components().count())
        .map_or(Place::Outside, |(place, _)| *place)
}

/// [`real`], except that a link at `path` itself is not followed: replacing
/// the folder with a link does not open what the link points to.
fn real_but_last(path: &Path) -> PathBuf {
    match (path.parent(), path.file_name()) {
        (Some(parent), Some(name)) => real(parent).join(name),
        _ => real(path),
    }
}

/// The path with every link in it resolved, which is where a write through it
/// really lands. A file that does not exist yet is resolved up to its
/// deepest existing folder, through links to files that do not exist yet; `..`
/// is taken out by name, as the runner does. Links that never end lead nowhere.
fn real(path: &Path) -> PathBuf {
    real_within(path, MAX_LINKS)
}

/// How many links to missing files are followed in one path, as Linux does.
const MAX_LINKS: u8 = 40;

fn real_within(path: &Path, links: u8) -> PathBuf {
    let mut clean = PathBuf::new();
    for component in path.components() {
        match component {
            Component::CurDir => {}
            Component::ParentDir => {
                clean.pop();
            }
            other => clean.push(other),
        }
    }
    for ancestor in clean.ancestors() {
        // `ancestors` only yields prefixes of `clean`, so this cannot fail.
        let rest = clean.strip_prefix(ancestor).unwrap_or(Path::new(""));
        if let Ok(resolved) = std::fs::canonicalize(ancestor) {
            return resolved.join(rest);
        }
        if let (Ok(target), Some(folder)) = (std::fs::read_link(ancestor), ancestor.parent()) {
            let Some(left) = links.checked_sub(1) else {
                return PathBuf::new();
            };
            let target = real_within(folder, left).join(target).join(rest);
            return real_within(&target, left);
        }
    }
    clean
}

fn in_git_dir(path: &Path) -> bool {
    path.components()
        .any(|part| part.as_os_str().eq_ignore_ascii_case(".git"))
}

#[cfg(test)]
mod tests {

    #[test]
    fn a_session_wide_allow_never_covers_guarded_outside_or_escalating_requests() {
        let files = |places: Vec<Place>, guarded: bool| Target::Files {
            write: true,
            places,
            guarded,
        };
        assert!(covered_by_session_allow(&files(
            vec![Place::Repo(0)],
            false
        )));
        assert!(covered_by_session_allow(&files(
            vec![Place::Artifacts],
            false
        )));
        assert!(covered_by_session_allow(&Target::Other));
        assert!(!covered_by_session_allow(&files(
            vec![Place::Repo(0)],
            true
        )));
        assert!(!covered_by_session_allow(&files(
            vec![Place::Repo(0), Place::Outside],
            false
        )));
        assert!(!covered_by_session_allow(&files(vec![], false)));
        assert!(!covered_by_session_allow(&Target::Escalation));
    }

    use tempfile::TempDir;

    use super::*;

    const MODES: [PermissionMode; 3] = [
        PermissionMode::Ask,
        PermissionMode::AcceptEdits,
        PermissionMode::Autonomous,
    ];

    const ARTIFACTS: &str = "work/artifacts";

    fn repo(name: &str, mode: RepoMode, path: &Path) -> SessionRepo {
        SessionRepo {
            id: name.to_owned(),
            session_id: "s".to_owned(),
            repo_id: format!("repo-{name}"),
            name: name.to_owned(),
            mode,
            path: path.to_str().unwrap().to_owned(),
            branch: None,
            base_ref: None,
            primary: false,
        }
    }

    /// A session with a `write`, a `live` and a `read` repo, and a folder
    /// that belongs to none of them.
    struct World {
        _dir: TempDir,
        root: PathBuf,
        repos: Vec<SessionRepo>,
    }

    fn world() -> World {
        let dir = TempDir::new().unwrap();
        let root = std::fs::canonicalize(dir.path()).unwrap();
        for folder in [
            "api/src",
            "web",
            "docs/guide",
            "outside",
            "api/.git",
            ARTIFACTS,
        ] {
            std::fs::create_dir_all(root.join(folder)).unwrap();
        }
        std::fs::write(root.join("api/src/lib.rs"), "").unwrap();
        std::fs::write(root.join("docs/guide/intro.md"), "").unwrap();
        let repos = vec![
            repo("api", RepoMode::Write, &root.join("api")),
            repo("web", RepoMode::Live, &root.join("web")),
            repo("docs", RepoMode::Read, &root.join("docs")),
        ];
        World {
            _dir: dir,
            root,
            repos,
        }
    }

    impl World {
        fn verdict(&self, mode: PermissionMode, write: bool, paths: &[&str]) -> Verdict {
            let access = ToolAccess::Files {
                paths: paths.iter().map(|path| self.root.join(path)).collect(),
                write,
            };
            decide(
                mode,
                &place(&access, &self.repos, &self.root.join(ARTIFACTS)),
                &self.repos,
            )
        }
    }

    #[test]
    fn the_matrix_of_mode_access_and_place() {
        use PermissionMode::{AcceptEdits, Ask, Autonomous};
        use Verdict::{Allow, Ask as AskUser};
        let world = world();
        let denied = |verdict: Verdict| matches!(verdict, Verdict::Deny(_));

        // Inside a `write` or a `live` repo, existing file or not.
        for path in [
            "api/src/lib.rs",
            "api/src/new/made.rs",
            "web/index.html",
            "api",
        ] {
            for mode in MODES {
                assert_eq!(
                    world.verdict(mode, false, &[path]),
                    Allow,
                    "read {path} {mode:?}"
                );
            }
            assert_eq!(world.verdict(Ask, true, &[path]), AskUser, "{path}");
            assert_eq!(world.verdict(AcceptEdits, true, &[path]), Allow, "{path}");
            assert_eq!(world.verdict(Autonomous, true, &[path]), Allow, "{path}");
        }

        // Inside a `read` repo: read in every mode, written in none.
        for path in ["docs/guide/intro.md", "docs/new.md", "docs"] {
            for mode in MODES {
                assert_eq!(
                    world.verdict(mode, false, &[path]),
                    Allow,
                    "read {path} {mode:?}"
                );
                assert!(
                    denied(world.verdict(mode, true, &[path])),
                    "write {path} {mode:?}"
                );
            }
        }

        // Outside every repo: as before, the mode alone decides.
        for path in ["outside/notes.txt", "apiary/x", ""] {
            for write in [false, true] {
                assert_eq!(world.verdict(Ask, write, &[path]), AskUser, "{path}");
                assert_eq!(
                    world.verdict(AcceptEdits, write, &[path]),
                    AskUser,
                    "{path}"
                );
                assert_eq!(world.verdict(Autonomous, write, &[path]), Allow, "{path}");
            }
        }
    }

    #[test]
    fn the_artifacts_folder_follows_the_mode_like_a_write_repo() {
        use PermissionMode::{AcceptEdits, Ask, Autonomous};
        let world = world();
        let report = "work/artifacts/report.md";
        for mode in MODES {
            assert_eq!(world.verdict(mode, false, &[report]), Verdict::Allow);
        }
        assert_eq!(world.verdict(Ask, true, &[report]), Verdict::Ask);
        for mode in [AcceptEdits, Autonomous] {
            assert_eq!(world.verdict(mode, true, &[report]), Verdict::Allow);
        }
        let with_code = ["api/src/lib.rs", report];
        assert_eq!(world.verdict(AcceptEdits, true, &with_code), Verdict::Allow);
        for beside in ["work/notes.md", "work/artifacts/../notes.md"] {
            assert_eq!(world.verdict(AcceptEdits, true, &[beside]), Verdict::Ask);
        }
    }

    #[cfg(unix)]
    #[test]
    fn a_link_to_a_file_that_does_not_exist_yet_is_followed_to_where_it_points() {
        use std::os::unix::fs::symlink;
        let world = world();
        let verdict = |path: &str| world.verdict(PermissionMode::AcceptEdits, true, &[path]);
        for folder in [ARTIFACTS, "api/src"] {
            let link = |name: &str| format!("{folder}/{name}");
            let at = |name: &str| world.root.join(link(name));
            symlink(world.root.join("outside/new.md"), at("out.md")).unwrap();
            symlink(at("out.md"), at("chain.md")).unwrap();
            symlink("new.md", at("in.md")).unwrap();
            symlink("loop.md", at("loop.md")).unwrap();
            for outside in ["out.md", "chain.md", "loop.md"] {
                assert_eq!(verdict(&link(outside)), Verdict::Ask, "{folder}/{outside}");
            }
            assert_eq!(verdict(&link("in.md")), Verdict::Allow, "{folder}");
        }
    }

    #[cfg(unix)]
    #[test]
    fn a_link_in_place_of_the_artifacts_folder_opens_nothing() {
        let world = world();
        std::fs::remove_dir(world.root.join(ARTIFACTS)).unwrap();
        std::os::unix::fs::symlink(world.root.join("outside"), world.root.join(ARTIFACTS)).unwrap();
        let verdict = world.verdict(PermissionMode::AcceptEdits, true, &["work/artifacts/x.md"]);
        assert_eq!(verdict, Verdict::Ask);
    }

    #[test]
    fn every_path_of_a_call_must_be_inside_and_one_read_only_path_refuses_the_write() {
        use PermissionMode::{AcceptEdits, Autonomous};
        let world = world();
        let mixed = ["api/src/lib.rs", "outside/notes.txt"];
        assert_eq!(world.verdict(AcceptEdits, false, &mixed), Verdict::Ask);
        assert_eq!(world.verdict(AcceptEdits, true, &mixed), Verdict::Ask);
        assert_eq!(world.verdict(Autonomous, true, &mixed), Verdict::Allow);
        assert_eq!(
            world.verdict(AcceptEdits, true, &["api/a", "web/b"]),
            Verdict::Allow
        );
        for mode in MODES {
            let Verdict::Deny(message) =
                world.verdict(mode, true, &["api/a", "docs/b", "outside/c"])
            else {
                panic!("a write that touches a read-only repo must be refused in {mode:?}");
            };
            assert!(
                message.contains("docs") && message.contains("read-only"),
                "{message}"
            );
        }
    }

    #[test]
    fn the_inside_of_a_git_directory_is_never_written_by_the_repo_rule() {
        use PermissionMode::{AcceptEdits, Ask, Autonomous};
        let world = world();
        for path in [
            "api/.git/config",
            "api/.git/hooks/pre-commit",
            "api/sub/.git/config",
        ] {
            assert_eq!(
                world.verdict(AcceptEdits, true, &[path]),
                Verdict::Ask,
                "{path}"
            );
            assert_eq!(world.verdict(Ask, true, &[path]), Verdict::Ask, "{path}");
            // `autonomous` allowed everything before, and still does.
            assert_eq!(
                world.verdict(Autonomous, true, &[path]),
                Verdict::Allow,
                "{path}"
            );
            assert_eq!(
                world.verdict(AcceptEdits, false, &[path]),
                Verdict::Allow,
                "{path}"
            );
        }
        assert_eq!(
            world.verdict(AcceptEdits, true, &["api/.github/workflows/ci.yml"]),
            Verdict::Allow
        );
    }

    #[test]
    fn attachments_are_read_in_every_mode_and_never_written() {
        let world = world();
        let dir = world.root.join("attachments");
        std::fs::create_dir_all(dir.join("01J/")).unwrap();
        let files = |paths: &[&str], write: bool| ToolAccess::Files {
            paths: paths.iter().map(|path| world.root.join(path)).collect(),
            write,
        };
        let read = files(&["attachments/01J/shot.png"], false);
        assert_eq!(attachments_verdict(&read, &dir), Some(Verdict::Allow));
        let write = files(&["attachments/01J/shot.png"], true);
        assert!(matches!(
            attachments_verdict(&write, &dir),
            Some(Verdict::Deny(_))
        ));
        let mixed_write = files(&["api/src/lib.rs", "attachments/01J/x"], true);
        assert!(matches!(
            attachments_verdict(&mixed_write, &dir),
            Some(Verdict::Deny(_))
        ));
        // Reading there and elsewhere is for the repo rules to decide.
        let mixed_read = files(&["api/src/lib.rs", "attachments/01J/x"], false);
        assert_eq!(attachments_verdict(&mixed_read, &dir), None);
        assert_eq!(attachments_verdict(&files(&["api/a"], true), &dir), None);
        // `..` out of the folder is not inside it, and a read that climbs
        // at all is for the repo rules.
        let escape = files(&["attachments/01J/../../outside/x"], false);
        assert_eq!(attachments_verdict(&escape, &dir), None);
        let climb = files(&["api/../attachments/01J/x"], false);
        assert_eq!(attachments_verdict(&climb, &dir), None);
        assert_eq!(attachments_verdict(&ToolAccess::Other, &dir), None);
        assert_eq!(attachments_verdict(&files(&[], false), &dir), None);
    }

    #[test]
    fn other_tools_follow_the_mode_and_calins_own_are_always_allowed() {
        let world = world();
        let artifacts = world.root.join(ARTIFACTS);
        for mode in MODES {
            let own = place(&ToolAccess::Orchestrator, &world.repos, &artifacts);
            assert_eq!(decide(mode, &own, &world.repos), Verdict::Allow, "{mode:?}");
            let expected = match mode {
                PermissionMode::Autonomous => Verdict::Allow,
                _ => Verdict::Ask,
            };
            let other = place(&ToolAccess::Other, &world.repos, &artifacts);
            assert_eq!(decide(mode, &other, &world.repos), expected, "{mode:?}");
            // A file tool that names nothing is like any other tool.
            let nothing = ToolAccess::Files {
                paths: Vec::new(),
                write: false,
            };
            assert_eq!(place(&nothing, &world.repos, &artifacts), Target::Other);
            // And so is every file tool in a session without repos.
            let access = ToolAccess::Files {
                paths: vec![world.root.join("api/src/lib.rs")],
                write: false,
            };
            assert_eq!(
                decide(mode, &place(&access, &[], &artifacts), &[]),
                expected,
                "{mode:?}"
            );
        }
    }

    #[test]
    fn a_path_is_placed_in_the_repo_with_the_longest_matching_root() {
        let world = world();
        let mut repos = world.repos.clone();
        // A read-only repo nested in the write repo, and the reverse.
        std::fs::create_dir_all(world.root.join("api/vendor/lib")).unwrap();
        std::fs::create_dir_all(world.root.join("docs/examples/app")).unwrap();
        repos.push(repo(
            "lib",
            RepoMode::Read,
            &world.root.join("api/vendor/lib"),
        ));
        repos.push(repo(
            "app",
            RepoMode::Write,
            &world.root.join("docs/examples/app"),
        ));
        let placed = |path: &str| {
            let access = ToolAccess::Files {
                paths: vec![world.root.join(path)],
                write: true,
            };
            match place(&access, &repos, &world.root.join(ARTIFACTS)) {
                Target::Files { places, .. } => places[0].repo().map(|i| repos[i].name.clone()),
                other => panic!("{other:?}"),
            }
        };
        assert_eq!(placed("api/vendor/lib/x.rs").as_deref(), Some("lib"));
        assert_eq!(placed("api/vendor/other.rs").as_deref(), Some("api"));
        assert_eq!(placed("docs/examples/app/main.rs").as_deref(), Some("app"));
        assert_eq!(placed("docs/examples/readme.md").as_deref(), Some("docs"));
        // A sibling whose name merely starts like a root is not inside it.
        assert_eq!(placed("api-old/x"), None);
        // `..` is taken out before the path is placed.
        assert_eq!(placed("api/src/../../outside/x"), None);
        assert_eq!(placed("outside/../web/x").as_deref(), Some("web"));
    }

    #[cfg(unix)]
    #[test]
    fn links_are_resolved_before_a_path_is_placed() {
        use PermissionMode::AcceptEdits;
        let world = world();
        let link = |target: &str, at: &str| {
            std::os::unix::fs::symlink(world.root.join(target), world.root.join(at)).unwrap();
        };
        // Out of a write repo, into the read-only one, and into a write repo
        // from outside.
        link("outside", "api/escape");
        link("docs/guide", "api/guide");
        link("api/src", "outside/src");
        assert_eq!(
            world.verdict(AcceptEdits, true, &["api/escape/x.txt"]),
            Verdict::Ask
        );
        assert_eq!(
            world.verdict(AcceptEdits, false, &["api/escape/x.txt"]),
            Verdict::Ask
        );
        assert!(matches!(
            world.verdict(AcceptEdits, true, &["api/guide/intro.md"]),
            Verdict::Deny(_)
        ));
        assert_eq!(
            world.verdict(AcceptEdits, true, &["outside/src/lib.rs"]),
            Verdict::Allow
        );
        // A repo whose own path goes through a link still holds its files.
        link("web", "site");
        let mut repos = world.repos.clone();
        repos[1].path = world.root.join("site").to_str().unwrap().to_owned();
        let access = ToolAccess::Files {
            paths: vec![world.root.join("web/index.html")],
            write: true,
        };
        assert_eq!(
            decide(
                AcceptEdits,
                &place(&access, &repos, &world.root.join(ARTIFACTS)),
                &repos
            ),
            Verdict::Allow
        );
    }
}
