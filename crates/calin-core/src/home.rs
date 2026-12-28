//! The data directory. Every path Calin writes to is derived here.

use std::ffi::OsString;
use std::path::{Path, PathBuf};

/// Overrides the data directory.
pub const ENV_HOME: &str = "CALIN_HOME";

/// Set in the environment of every agent: the session's artifacts folder.
pub const ENV_ARTIFACTS_DIR: &str = "CALIN_ARTIFACTS_DIR";

/// The artifacts folder's name in a session's work folder.
pub(crate) const ARTIFACTS_FOLDER: &str = "artifacts";

const DEFAULT_DIR: &str = ".calin";

#[derive(Debug, thiserror::Error)]
pub enum HomeError {
    #[error("cannot find the user's home directory; set {ENV_HOME} or pass --home")]
    NoUserHome,
    #[error("cannot resolve the data directory: {0}")]
    Io(#[from] std::io::Error),
}

/// The root of Calin's machine-local state (design spec, "State on disk").
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Home {
    root: PathBuf,
}

impl Home {
    pub fn new(root: impl Into<PathBuf>) -> Self {
        Self { root: root.into() }
    }

    pub fn root(&self) -> &Path {
        &self.root
    }

    /// The SQLite index.
    pub fn db_path(&self) -> PathBuf {
        self.root.join("calin.db")
    }

    /// Held locked by the process that owns the data directory.
    pub fn lock_path(&self) -> PathBuf {
        self.root.join("calin.lock")
    }

    /// The repos registered on this machine. Configuration, not a projection
    /// of the logs, which is why it is a file of its own and not in the index.
    pub fn repos_path(&self) -> PathBuf {
        self.root.join("repos.json")
    }

    /// Commands agents proposed for repos, waiting for the user (workspace
    /// spec, section 6, "Repo commands"). Configuration beside the repos,
    /// replaced and deleted as the user decides, so not a session's log.
    pub fn repo_proposals_path(&self) -> PathBuf {
        self.root.join("repo_proposals.json")
    }

    /// Automations, with their runs and what their triggers have seen
    /// (integrations spec, section 3). Machine-local: they run here.
    pub fn automations_path(&self) -> PathBuf {
        self.root.join("automations.json")
    }

    /// Machine-local settings: the home repo, the scan roots, the clone root.
    pub fn settings_path(&self) -> PathBuf {
        self.root.join("settings.json")
    }

    /// When the home repo was last pulled well, and the hash it was on
    /// (workspace spec, section 8).
    pub fn home_pull_path(&self) -> PathBuf {
        self.root.join("home-pull.json")
    }

    /// Where declared repos are cloned to when the settings name no place.
    pub fn default_clone_root(&self) -> PathBuf {
        self.root.join("repos")
    }

    pub fn sessions_dir(&self) -> PathBuf {
        self.root.join("sessions")
    }

    pub fn session_dir(&self, session_id: &str) -> PathBuf {
        self.sessions_dir().join(session_id)
    }

    /// The session's append-only event log.
    pub fn log_path(&self, session_id: &str) -> PathBuf {
        self.session_dir(session_id).join("events.ndjson")
    }

    /// What the session was created with. The events do not carry the title
    /// or the runner, so a reindex reads them from here.
    pub fn meta_path(&self, session_id: &str) -> PathBuf {
        self.session_dir(session_id).join("session.json")
    }

    /// The files sent with the session's messages (workspace spec, section 1):
    /// beside the worktrees, never inside one, so no commit picks them up.
    pub fn attachments_dir(&self, session_id: &str) -> PathBuf {
        self.session_dir(session_id).join("attachments")
    }

    /// Uploads not sent with a message yet.
    pub fn uploads_dir(&self) -> PathBuf {
        self.root.join("uploads")
    }

    /// The session's work folder: the worktrees of its `write` repos, one per
    /// repo name, and the agent's working directory when it has no repo.
    pub fn work_dir(&self, session_id: &str) -> PathBuf {
        self.session_dir(session_id).join("work")
    }

