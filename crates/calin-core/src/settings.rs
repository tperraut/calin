//! Machine-local settings, kept in `<home>/settings.json`.

use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

use calin_proto::{Fallback, PermissionMode, Role, RunnerModel, Settings, WorktreeRetention};

use crate::error::{Error, Result};
use crate::home::Home;
use crate::json_file;
use crate::repos::blocking;

/// How many root sessions prepare or run at once when the settings do not
/// say (the "queue" semantics in `calin-proto/src/api.rs`).
pub(crate) const DEFAULT_MAX_PARALLEL: u32 = 4;
/// Minutes between two reads of a repo's pull requests and runs (GitHub work spec, section 4).
pub(crate) const DEFAULT_GITHUB_REFRESH_MINUTES: u32 = 5;
const MAX_GITHUB_REFRESH_MINUTES: u32 = 120;
/// The most the limit can be set to: each running session is an agent process.
const MAX_MAX_PARALLEL: u32 = 64;

pub(crate) struct SettingsStore {
    path: PathBuf,
    default_clone_root: PathBuf,
    /// Held across the validation and the file write of a change.
    current: tokio::sync::Mutex<Settings>,
}

impl SettingsStore {
    /// Reads the settings. A file that is missing is the defaults; one that
    /// cannot be read or parsed is the defaults too, with one warning: the
    /// server must start whatever state the file is in.
    pub(crate) async fn load(home: &Home) -> Self {
        let path = home.settings_path();
        let file = path.clone();
        let current = blocking(move || Ok(read(&file))).await.unwrap_or_default();
        Self {
            path,
            default_clone_root: home.default_clone_root(),
            current: tokio::sync::Mutex::new(current),
        }
    }

    /// The settings in effect: what is stored, with the clone root and the
    /// session limit filled in.
    pub(crate) async fn get(&self) -> Settings {
        self.effective(self.current.lock().await.clone())
    }

    /// Validates `wanted`, stores it in place of the current settings and
    /// returns the settings then in effect.
    pub(crate) async fn replace(&self, wanted: Settings) -> Result<Settings> {
        let mut current = self.current.lock().await;
        let settings = blocking(move || validate(wanted)).await?;
        let (path, stored) = (self.path.clone(), settings.clone());
        blocking(move || json_file::write(&path, &stored)).await?;
        *current = settings.clone();
        Ok(self.effective(settings))
    }

    /// [`Self::replace`] with what `change` makes of the stored settings
    /// (not the defaults filled in), in one step: no other change comes between.
    pub(crate) async fn modify(&self, change: impl FnOnce(&mut Settings)) -> Result<Settings> {
        let mut current = self.current.lock().await;
        let mut wanted = current.clone();
        change(&mut wanted);
        let settings = blocking(move || validate(wanted)).await?;
        let (path, stored) = (self.path.clone(), settings.clone());
        blocking(move || json_file::write(&path, &stored)).await?;
        *current = settings.clone();
        Ok(self.effective(settings))
    }

    fn effective(&self, mut settings: Settings) -> Settings {
        if settings.clone_root.is_none() {
            settings.clone_root = Some(self.default_clone_root.to_string_lossy().into_owned());
        }
        // A file edited by hand may hold a limit `replace` would refuse.
        let limit = settings.max_parallel.unwrap_or(DEFAULT_MAX_PARALLEL);
        settings.max_parallel = Some(limit.clamp(1, MAX_MAX_PARALLEL));
        let minutes = settings
            .github_refresh_minutes
            .unwrap_or(DEFAULT_GITHUB_REFRESH_MINUTES);
        settings.github_refresh_minutes = Some(minutes.min(MAX_GITHUB_REFRESH_MINUTES));
        settings.default_permission_mode = Some(default_permission_mode(&settings));
        settings.roles = Some(roles(&settings));
        settings
    }
}

/// The permission mode of a session that names none: what the settings say,
/// else autonomous, which is what a user who installed an agent orchestrator expects.
pub(crate) fn default_permission_mode(settings: &Settings) -> PermissionMode {
    settings
        .default_permission_mode
        .unwrap_or(PermissionMode::Autonomous)
}

