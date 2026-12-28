use std::sync::Arc;
use std::time::Duration;

use calin_proto::RunnerInfo;
use tokio::sync::Mutex;
use tokio::time::Instant;

use crate::claude::{ClaudeConfig, ClaudeRunner};
use crate::codex::{CodexConfig, CodexRunner};
use crate::mock::{MockConfig, MockRunner};
use crate::runner::{Discovery, Runner};

/// The CLI version the Claude runner's fixtures were recorded with.
const CLAUDE_TESTED_VERSION: &str = "2.1.332";
/// The CLI version the Codex runner's fixtures were recorded with.
const CODEX_TESTED_VERSION: &str = "0.172.0";

/// Set to `1` to run every agent on the mock runner.
const ENV_DRY_RUN: &str = "CALIN_DRY_RUN";
/// Milliseconds the mock runner waits before each chunk.
const ENV_MOCK_DELAY_MS: &str = "CALIN_MOCK_DELAY_MS";
/// Milliseconds until the window of the mock's `demo: limit` resets.
const ENV_MOCK_LIMIT_RESET_MS: &str = "CALIN_MOCK_LIMIT_RESET_MS";

/// How long what the CLIs said about themselves is reused before asking again.
const CATALOG_TTL: Duration = Duration::from_secs(60);

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct RegistryConfig {
    /// Resolve every runner id to the mock runner.
    pub dry_run: bool,
    pub mock: MockConfig,
    /// How to run Claude Code. `None` leaves the Claude runner out, which is
    /// what keeps a default registry independent of the machine it is on.
    pub claude: Option<ClaudeConfig>,
    /// How to run Codex; `None` leaves the Codex runner out.
    pub codex: Option<CodexConfig>,
}

impl RegistryConfig {
    /// Reads `CALIN_DRY_RUN`, `CALIN_MOCK_DELAY_MS`, `CALIN_CLAUDE_BIN` and
    /// `CALIN_CODEX_BIN`.
    /// Only the binary calls this; everything else receives a config, so
    /// tests never touch the process environment.
    pub fn from_env() -> Self {
        Self {
            claude: Some(ClaudeConfig::from_env()),
            codex: Some(CodexConfig::from_env()),
            ..Self::from_values(
                std::env::var(ENV_DRY_RUN).ok().as_deref(),
                std::env::var(ENV_MOCK_DELAY_MS).ok().as_deref(),
                std::env::var(ENV_MOCK_LIMIT_RESET_MS).ok().as_deref(),
            )
        }
    }

    fn from_values(
        dry_run: Option<&str>,
        mock_delay_ms: Option<&str>,
        mock_limit_reset_ms: Option<&str>,
    ) -> Self {
        let mut config = Self {
            dry_run: dry_run.is_some_and(|value| value.trim() == "1"),
            ..Self::default()
        };
        // An unparseable delay keeps the default: every setting must have a working value.
        if let Some(ms) = mock_delay_ms.and_then(|value| value.trim().parse().ok()) {
            config.mock.delay = Duration::from_millis(ms);
        }
        let reset = mock_limit_reset_ms.and_then(|value| value.trim().parse().ok());
        config.mock.limit_reset = reset.map(Duration::from_millis);
        config
    }
}

/// The runners this server can start. The first one is the default.
#[derive(Clone)]
pub struct RunnerRegistry {
    dry_run: bool,
    mock: Arc<dyn Runner>,
    runners: Vec<Arc<dyn Runner>>,
    /// Shared by the clones, so every caller sees one cache.
    catalog: Arc<Mutex<Catalog>>,
}

/// The last list of runners and when it was made.
#[derive(Default)]
struct Catalog {
    at: Option<Instant>,
    list: Vec<RunnerInfo>,
}

impl RunnerRegistry {
    /// A registry holding the mock runner and, outside dry run, the Claude
    /// and Codex runners whose CLI can be run, in that order. The first one
    /// is the default; without either the mock is. Probing a CLI blocks for
    /// a few milliseconds.
    pub fn new(config: RegistryConfig) -> Self {
        let mock: Arc<dyn Runner> = Arc::new(MockRunner::new(config.mock));
        let mut registry = Self {
            dry_run: config.dry_run,
            runners: vec![Arc::clone(&mock)],
            mock,
            catalog: Arc::default(),
        };
        if config.dry_run {
            return registry;
        }
        let mut found: Vec<Arc<dyn Runner>> = Vec::new();
        if let Some(claude) = config.claude {
            let runner = ClaudeRunner::new(claude);
            if available("claude", runner.probe(), CLAUDE_TESTED_VERSION) {
                found.push(Arc::new(runner));
            }
        }
        if let Some(codex) = config.codex {
            let runner = CodexRunner::new(codex);
            if available("codex", runner.probe(), CODEX_TESTED_VERSION) {
                found.push(Arc::new(runner));
            }
        }
        registry.runners.splice(0..0, found);
        registry
    }

