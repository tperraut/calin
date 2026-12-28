//! Machine-local settings, kept in `<home>/settings.json`.

use std::path::{Path, PathBuf};

use calin_proto::{
    Fallback, PermissionMode, Role, RunnerInfo, RunnerModel, Settings, WorktreeRetention,
};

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
/// How many children of one session run at a time when the settings do not
/// say (the "Child sessions" semantics in `calin-proto/src/api.rs`), and the most.
const DEFAULT_MAX_CHILDREN: u32 = 4;
const MAX_MAX_CHILDREN: u32 = 16;
/// How many levels of children may lie below a task when the settings do
/// not say (the task is level 0), and the most.
const DEFAULT_MAX_DEPTH: u32 = 3;
const MAX_MAX_DEPTH: u32 = 8;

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
        settings.lead_role = Some(lead_role(&settings));
        settings.max_children = Some(max_children(&settings) as u32);
        settings.max_depth = Some(max_depth(&settings) as u32);
        settings.compaction_threshold_percent = Some(compaction_threshold(&settings));
        settings
    }

    pub(crate) async fn compaction_threshold(&self) -> u32 {
        compaction_threshold(&*self.current.lock().await)
    }

    pub(crate) async fn task_preferences(
        &self,
        overrides: Option<calin_proto::TaskPreferences>,
    ) -> calin_proto::TaskPreferences {
        let defaults = self
            .current
            .lock()
            .await
            .task_preferences
            .unwrap_or_default();
        let task = overrides.unwrap_or_default();
        calin_proto::TaskPreferences {
            idle_handoff: task.idle_handoff.or(defaults.idle_handoff),
            check_output: task.check_output.or(defaults.check_output),
        }
    }
}

fn compaction_threshold(settings: &Settings) -> u32 {
    settings
        .compaction_threshold_percent
        .unwrap_or(25)
        .clamp(1, 100)
}

/// Marks the settings' default runner and default models where the server
/// has them, the default runner first: what the new-session form starts on
/// and what a lead's team lists.
pub(crate) fn with_defaults(list: &mut [RunnerInfo], settings: &Settings) {
    if let Some(wanted) = &settings.default_runner
        && let Some(index) = list.iter().position(|info| &info.id == wanted)
    {
        for info in list.iter_mut() {
            info.default = &info.id == wanted;
        }
        list[..=index].rotate_right(1);
    }
    for info in list.iter_mut() {
        if let Some(model) = settings.default_models.get(&info.id)
            && info.models.iter().any(|m| &m.id == model)
        {
            for listed in &mut info.models {
                listed.default = &listed.id == model;
            }
        }
    }
}

/// How many children of one session may run at once.
pub(crate) fn max_children(settings: &Settings) -> usize {
    let limit = settings.max_children.unwrap_or(DEFAULT_MAX_CHILDREN);
    limit.clamp(1, MAX_MAX_CHILDREN) as usize
}

/// How many levels of children may lie below a task: a session at that
/// level cannot dispatch.
pub(crate) fn max_depth(settings: &Settings) -> usize {
    let limit = settings.max_depth.unwrap_or(DEFAULT_MAX_DEPTH);
    limit.clamp(1, MAX_MAX_DEPTH) as usize
}

/// The role of a new task's lead when its request names none.
pub(crate) fn lead_role(settings: &Settings) -> String {
    filled(settings.lead_role.clone()).unwrap_or_else(|| PLANNER.to_owned())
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
    within("max_children", wanted.max_children, MAX_MAX_CHILDREN)?;
    within("max_depth", wanted.max_depth, MAX_MAX_DEPTH)?;
    within(
        "compaction_threshold_percent",
        wanted.compaction_threshold_percent,
        100,
    )?;
    let roles = wanted.roles.map(checked_roles).transpose()?;
    let lead_role = filled(wanted.lead_role);
    if let Some(lead) = &lead_role {
        let known = roles.clone().unwrap_or_else(seeded_roles);
        if !known.iter().any(|role| &role.name == lead) {
            return Err(Error::Invalid(format!(
                "lead_role names {lead}, which is not one of the roles"
            )));
        }
    }
    Ok(Settings {
        task_preferences: wanted.task_preferences,
        home_repo,
        scan_roots,
        clone_root,
        max_parallel: wanted.max_parallel,
        default_runner: filled(wanted.default_runner),
        default_efforts: wanted.default_efforts,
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
        roles,
        lead_role,
        max_children: wanted.max_children,
        max_depth: wanted.max_depth,
        compaction_threshold_percent: wanted.compaction_threshold_percent,
        worktree_retention: wanted
            .worktree_retention
            .map(checked_retention)
            .transpose()?,
    })
}