fn read(path: &Path) -> Settings {
    let bytes = match std::fs::read(path) {
        Ok(bytes) => bytes,
        // The state of a server nobody configured yet.
        Err(err) if err.kind() == std::io::ErrorKind::NotFound => return Settings::default(),
        Err(err) => {
            tracing::warn!(path = %path.display(), %err, "cannot read the settings; using the defaults");
            return Settings::default();
        }
    };
    serde_json::from_slice(&bytes).unwrap_or_else(|err| {
        tracing::warn!(path = %path.display(), %err, "the settings are corrupt; using the defaults");
        Settings::default()
    })
}

/// Blocking. Checks the settings against the disk and puts every path in
/// its canonical form, so that later comparisons are plain string ones.
fn validate(wanted: Settings) -> Result<Settings> {
    let home_repo = filled(wanted.home_repo).map(home_repo).transpose()?;
    let scan_roots = scan_roots(wanted.scan_roots)?;
    let clone_root = filled(wanted.clone_root).map(clone_root).transpose()?;
    if let Some(limit) = wanted.max_parallel
        && !(1..=MAX_MAX_PARALLEL).contains(&limit)
    {
        return Err(Error::Invalid(format!(
            "max_parallel must be between 1 and {MAX_MAX_PARALLEL}; it is {limit}"
        )));
    }
    if let Some(minutes) = wanted.github_refresh_minutes
        && minutes > MAX_GITHUB_REFRESH_MINUTES
    {
        return Err(Error::Invalid(format!(
            "github_refresh_minutes must be between 0 and {MAX_GITHUB_REFRESH_MINUTES}; it is {minutes}"
        )));
    }
    let github_project = filled(wanted.github_project);
    if let Some(named) = &github_project
        && calin_git::ProjectRef::parse(named).is_none()
    {
        return Err(Error::Invalid(format!(
            "github_project must be owner/number or a project URL, not {named:?}"
        )));
    }
    Ok(Settings {
        home_repo,
        scan_roots,
        clone_root,
        max_parallel: wanted.max_parallel,
        default_runner: filled(wanted.default_runner),
        default_efforts: wanted.default_efforts,
        default_tools: checked_tools(wanted.default_tools)?,
        // A blank model is no default.
        default_models: wanted
            .default_models
            .into_iter()
            .filter_map(|(runner, model)| Some((runner, filled(Some(model))?)))
            .collect(),
        default_permission_mode: wanted.default_permission_mode,
        github_refresh_minutes: wanted.github_refresh_minutes,
        home_pull: wanted.home_pull,
        github_project,
        project_auto_move: wanted.project_auto_move,
        fallback: fallback(wanted.fallback)?,
        roles: wanted.roles.map(checked_roles).transpose()?,
        worktree_retention: wanted
            .worktree_retention
            .map(checked_retention)
            .transpose()?,
    })
}

/// No retention limit may be larger than this.
const MAX_RETENTION: u32 = 100_000;

fn checked_retention(retention: WorktreeRetention) -> Result<WorktreeRetention> {
    let values = [
        retention.keep_finished,
        retention.idle_days,
        retention.archived_days,
    ];
    if values.iter().any(|value| *value > MAX_RETENTION) {
        return Err(Error::Invalid(format!(
            "worktree_retention values must be between 0 and {MAX_RETENTION}"
        )));
    }
    Ok(retention)
}

/// The role a new session's lead takes when its request names none.
pub(crate) const PLANNER: &str = "planner";
/// At most this many roles, and this long a role's instructions.
const MAX_ROLES: usize = 32;
const MAX_INSTRUCTIONS: usize = 16 * 1024;

/// The roles in effect: the stored ones, else the four seeded ones.
pub(crate) fn roles(settings: &Settings) -> Vec<Role> {
    settings.roles.clone().unwrap_or_else(seeded_roles)
}