    /// Adds a runner after the existing ones, replacing one with the same id.
    pub fn register(&mut self, runner: Arc<dyn Runner>) {
        match self.runners.iter_mut().find(|r| r.id() == runner.id()) {
            Some(existing) => *existing = runner,
            None => self.runners.push(runner),
        }
    }

    pub fn dry_run(&self) -> bool {
        self.dry_run
    }

    /// Why no task can give its agents an advisor, from the first runner that
    /// says so. Not in dry run: the mock has none to prevent.
    pub fn advisor_problem(&self) -> Option<String> {
        if self.dry_run {
            return None;
        }
        self.runners
            .iter()
            .find_map(|runner| runner.advisor_problem())
    }

    /// Runner ids, the default one first.
    pub fn ids(&self) -> Vec<String> {
        self.runners.iter().map(|r| r.id().to_owned()).collect()
    }

    /// The runners with what their CLIs say about themselves, the default
    /// first: only the mock in dry run. Asked at most once a minute; a
    /// runner whose probe fails keeps its last models and says why.
    pub async fn catalog(&self) -> Vec<RunnerInfo> {
        let mut cache = self.catalog.lock().await;
        if cache.at.is_some_and(|at| at.elapsed() < CATALOG_TTL) {
            return cache.list.clone();
        }
        let runners = match self.dry_run {
            true => vec![Arc::clone(&self.mock)],
            false => self.runners.clone(),
        };
        // Every CLI is asked at once: a slow one does not hold up the others.
        let probes: Vec<_> = runners
            .iter()
            .map(|runner| tokio::spawn(runner.discover()))
            .collect();
        let mut list = Vec::with_capacity(runners.len());
        for (index, (runner, probe)) in runners.iter().zip(probes).enumerate() {
            let found = probe.await.unwrap_or_else(|_| Discovery {
                signed_in: None,
                models: Err("the probe failed".to_owned()),
            });
            let previous = cache.list.iter().find(|info| info.id == runner.id());
            list.push(runner_info(runner.id(), index == 0, found, previous));
        }
        cache.list = list.clone();
        cache.at = Some(Instant::now());
        list
    }

    /// The runners whose CLI may be asked for the plan's limits: every one but
    /// the mock, which has no plan to show outside dry run. In dry run only the
    /// mock, so the status bar has its ring and no real CLI runs.
    pub fn limit_runners(&self) -> Vec<Arc<dyn Runner>> {
        if self.dry_run {
            return vec![Arc::clone(&self.mock)];
        }
        let mut runners = self.runners.clone();
        runners.retain(|runner| !Arc::ptr_eq(runner, &self.mock));
        runners
    }

    /// The runner for `id`, or the default runner when `id` is absent.
    /// `None` when the id is unknown. In dry run every id is the mock runner.
    pub fn resolve(&self, id: Option<&str>) -> Option<Arc<dyn Runner>> {
        if self.dry_run {
            return Some(Arc::clone(&self.mock));
        }
        match id {
            Some(id) => self.runners.iter().find(|r| r.id() == id).cloned(),
            None => self.runners.first().cloned(),
        }
    }
}

/// A runner as listed, from what its CLI just said and the last listing.
fn runner_info(
    id: &str,
    default: bool,
    found: Discovery,
    previous: Option<&RunnerInfo>,
) -> RunnerInfo {
    let signed_in = found.signed_in.or(previous.and_then(|p| p.signed_in));
    match found.models {
        Ok(models) => RunnerInfo {
            id: id.to_owned(),
            default,
            signed_in,
            models,
            checked_at: Some(now_ms()),
            problem: None,
        },
        Err(problem) => RunnerInfo {
            id: id.to_owned(),
            default,
            signed_in,
            models: previous.map(|p| p.models.clone()).unwrap_or_default(),
            checked_at: previous.and_then(|p| p.checked_at),
            problem: Some(clipped(&problem)),
        },
    }
}

/// A probe's complaint is a line, whatever the CLI wrote.
fn clipped(text: &str) -> String {
    const LIMIT: usize = 200;
    let text = text.trim();
    match text.char_indices().nth(LIMIT) {
        Some((cut, _)) => format!("{}…", &text[..cut]),
        None => text.to_owned(),
    }
}

fn now_ms() -> i64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map_or(0, |d| i64::try_from(d.as_millis()).unwrap_or(i64::MAX))
}