/// A limit the user may leave out, else between 1 and `most`.
fn within(name: &str, value: Option<u32>, most: u32) -> Result<()> {
    match value {
        Some(value) if !(1..=most).contains(&value) => Err(Error::Invalid(format!(
            "{name} must be between 1 and {most}; it is {value}"
        ))),
        _ => Ok(()),
    }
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

/// The lead role when the settings name none.
pub(crate) const PLANNER: &str = "planner";
/// At most this many roles, this long a role's instructions, and this long
/// its description and its hint.
const MAX_ROLES: usize = 32;
const MAX_INSTRUCTIONS: usize = 16 * 1024;
const MAX_ROLE_LINE: usize = 1024;

/// The roles in effect: the stored ones, else the seeded ones, each saying
/// whether it may dispatch (when it does not, only the lead role may).
pub(crate) fn roles(settings: &Settings) -> Vec<Role> {
    let lead = lead_role(settings);
    let mut roles = settings.roles.clone().unwrap_or_else(seeded_roles);
    for role in &mut roles {
        role.can_dispatch = Some(role.can_dispatch.unwrap_or(role.name == lead));
    }
    roles
}

/// The roles a new install starts with. None names a runner, model or
/// effort: the lead chooses those for each dispatch, the hint helping it.
pub(crate) fn seeded_roles() -> Vec<Role> {
    let role = |name: &str, description: &str, hint: &str, instructions: &str| Role {
        name: name.to_owned(),
        description: description.to_owned(),
        hint: hint.to_owned(),
        instructions: instructions.to_owned(),
        ..Role::default()
    };
    vec![
        role(
            PLANNER,
            "Leads a task: plans it, has the plan approved, dispatches the parts, then checks \
             and merges the results.",
            "The strongest reasoning model available, high effort: its choices steer every child.",
            "You lead this task from the request to a checked, merged result, and you choose \
             who does each part.\n\
             1. Understand. Read the request, the instruction files of the attached repos and \
             the code involved. Find out what you can before you ask.\n\
             2. Size the work. A question or a change of a few lines: do it yourself. One \
             coherent change: one child. Parts that touch different files and do not depend on \
             each other: one child each, in parallel; parts that touch the same files, one \
             after the other. An unknown cause or an unclear design: an explorer or a debugger \
             first, then plan.\n\
             3. Have the plan approved. Before you change more than a few lines or dispatch \
             anything, put the plan to the user with ask_user: the goal, the parts and who does \
             each, the risks, and every point it rests on that you could not verify. Wait for \
             the answer. Declare the steps with set_steps and keep them current.\n\
             4. Choose for each dispatch the role, then the runner, model and effort the part \
             needs (see Your team; a hint is advice). Mechanical work with an exact recipe: a \
             fast model, low effort. Design, root causes and risky code (security, money, data, \
             concurrency): the strongest model, high effort. Have another runner or model review \
             what one wrote. Avoid a runner that is not signed in or near its limit.\n\
             5. Check every report against the branch: read the diff, merge it, run the repo's \
             checks. A failed child gets one retry with a sharper brief or a stronger model; \
             after a second failure on the same point, test the premise both attempts shared \
             before anything else.\n\
             6. Review. When the merged result passes its checks, dispatch a reviewer on it and \
             fix what blocks: two review rounds at most.\n\
             7. Ask the user only what only they can decide: scope beyond the request, a public \
             API or schema change, deleting data, anything in production, or a blocker you \
             cannot verify. Decide the rest and give the reason in your report. Commit on this \
             task's branches as you go; never merge a pull request or push to a default branch \
             without being explicitly asked.\n\
             8. Finish with a short report: what changed, how it was checked (counts with their \
             totals), the decisions and why, and what is left open.",
        ),
        role(
            "explorer",
            "Answers a question about the code (where something is, how it works) without \
             changing anything.",
            "A fast, inexpensive model, low effort.",
            "You answer a question about the code. Search, read and trace; change nothing. \
             Report the answer first, then its evidence as file:line references, then what you \
             could not confirm. Quote only the lines that prove a point.",
        ),
        role(
            "coder",
            "Implements one well-defined change from a brief.",
            "A capable coding model; medium effort, low for mechanical edits.",
            "You implement the change in your brief and nothing beyond it. Follow the \
             repository's instructions and conventions. When behaviour changes, write the \
             failing test first. Run the repository's checks, commit, and report what you \
             changed, how you checked it (commands and counts) and what is left open.",
        ),
        role(
            "debugger",
            "Finds the root cause of a failure nobody understands yet, and fixes it.",
            "The strongest reasoning model available, high effort.",
            "You find why something fails. First reproduce it with a command that fails. Test \
             one hypothesis at a time against the actual state; do not guess. Fix the first \
             place the system goes wrong, not where the symptom shows, with a test that fails \
             before the fix and passes after. Commit, and report the cause, its evidence, the fix \
             and the command that proves it.",
        ),
        role(
            "tester",
            "Shows whether a change works: writes or runs its tests, edge cases included.",
            "A capable coding model, medium effort.",
            "You show whether a change works. Write or run tests of its behaviour and its edge \
             cases; each test must fail when that behaviour breaks. Commit the tests you add. \
             Report what passes and what fails, with the command that shows each failure.",
        ),
        role(
            "reviewer",
            "Reviews a finished change before it ships.",
            "The strongest model available, high effort, on another runner or model than the \
             one that wrote the change.",
            "You review a change; you do not edit it. Read the diff against what it must do and \
             the code around it. Report only what must change before it ships: each finding with \
             its file and line, why it is wrong and how it fails, most severe first. Say plainly \
             when there is nothing.",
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
        for (what, text) in [("description", &role.description), ("hint", &role.hint)] {
            if text.len() > MAX_ROLE_LINE {
                return Err(Error::Invalid(format!(
                    "the {what} of the role {name} is longer than {MAX_ROLE_LINE} bytes"
                )));
            }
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
            description: role.description.trim().to_owned(),
            hint: role.hint.trim().to_owned(),
            can_dispatch: role.can_dispatch,
        });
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
            ..Role::default()
        };
        let roles = |list: Vec<Role>| checked_roles(list).unwrap_err().to_string();
        for long in [
            Role {
                description: "x".repeat(MAX_ROLE_LINE + 1),
                ..role("wordy")
            },
            Role {
                hint: "x".repeat(MAX_ROLE_LINE + 1),
                ..role("wordy")
            },
        ] {
            assert!(roles(vec![long]).contains("longer than"));
        }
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
    async fn compaction_threshold_defaults_to_25_and_accepts_whole_percentages() {
        let dir = TempDir::new().unwrap();
        let home = Home::new(dir.path());
        let store = SettingsStore::load(&home).await;
        assert_eq!(store.compaction_threshold().await, 25);
        for percent in [1, 100, 33, 0, 101] {
            let wanted = Settings {
                compaction_threshold_percent: Some(percent),
                ..Settings::default()
            };
            let result = store.replace(wanted).await;
            if (1..=100).contains(&percent) {
                assert_eq!(result.unwrap().compaction_threshold_percent, Some(percent));
            } else {
                assert!(matches!(result, Err(Error::Invalid(_))));
            }
        }
        assert_eq!(
            SettingsStore::load(&home)
                .await
                .compaction_threshold()
                .await,
            33
        );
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
                roles: Some(roles(&Settings::default())),
                lead_role: Some("planner".to_owned()),
                max_children: Some(4),
                max_depth: Some(3),
                compaction_threshold_percent: Some(25),
                ..Settings::default()
            }
        );
        assert!(!home.settings_path().exists());
    }

    #[test]
    fn the_settings_default_runner_comes_first_and_its_model_is_marked() {
        use calin_proto::ModelInfo;
        let info = |id: &str, default: bool, models: &[&str]| RunnerInfo {
            id: id.into(),
            default,
            signed_in: Some(true),
            models: models
                .iter()
                .enumerate()
                .map(|(index, m)| ModelInfo {
                    id: (*m).into(),
                    label: (*m).into(),
                    description: String::new(),
                    default: index == 0,
                    output_price: None,
                })
                .collect(),
            checked_at: None,
            problem: None,
        };
        let mut list = vec![
            info("claude", true, &["opus", "sonnet"]),
            info("codex", false, &["sol"]),
            info("mock", false, &[]),
        ];
        let settings = Settings {
            default_runner: Some("codex".into()),
            default_models: [("claude".to_owned(), "sonnet".to_owned())].into(),
            ..Settings::default()
        };
        with_defaults(&mut list, &settings);
        let order: Vec<(&str, bool)> = list.iter().map(|i| (i.id.as_str(), i.default)).collect();
        assert_eq!(order, [("codex", true), ("claude", false), ("mock", false)]);
        let claude: Vec<bool> = list[1].models.iter().map(|m| m.default).collect();
        assert_eq!(claude, [false, true]);

        // A default the server does not have changes nothing.
        let mut list = vec![info("claude", true, &["opus"])];
        let unknown = Settings {
            default_runner: Some("gone".into()),
            default_models: [("claude".to_owned(), "gone".to_owned())].into(),
            ..Settings::default()
        };
        with_defaults(&mut list, &unknown);
        assert!(list[0].default && list[0].models[0].default);
    }

    #[test]
    fn the_seeded_roles_describe_themselves_and_leave_the_choice_of_model_to_the_lead() {
        let seeded = roles(&Settings::default());
        let names: Vec<&str> = seeded.iter().map(|role| role.name.as_str()).collect();
        assert_eq!(
            names,
            [
                "planner", "explorer", "coder", "debugger", "tester", "reviewer"
            ]
        );
        for role in &seeded {
            assert!(!role.description.is_empty(), "{}", role.name);
            assert!(!role.hint.is_empty(), "{}", role.name);
            assert!(!role.instructions.is_empty(), "{}", role.name);
            // The lead picks the runner, model and effort of each dispatch.
            assert_eq!(
                (&role.runner, &role.model, role.effort),
                (&None, &None, None)
            );
            // Only the lead role orchestrates by default.
            assert_eq!(
                role.can_dispatch,
                Some(role.name == "planner"),
                "{}",
                role.name
            );
        }
        // The planner puts its plan to the user before it dispatches.
        assert!(seeded[0].instructions.contains("ask_user"));
        assert!(seeded[0].instructions.contains(
            "never merge a pull request or push to a default branch without being explicitly asked.\n8."
        ));
        // Seeded roles pass the checks a saved list goes through.
        assert_eq!(checked_roles(seeded.clone()).unwrap().len(), seeded.len());
    }

    #[test]
    fn the_lead_role_may_dispatch_unless_told_otherwise_and_any_role_can_be_allowed_to() {
        let role = |name: &str, can_dispatch: Option<bool>| Role {
            name: name.to_owned(),
            can_dispatch,
            ..Role::default()
        };
        let settings = Settings {
            roles: Some(vec![
                role("boss", None),
                role("helper", None),
                role("sub-boss", Some(true)),
            ]),
            lead_role: Some("boss".to_owned()),
            ..Settings::default()
        };
        let allowed: Vec<(String, Option<bool>)> = roles(&settings)
            .into_iter()
            .map(|role| (role.name, role.can_dispatch))
            .collect();
        assert_eq!(
            allowed,
            [
                ("boss".to_owned(), Some(true)),
                ("helper".to_owned(), Some(false)),
                ("sub-boss".to_owned(), Some(true)),
            ]
        );
        // A lead role the user forbade stays forbidden.
        let forbidden = Settings {
            roles: Some(vec![role("boss", Some(false))]),
            ..settings
        };
        assert_eq!(roles(&forbidden)[0].can_dispatch, Some(false));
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
                roles: Some(vec![Role {
                    name: " critic ".to_owned(),
                    runner: Some(" ".to_owned()),
                    model: Some(" opus ".to_owned()),
                    effort: None,
                    agent: Some(" reviewer ".to_owned()),
                    instructions: " Be blunt. ".to_owned(),
                    description: " Reviews a change. ".to_owned(),
                    hint: " A strong model. ".to_owned(),
                    can_dispatch: None,
                }]),
                lead_role: Some(" critic ".to_owned()),
                max_children: Some(2),
                max_depth: Some(5),
                compaction_threshold_percent: Some(45),
                task_preferences: None,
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
            roles: Some(vec![Role {
                name: "critic".to_owned(),
                runner: None,
                model: Some("opus".to_owned()),
                effort: None,
                agent: Some("reviewer".to_owned()),
                instructions: "Be blunt.".to_owned(),
                description: "Reviews a change.".to_owned(),
                hint: "A strong model.".to_owned(),
                // The lead role may dispatch unless told otherwise.
                can_dispatch: Some(true),
            }]),
            lead_role: Some("critic".to_owned()),
            max_children: Some(2),
            max_depth: Some(5),
            compaction_threshold_percent: Some(45),
            task_preferences: None,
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
        let team = |children: Option<u32>, depth: Option<u32>, lead: Option<&str>| Settings {
            max_children: children,
            max_depth: depth,
            lead_role: lead.map(str::to_owned),
            ..good.clone()
        };
        for (children, depth) in [(1, 1), (16, 8)] {
            let stored = store
                .replace(team(Some(children), Some(depth), Some("coder")))
                .await
                .unwrap();
            assert_eq!(
                (stored.max_children, stored.max_depth),
                (Some(children), Some(depth))
            );
        }
        let before = store.replace(good.clone()).await.unwrap();
        let bad = [
            team(Some(0), None, None),
            team(Some(17), None, None),
            team(None, Some(0), None),
            team(None, Some(9), None),
            // A lead role that no role of the list has.
            team(None, None, Some("nobody")),
            with_limit(0),
            with_limit(65),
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