/// The four roles a new install starts with.
fn seeded_roles() -> Vec<Role> {
    let role = |name: &str, instructions: &str| Role {
        name: name.to_owned(),
        runner: None,
        model: None,
        effort: None,
        agent: None,
        instructions: instructions.to_owned(),
    };
    vec![
        role(
            PLANNER,
            "You lead this task. Plan it first, in a few steps, and declare them with \
             set_steps when that tool is there. Hand the independent parts to child sessions \
             with dispatch and a role (coder, reviewer, tester), each with a brief that \
             stands on its own. Merge their branches, check the result, and keep the steps \
             up to date until the task is done.",
        ),
        role(
            "coder",
            "You implement the change you are given. Keep the diff small, follow the \
             repository's conventions, run its tests, commit your work, then report what \
             you changed and how you checked it.",
        ),
        role(
            "reviewer",
            "You review a change. Read the diff against what it must do. Report only what \
             must change before it can ship, each with its file and line, most important \
             first. Do not edit the code.",
        ),
        role(
            "tester",
            "You test a change. Write or run the tests that show whether it works, edge \
             cases included. Report what passes and what fails, with the command that \
             shows each failure.",
        ),
    ]
}

/// Names one line, unique and not blank; instructions within bounds; a
/// model that cannot read as a CLI option.
fn checked_roles(roles: Vec<Role>) -> Result<Vec<Role>> {
    if roles.len() > MAX_ROLES {
        return Err(Error::Invalid(format!("at most {MAX_ROLES} roles")));
    }
    let mut checked: Vec<Role> = Vec::with_capacity(roles.len());
    for role in roles {
        let name = role.name.trim().to_owned();
        if name.is_empty() || name.contains(['\n', '\r']) || name.chars().count() > 64 {
            return Err(Error::Invalid(
                "a role's name must be one line of at most 64 characters".to_owned(),
            ));
        }
        if checked.iter().any(|other| other.name == name) {
            return Err(Error::Invalid(format!("the role {name} is listed twice")));
        }
        if role.instructions.len() > MAX_INSTRUCTIONS {
            return Err(Error::Invalid(format!(
                "the instructions of the role {name} are longer than {MAX_INSTRUCTIONS} bytes"
            )));
        }
        let model = filled(role.model);
        if let Some(model) = &model {
            crate::manager::check_model(model)?;
        }
        let agent = filled(role.agent);
        if let Some(agent) = &agent {
            crate::claude_catalog::check_name(agent)?;
        }
        checked.push(Role {
            name,
            runner: filled(role.runner),
            model,
            effort: role.effort,
            agent,
            instructions: role.instructions.trim().to_owned(),
        });
    }
    Ok(checked)
}

/// At most this many tools in one runner's list, and this long a name.
const MAX_TOOLS: usize = 64;
const MAX_TOOL_CHARS: usize = 64;

/// Claude Code's `--tools` value for its default set (`claude --help`).
pub(crate) const DEFAULT_TOOL_SET: &str = "default";

/// Each name trimmed and kept once. The list is joined with commas into one
/// argument, so a name is letters, digits and `_` only. `default` stands
/// alone: mixed with names its meaning is the CLI's guess. An empty list
/// stays: it allows no built-in tool.
fn checked_tools(wanted: BTreeMap<String, Vec<String>>) -> Result<BTreeMap<String, Vec<String>>> {
    let allowed = |c: char| c.is_ascii_alphanumeric() || c == '_';
    let mut checked = BTreeMap::new();
    for (runner, names) in wanted {
        if names.len() > MAX_TOOLS {
            return Err(Error::Invalid(format!(
                "default_tools.{runner} holds at most {MAX_TOOLS} tools"
            )));
        }
        let mut tools: Vec<String> = Vec::with_capacity(names.len());
        for name in names {
            let name = name.trim().to_owned();
            if name.is_empty() || name.len() > MAX_TOOL_CHARS || !name.chars().all(allowed) {
                return Err(Error::Invalid(format!(
                    "default_tools.{runner}: {name:?} is not a tool name"
                )));
            }
            if !tools.contains(&name) {
                tools.push(name);
            }
        }
        if tools.len() > 1 && tools.iter().any(|name| name == DEFAULT_TOOL_SET) {
            return Err(Error::Invalid(format!(
                "default_tools.{runner}: `{DEFAULT_TOOL_SET}` is the whole default set and \
                 takes no other name"
            )));
        }
        checked.insert(runner, tools);
    }
    Ok(checked)
}