    /// Where the session's agents create the files meant for the user to read
    /// (workspace spec, section 7).
    pub fn artifacts_dir(&self, session_id: &str) -> PathBuf {
        self.work_dir(session_id).join(ARTIFACTS_FOLDER)
    }
}

/// The data directory: `explicit` (the `--home` flag) if given, else
/// `CALIN_HOME`, else `~/.calin`. This is the only place that reads the
/// environment for it, and only the binary calls it.
pub fn resolve_home(explicit: Option<PathBuf>) -> Result<Home, HomeError> {
    home_from(explicit, std::env::var_os(ENV_HOME), std::env::home_dir())
}

/// [`resolve_home`], given what it reads from the environment.
fn home_from(
    explicit: Option<PathBuf>,
    env_home: Option<OsString>,
    user_home: Option<PathBuf>,
) -> Result<Home, HomeError> {
    let root = pick_root(explicit, env_home, user_home).ok_or(HomeError::NoUserHome)?;
    Ok(Home::new(std::path::absolute(root)?))
}

fn pick_root(
    explicit: Option<PathBuf>,
    env_home: Option<OsString>,
    user_home: Option<PathBuf>,
) -> Option<PathBuf> {
    explicit
        .or_else(|| {
            env_home
                .filter(|value| !value.is_empty())
                .map(PathBuf::from)
        })
        .or_else(|| user_home.map(|home| home.join(DEFAULT_DIR)))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_flag_wins_over_the_environment_and_the_default() {
        let user = Some(PathBuf::from("/home/u"));
        assert_eq!(
            pick_root(Some("/flag".into()), Some("/env".into()), user.clone()),
            Some(PathBuf::from("/flag"))
        );
        assert_eq!(
            pick_root(None, Some("/env".into()), user.clone()),
            Some(PathBuf::from("/env"))
        );
        assert_eq!(
            pick_root(None, None, user.clone()),
            Some(PathBuf::from("/home/u/.calin"))
        );
        assert_eq!(
            pick_root(None, Some(OsString::new()), user),
            Some(PathBuf::from("/home/u/.calin"))
        );
        assert_eq!(pick_root(None, None, None), None);
    }

    #[test]
    fn the_data_directory_is_absolute_and_needs_somewhere_to_be() {
        let home = home_from(None, Some("/env".into()), None).unwrap();
        assert_eq!(home.root(), Path::new("/env"));
        let relative = home_from(Some("data".into()), None, None).unwrap();
        assert_eq!(
            relative.root(),
            std::env::current_dir().unwrap().join("data")
        );
        assert!(matches!(
            home_from(None, None, None),
            Err(HomeError::NoUserHome)
        ));
        assert!(matches!(
            home_from(Some(PathBuf::new()), None, None),
            Err(HomeError::Io(_))
        ));
        // The flag is the caller's: the environment is not needed for it.
        assert_eq!(
            resolve_home(Some("/flag".into())).unwrap().root(),
            Path::new("/flag")
        );
    }

    #[test]
    fn every_path_is_under_the_root() {
        let home = Home::new("/data");
        assert_eq!(home.db_path(), PathBuf::from("/data/calin.db"));
        assert_eq!(
            home.log_path("s1"),
            PathBuf::from("/data/sessions/s1/events.ndjson")
        );
        assert_eq!(
            home.meta_path("s1"),
            PathBuf::from("/data/sessions/s1/session.json")
        );
        assert_eq!(home.work_dir("s1"), PathBuf::from("/data/sessions/s1/work"));
        assert_eq!(
            home.artifacts_dir("s1"),
            PathBuf::from("/data/sessions/s1/work/artifacts")
        );
        assert_eq!(
            home.attachments_dir("s1"),
            PathBuf::from("/data/sessions/s1/attachments")
        );
        assert_eq!(home.uploads_dir(), PathBuf::from("/data/uploads"));
        assert_eq!(home.repos_path(), PathBuf::from("/data/repos.json"));
        assert_eq!(home.settings_path(), PathBuf::from("/data/settings.json"));
        assert_eq!(
            home.automations_path(),
            PathBuf::from("/data/automations.json")
        );
        assert_eq!(home.home_pull_path(), PathBuf::from("/data/home-pull.json"));
        assert_eq!(home.default_clone_root(), PathBuf::from("/data/repos"));
    }
}