/// Whether a probed CLI can be used; a version other than the recorded one
/// only warns.
fn available(cli: &str, version: Option<String>, tested: &str) -> bool {
    match version {
        Some(version) => {
            if version != tested {
                tracing::warn!(%version, tested, cli, "not the version the runner was tested with");
            }
            true
        }
        None => {
            tracing::info!(cli, "not available");
            false
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::claude::CLAUDE_RUNNER_ID;
    use crate::codex::CODEX_RUNNER_ID;
    use crate::mock::MOCK_RUNNER_ID;
    use crate::runner::{AgentHandle, RunnerError, StartParams};
    #[cfg(unix)]
    use crate::testing::FakeCli;

    struct Other;

    impl Runner for Other {
        fn id(&self) -> &str {
            "other"
        }

        fn start(&self, _params: StartParams) -> Result<AgentHandle, RunnerError> {
            Err(RunnerError::Start("not a real runner".into()))
        }
    }

    /// Lists one model on its first probe and fails every later one.
    struct Flaky {
        calls: Arc<std::sync::atomic::AtomicUsize>,
    }

    impl Runner for Flaky {
        fn id(&self) -> &str {
            "flaky"
        }

        fn discover(&self) -> crate::runner::DiscoveryFuture {
            let call = self.calls.fetch_add(1, std::sync::atomic::Ordering::SeqCst);
            Box::pin(async move {
                Discovery {
                    signed_in: (call == 0).then_some(true),
                    models: match call {
                        0 => Ok(vec![calin_proto::ModelInfo {
                            id: "m".into(),
                            label: "M".into(),
                            description: String::new(),
                            default: false,
                            output_price: None,
                        }]),
                        _ => Err("down".into()),
                    },
                }
            })
        }

        fn start(&self, _params: StartParams) -> Result<AgentHandle, RunnerError> {
            Err(RunnerError::Start("not a real runner".into()))
        }
    }

    #[tokio::test]
    async fn the_catalog_lists_the_mock_and_its_models() {
        let registry = RunnerRegistry::new(RegistryConfig::default());
        let list = registry.catalog().await;
        assert_eq!(list.len(), 1);
        let mock = &list[0];
        assert_eq!(
            (mock.id.as_str(), mock.default, mock.signed_in),
            ("mock", true, Some(true))
        );
        let models: Vec<(&str, bool)> = mock
            .models
            .iter()
            .map(|m| (m.id.as_str(), m.default))
            .collect();
        assert_eq!(models, [("mock-1", true), ("mock-2", false)]);
        assert!(mock.checked_at.is_some() && mock.problem.is_none());
    }

    #[tokio::test(start_paused = true)]
    async fn a_failed_probe_keeps_the_last_models_and_the_cache_holds_a_minute() {
        let calls = Arc::new(std::sync::atomic::AtomicUsize::new(0));
        let mut registry = RunnerRegistry::new(RegistryConfig::default());
        registry.register(Arc::new(Flaky {
            calls: Arc::clone(&calls),
        }));
        let first = registry.catalog().await;
        assert_eq!(first[1].models[0].id, "m");
        assert_eq!(registry.catalog().await, first, "cached");
        assert_eq!(calls.load(std::sync::atomic::Ordering::SeqCst), 1);

        tokio::time::advance(CATALOG_TTL).await;
        let second = registry.catalog().await;
        assert_eq!(calls.load(std::sync::atomic::Ordering::SeqCst), 2);
        let flaky = &second[1];
        assert_eq!(flaky.models, first[1].models);
        assert_eq!(flaky.checked_at, first[1].checked_at);
        assert_eq!(flaky.signed_in, Some(true));
        assert_eq!(flaky.problem.as_deref(), Some("down"));
        assert!(!flaky.default);
    }

    #[tokio::test]
    async fn dry_run_lists_only_the_mock() {
        let mut registry = RunnerRegistry::new(RegistryConfig {
            dry_run: true,
            ..RegistryConfig::default()
        });
        registry.register(Arc::new(Other));
        let ids: Vec<String> = registry.catalog().await.into_iter().map(|r| r.id).collect();
        assert_eq!(ids, ["mock"]);
    }

    #[test]
    fn the_mock_is_asked_for_limits_in_dry_run_only_and_then_nothing_else_is() {
        let ids = |registry: &RunnerRegistry| -> Vec<String> {
            let runners = registry.limit_runners();
            runners.iter().map(|r| r.id().to_owned()).collect()
        };
        let mut live = RunnerRegistry::new(RegistryConfig::default());
        live.register(Arc::new(Other));
        assert_eq!(ids(&live), ["other"]);
        let mut dry = RunnerRegistry::new(RegistryConfig {
            dry_run: true,
            ..RegistryConfig::default()
        });
        dry.register(Arc::new(Other));
        assert_eq!(ids(&dry), ["mock"]);
    }

    #[test]
    fn mock_is_the_default_and_unknown_ids_do_not_resolve() {
        let registry = RunnerRegistry::new(RegistryConfig::default());
        assert!(!registry.dry_run());
        assert_eq!(registry.ids(), [MOCK_RUNNER_ID]);
        assert_eq!(registry.resolve(None).unwrap().id(), MOCK_RUNNER_ID);
        assert_eq!(registry.resolve(Some("mock")).unwrap().id(), MOCK_RUNNER_ID);
        assert!(registry.resolve(Some("claude")).is_none());
    }

    #[test]
    fn registered_runners_resolve_by_id() {
        let mut registry = RunnerRegistry::new(RegistryConfig::default());
        registry.register(Arc::new(Other));
        registry.register(Arc::new(Other));
        assert_eq!(registry.ids(), [MOCK_RUNNER_ID, "other"]);
        assert_eq!(registry.resolve(Some("other")).unwrap().id(), "other");
    }

    #[test]
    fn dry_run_resolves_every_id_to_the_mock_runner() {
        let mut registry = RunnerRegistry::new(RegistryConfig {
            dry_run: true,
            ..RegistryConfig::default()
        });
        registry.register(Arc::new(Other));
        for id in [None, Some("mock"), Some("other"), Some("claude")] {
            assert_eq!(registry.resolve(id).unwrap().id(), MOCK_RUNNER_ID);
        }
    }

    #[cfg(unix)]
    #[test]
    fn an_available_claude_becomes_the_default() {
        let fake = FakeCli::new(&[]);
        let registry = RunnerRegistry::new(RegistryConfig {
            claude: Some(fake.config()),
            ..RegistryConfig::default()
        });
        assert_eq!(registry.ids(), [CLAUDE_RUNNER_ID, MOCK_RUNNER_ID]);
        assert_eq!(registry.resolve(None).unwrap().id(), CLAUDE_RUNNER_ID);
        assert_eq!(
            registry.resolve(Some("claude")).unwrap().id(),
            CLAUDE_RUNNER_ID
        );
        assert_eq!(registry.resolve(Some("mock")).unwrap().id(), MOCK_RUNNER_ID);
        assert!(registry.resolve(Some("acp")).is_none());
    }

    #[cfg(unix)]
    #[test]
    fn available_clis_come_first_claude_then_codex() {
        let claude = FakeCli::new(&[]);
        let codex = FakeCli::codex(&[]);
        let registry = RunnerRegistry::new(RegistryConfig {
            claude: Some(claude.config()),
            codex: Some(codex.codex_config()),
            ..RegistryConfig::default()
        });
        assert_eq!(
            registry.ids(),
            [CLAUDE_RUNNER_ID, CODEX_RUNNER_ID, MOCK_RUNNER_ID]
        );

        let registry = RunnerRegistry::new(RegistryConfig {
            codex: Some(codex.codex_config()),
            ..RegistryConfig::default()
        });
        assert_eq!(registry.ids(), [CODEX_RUNNER_ID, MOCK_RUNNER_ID]);
        assert_eq!(registry.resolve(None).unwrap().id(), CODEX_RUNNER_ID);
    }

    #[test]
    fn a_missing_claude_leaves_the_mock_as_the_default() {
        let registry = RunnerRegistry::new(RegistryConfig {
            claude: Some(ClaudeConfig {
                bin: Some("/nonexistent/calin/claude".into()),
                ..ClaudeConfig::default()
            }),
            ..RegistryConfig::default()
        });
        assert_eq!(registry.ids(), [MOCK_RUNNER_ID]);
        assert_eq!(registry.resolve(None).unwrap().id(), MOCK_RUNNER_ID);
        assert!(registry.resolve(Some("claude")).is_none());
    }

    #[cfg(unix)]
    #[test]
    fn dry_run_does_not_even_look_for_claude() {
        let fake = FakeCli::new(&[]);
        let registry = RunnerRegistry::new(RegistryConfig {
            dry_run: true,
            claude: Some(fake.config()),
            ..RegistryConfig::default()
        });
        assert_eq!(registry.ids(), [MOCK_RUNNER_ID]);
        for id in [None, Some("mock"), Some("claude")] {
            assert_eq!(registry.resolve(id).unwrap().id(), MOCK_RUNNER_ID);
        }
    }

    #[test]
    fn config_is_read_from_environment_values() {
        assert_eq!(
            RegistryConfig::from_values(None, None, None),
            RegistryConfig::default()
        );
        let config = RegistryConfig::from_values(Some("1"), Some("0"), Some("2000"));
        assert!(config.dry_run);
        assert_eq!(config.mock.delay, Duration::ZERO);
        assert_eq!(config.mock.limit_reset, Some(Duration::from_secs(2)));
        let config = RegistryConfig::from_values(Some("true"), Some("soon"), Some("later"));
        assert!(!config.dry_run);
        assert_eq!(config.mock.delay, MockConfig::default().delay);
        assert_eq!(config.mock.limit_reset, None);
    }
}