/// At most this many pairs: more would never all be tried in a day.
const MAX_FALLBACK_PAIRS: usize = 8;

/// Each pair names a runner, once; a blank model is the runner's default.
fn fallback(wanted: Fallback) -> Result<Fallback> {
    if wanted.order.len() > MAX_FALLBACK_PAIRS {
        return Err(Error::Invalid(format!(
            "fallback.order holds at most {MAX_FALLBACK_PAIRS} pairs"
        )));
    }
    let mut order: Vec<RunnerModel> = Vec::new();
    for pair in wanted.order {
        let Some(runner) = filled(Some(pair.runner)) else {
            return Err(Error::Invalid(
                "every fallback pair names a runner".to_owned(),
            ));
        };
        let pair = RunnerModel {
            runner,
            model: filled(pair.model),
        };
        if order.contains(&pair) {
            return Err(Error::Invalid(format!(
                "the fallback pair {} is listed twice",
                pair.runner
            )));
        }
        order.push(pair);
    }
    Ok(Fallback {
        enabled: wanted.enabled,
        order,
    })
}

/// The root of the clone at `path`.
fn home_repo(path: String) -> Result<String> {
    let path = absolute("the home repo", &path)?;
    let clone = calin_git::inspect_clone(&path)
        .map_err(|err| Error::Invalid(format!("the home repo: {err}")))?;
    utf8("the home repo", &clone.root)
}

/// The scan roots as real directories, each once, in their order.
fn scan_roots(wanted: Vec<String>) -> Result<Vec<String>> {
    let mut scan_roots: Vec<String> = Vec::new();
    // A blank line of a form is not a root.
    for root in wanted.into_iter().filter_map(|root| filled(Some(root))) {
        let path = absolute("a scan root", &root)?;
        let real = std::fs::canonicalize(&path)
            .ok()
            .filter(|real| real.is_dir())
            .ok_or_else(|| {
                Error::Invalid(format!("the scan root {root} is not an existing directory"))
            })?;
        let real = utf8("a scan root", &real)?;
        if !scan_roots.contains(&real) {
            scan_roots.push(real);
        }
    }
    Ok(scan_roots)
}

fn clone_root(root: String) -> Result<String> {
    let path = absolute("the clone root", &root)?;
    // It may not exist yet: the first clone creates it.
    if path.exists() && !path.is_dir() {
        return Err(Error::Invalid(format!(
            "the clone root {root} is not a directory"
        )));
    }
    utf8("the clone root", &path)
}

/// The trimmed value, or `None` when there is nothing in it: how every
/// optional text of a request or a file is read.
pub(crate) fn filled(value: Option<String>) -> Option<String> {
    value
        .map(|value| value.trim().to_owned())
        .filter(|value| !value.is_empty())
}

fn absolute(what: &str, path: &str) -> Result<PathBuf> {
    let path = PathBuf::from(path);
    if path.is_absolute() {
        Ok(path)
    } else {
        Err(Error::Invalid(format!(
            "the path of {what} must be absolute"
        )))
    }
}

fn utf8(what: &str, path: &Path) -> Result<String> {
    path.to_str()
        .map(str::to_owned)
        .ok_or_else(|| Error::Invalid(format!("the path of {what} must be valid UTF-8")))
}

#[cfg(test)]
mod tests {
    use tempfile::TempDir;

    use super::*;
    use crate::testing::{git_repo, write_file};
    use calin_proto::{Effort, Role};

    fn tools(lists: &[(&str, &[&str])]) -> BTreeMap<String, Vec<String>> {
        lists
            .iter()
            .map(|(runner, names)| {
                (
                    runner.to_string(),
                    names.iter().map(|n| n.to_string()).collect(),
                )
            })
            .collect()
    }

    fn text(path: &Path) -> String {
        path.to_str().unwrap().to_owned()
    }

    fn pair(runner: &str, model: Option<&str>) -> RunnerModel {
        RunnerModel {
            runner: runner.to_owned(),
            model: model.map(str::to_owned),
        }
    }

    #[test]
    fn a_fallback_pair_names_a_runner_once_and_there_are_few() {
        let order = |pairs: Vec<RunnerModel>| Fallback {
            enabled: true,
            order: pairs,
        };
        let refused = |wanted: Fallback| match fallback(wanted) {
            Err(Error::Invalid(reason)) => reason,
            other => panic!("{other:?}"),
        };
        assert!(refused(order(vec![pair(" ", None)])).contains("names a runner"));
        assert!(
            refused(order(vec![pair("codex", None), pair(" codex", Some(""))]))
                .contains("listed twice")
        );
        assert!(refused(order(vec![pair("codex", None); 9])).contains("at most 8"));
        let role = |name: &str| Role {
            name: name.to_owned(),
            runner: None,
            model: None,
            effort: None,
            agent: None,
            instructions: String::new(),
        };
        let roles = |list: Vec<Role>| checked_roles(list).unwrap_err().to_string();
        assert!(roles(vec![role("a"), role(" a ")]).contains("listed twice"));
        assert!(roles(vec![role("  ")]).contains("one line"));
        assert!(roles(vec![role("two\nlines")]).contains("one line"));
        let long = Role {
            instructions: "x".repeat(MAX_INSTRUCTIONS + 1),
            ..role("long")
        };
        assert!(roles(vec![long]).contains("longer than"));
        let huge = WorktreeRetention {
            idle_days: MAX_RETENTION + 1,
            ..WorktreeRetention::default()
        };
        assert!(checked_retention(huge).is_err());
        let option = Role {
            model: Some("--dangerously".to_owned()),
            ..role("sly")
        };
        assert!(checked_roles(vec![option]).is_err());
        for bad in ["--dangerously", "two words", "a/b"] {
            let agent = Role {
                agent: Some(bad.to_owned()),
                ..role("sly")
            };
            assert!(roles(vec![agent]).contains("not an agent name"), "{bad}");
        }
        // The same runner with two models is two pairs.
        let two = order(vec![pair("codex", Some("a")), pair("codex", Some("b"))]);
        assert_eq!(fallback(two.clone()).unwrap(), two);
    }

    #[tokio::test]
    async fn defaults_fill_in_the_clone_root_and_nothing_is_written_until_asked() {
        let dir = TempDir::new().unwrap();
        let home = Home::new(dir.path());
        let store = SettingsStore::load(&home).await;
        assert_eq!(
            store.get().await,
            Settings {
                home_repo: None,
                scan_roots: Vec::new(),
                clone_root: Some(text(&dir.path().join("repos"))),
                max_parallel: Some(4),
                github_refresh_minutes: Some(5),
                default_permission_mode: Some(PermissionMode::Autonomous),
                roles: Some(seeded_roles()),
                ..Settings::default()
            }
        );
        let names: Vec<String> = seeded_roles().into_iter().map(|role| role.name).collect();
        assert_eq!(names, ["planner", "coder", "reviewer", "tester"]);
        assert!(!home.settings_path().exists());
    }

    #[tokio::test]
    async fn settings_are_validated_normalized_persisted_and_replaced_whole() {
        let dir = TempDir::new().unwrap();
        let work = TempDir::new().unwrap();
        let home = Home::new(dir.path());
        let repo = git_repo(work.path(), "home");
        let code = std::fs::canonicalize(work.path()).unwrap().join("code");
        std::fs::create_dir(&code).unwrap();
        let store = SettingsStore::load(&home).await;

        let stored = store
            .replace(Settings {
                // Spelled the long way round, with blanks around it.
                home_repo: Some(format!("  {}/../home ", repo.display())),
                scan_roots: vec![text(&code), "  ".to_owned(), format!("{}/", code.display())],
                clone_root: Some(text(&work.path().join("not/yet/there"))),
                max_parallel: Some(2),
                default_runner: Some(" codex ".to_owned()),
                default_models: [("claude", "sonnet"), ("codex", "  ")]
                    .map(|(r, m)| (r.to_owned(), m.to_owned()))
                    .into(),
                default_efforts: [("claude".to_owned(), Effort::Xhigh)].into(),
                default_tools: tools(&[("claude", &[" Bash ", "Skill", "Bash"]), ("codex", &[])]),
                roles: Some(vec![Role {
                    name: " critic ".to_owned(),
                    runner: Some(" ".to_owned()),
                    model: Some(" opus ".to_owned()),
                    effort: None,
                    agent: Some(" reviewer ".to_owned()),
                    instructions: " Be blunt. ".to_owned(),
                }]),
                worktree_retention: Some(WorktreeRetention {
                    keep_finished: 5,
                    idle_days: 0,
                    archived_days: 30,
                }),
                default_permission_mode: Some(PermissionMode::AcceptEdits),
                github_refresh_minutes: Some(10),
                home_pull: Some(false),
                github_project: Some(" https://github.com/orgs/acme/projects/3 ".to_owned()),
                project_auto_move: Some(true),
                fallback: Fallback {
                    enabled: true,
                    order: vec![pair(" codex ", Some(" gpt-6 ")), pair("claude", Some(" "))],
                },
            })
            .await
            .unwrap();
        let expected = Settings {
            home_repo: Some(text(&repo)),
            scan_roots: vec![text(&code)],
            clone_root: Some(text(&work.path().join("not/yet/there"))),
            max_parallel: Some(2),
            default_runner: Some("codex".to_owned()),
            default_models: [("claude".to_owned(), "sonnet".to_owned())].into(),
            default_efforts: [("claude".to_owned(), Effort::Xhigh)].into(),
            // Trimmed and kept once; an empty list stays, as no tool at all.
            default_tools: tools(&[("claude", &["Bash", "Skill"]), ("codex", &[])]),
            roles: Some(vec![Role {
                name: "critic".to_owned(),
                runner: None,
                model: Some("opus".to_owned()),
                effort: None,
                agent: Some("reviewer".to_owned()),
                instructions: "Be blunt.".to_owned(),
            }]),
            worktree_retention: Some(WorktreeRetention {
                keep_finished: 5,
                idle_days: 0,
                archived_days: 30,
            }),
            default_permission_mode: Some(PermissionMode::AcceptEdits),
            github_refresh_minutes: Some(10),
            home_pull: Some(false),
            github_project: Some("https://github.com/orgs/acme/projects/3".to_owned()),
            project_auto_move: Some(true),
            fallback: Fallback {
                enabled: true,
                order: vec![pair("codex", Some("gpt-6")), pair("claude", None)],
            },
        };
        assert_eq!(stored, expected);
        assert_eq!(store.get().await, expected);
        // A new process reads the same settings from the file.
        assert_eq!(SettingsStore::load(&home).await.get().await, expected);
        assert!(!dir.path().join("settings.json.tmp").exists());

        // A replacement is whole: what it leaves out is gone, and blank
        // values are absent ones.
        let cleared = store
            .replace(Settings {
                home_repo: Some(String::new()),
                scan_roots: Vec::new(),
                clone_root: Some("  ".to_owned()),
                max_parallel: None,
                ..Settings::default()
            })
            .await
            .unwrap();
        assert_eq!(cleared.home_repo, None);
        assert_eq!(cleared.clone_root, Some(text(&dir.path().join("repos"))));
        // The default is filled in on read and never stored.
        assert_eq!(cleared.max_parallel, Some(4));
        let on_disk: Settings =
            serde_json::from_slice(&std::fs::read(home.settings_path()).unwrap()).unwrap();
        assert_eq!(on_disk, Settings::default());
    }

    #[tokio::test]
    async fn what_does_not_hold_on_disk_is_invalid_and_changes_nothing() {
        let dir = TempDir::new().unwrap();
        let work = TempDir::new().unwrap();
        let repo = git_repo(work.path(), "home");
        write_file(&repo, "src/lib.rs", "");
        let file = work.path().join("file.txt");
        std::fs::write(&file, "x").unwrap();
        let store = SettingsStore::load(&Home::new(dir.path())).await;
        let good = Settings {
            home_repo: Some(text(&repo)),
            ..Settings::default()
        };
        store.replace(good.clone()).await.unwrap();

        let with_home = |home: &str| Settings {
            home_repo: Some(home.to_owned()),
            ..Settings::default()
        };
        let with_root = |root: &str| Settings {
            scan_roots: vec![text(work.path()), root.to_owned()],
            ..good.clone()
        };
        let with_clone_root = |root: &str| Settings {
            clone_root: Some(root.to_owned()),
            ..good.clone()
        };
        let with_limit = |limit: u32| Settings {
            max_parallel: Some(limit),
            ..good.clone()
        };
        for limit in [1, 64] {
            store.replace(with_limit(limit)).await.unwrap();
            assert_eq!(store.get().await.max_parallel, Some(limit));
        }
        let with_tool = |name: &str| Settings {
            default_tools: tools(&[("claude", &["Bash", name])]),
            ..good.clone()
        };
        // The CLI's default set, alone.
        let default_set = Settings {
            default_tools: tools(&[("claude", &["default"])]),
            ..good.clone()
        };
        store.replace(default_set.clone()).await.unwrap();
        assert_eq!(store.get().await.default_tools, default_set.default_tools);
        let before = store.replace(good.clone()).await.unwrap();
        let long = "T".repeat(65);
        let bad = [
            with_limit(0),
            with_limit(65),
            // A tool name is letters, digits and `_`, within bounds.
            with_tool(" "),
            with_tool("Read,Edit"),
            with_tool("Read Edit"),
            with_tool("Bash(git *)"),
            with_tool("\"Bash\""),
            with_tool("--model"),
            with_tool("Bash\nRead"),
            with_tool(&long),
            // `default` is the whole set: it takes no other name.
            with_tool("default"),
            // Not the root of a work tree, in each way a path can fail to be.
            with_home(&text(&repo.join("src"))),
            with_home(&text(work.path())),
            with_home(&text(&work.path().join("missing"))),
            with_home("relative/home"),
            with_root(&text(&work.path().join("missing"))),
            with_root(&text(&file)),
            with_root("relative/root"),
            with_clone_root("relative/clones"),
            with_clone_root(&text(&file)),
        ];
        for settings in bad {
            let result = store.replace(settings.clone()).await;
            assert!(matches!(result, Err(Error::Invalid(_))), "{settings:?}");
        }
        assert_eq!(store.get().await, before);
    }

    #[tokio::test]
    async fn a_corrupt_or_unreadable_file_is_the_defaults() {
        let dir = TempDir::new().unwrap();
        let home = Home::new(dir.path());
        let path = home.settings_path();
        let defaults = SettingsStore::load(&home).await.get().await;
        for garbage in ["", "{\"home_repo\": 7}", "[1, 2]", "{\"scan_roots\""] {
            std::fs::write(&path, garbage).unwrap();
            assert_eq!(
                SettingsStore::load(&home).await.get().await,
                defaults,
                "{garbage}"
            );
        }
        std::fs::remove_file(&path).unwrap();
        std::fs::create_dir(&path).unwrap();
        assert_eq!(SettingsStore::load(&home).await.get().await, defaults);
        std::fs::remove_dir(&path).unwrap();

        // A limit out of range in a file edited by hand is brought into it.
        for (stored, limit) in [("0", 1), ("900", 64), ("7", 7)] {
            std::fs::write(&path, format!("{{\"max_parallel\": {stored}}}")).unwrap();
            let read = SettingsStore::load(&home).await.get().await;
            assert_eq!(read.max_parallel, Some(limit), "{stored}");
        }

        // Unknown keys of a newer version are ignored, and saving replaces garbage.
        std::fs::write(&path, "{\"scan_roots\": [], \"later\": true}").unwrap();
        let store = SettingsStore::load(&home).await;
        assert_eq!(store.get().await, defaults);
        // So are those of an older one: the default budget, gone on 2026-11-30.
        let old = "{\"scan_roots\": [], \"default_budget\": {\"tokens\": 5, \"cost_usd\": null}}";
        std::fs::write(&path, old).unwrap();
        assert_eq!(SettingsStore::load(&home).await.get().await, defaults);
        std::fs::write(&path, "garbage").unwrap();
        store.replace(Settings::default()).await.unwrap();
        assert_eq!(SettingsStore::load(&home).await.get().await, defaults);
    }
}
