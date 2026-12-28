use std::collections::BTreeMap;
use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::Duration;

use calin_agents::{MockConfig, RegistryConfig, RunnerRegistry};
use calin_core::{AgentRef, Home, ManagerConfig, SessionManager, Store};
use calin_proto::{
    AttachRepoRequest, CreateSessionRequest, EventBody, PermissionDecision, RegisterRepoRequest,
    Repo,
};
use serde_json::json;

type Result<T> = std::result::Result<T, Box<dyn std::error::Error + Send + Sync>>;

const HELP: &str = r#"manager_sessions --home DIR < scripts.json
  Play scripted sessions on the mock runner in DIR, a new folder: never a
  server home. The script is an object of scenarios, each a list of steps
  ["verb", "session", ...]. Prints one line per scenario, with the ids of its
  sessions in order; their logs stay in DIR/sessions."#;

const PATIENCE: Duration = Duration::from_secs(30);

struct Player {
    home: PathBuf,
    manager: SessionManager,
    repo: Option<Repo>,
    /// The scenario's sessions, each with the last event a step has seen.
    sessions: Vec<(String, u64)>,
}

async fn manager_in(home: &Path) -> Result<SessionManager> {
    let registry = RunnerRegistry::new(RegistryConfig {
        dry_run: true,
        mock: MockConfig {
            delay: Duration::ZERO,
            ..MockConfig::default()
        },
        claude: None,
        codex: None,
    });
    let config = ManagerConfig {
        gh_bin: PathBuf::from("/nonexistent/calin/gh"),
        home_pull_poll: None,
        ..ManagerConfig::default()
    };
    let store = Store::open(Home::new(home)).await?;
    Ok(SessionManager::start_with(store, registry, config).await?)
}

fn git(dir: &Path, args: &[&str]) -> Result<()> {
    let status = Command::new("git").current_dir(dir).args(args).status()?;
    if !status.success() {
        return Err(format!("git {args:?} failed").into());
    }
    Ok(())
}

fn clone_in(home: &Path) -> Result<String> {
    let dir = home.join("clones/api");
    std::fs::create_dir_all(&dir)?;
    git(&dir, &["init", "-q", "-b", "main"])?;
    git(&dir, &["config", "user.name", "Calin Test"])?;
    git(&dir, &["config", "user.email", "test@calin.invalid"])?;
    std::fs::write(dir.join("README.md"), "# readme\n")?;
    git(&dir, &["add", "-A"])?;
    git(&dir, &["commit", "-q", "-m", "initial"])?;
    Ok(dir.to_str().ok_or("the folder is not UTF-8")?.to_owned())
}

impl Player {
    fn id(&self, session: &str) -> Result<String> {
        Ok(self.sessions[session.parse::<usize>()?].0.clone())
    }

    async fn agent(&self, session: &str) -> Result<AgentRef> {
        let session_id = self.id(session)?;
        let agent_id = self.manager.get(&session_id).await?.agents[0].id.clone();
        Ok(AgentRef {
            session_id,
            agent_id,
        })
    }

    async fn create(&mut self, mode: &str, prompt: &str) -> Result<()> {
        let repo = self.repo.as_ref().ok_or("no repo")?;
        let request: CreateSessionRequest = serde_json::from_value(json!({
            "prompt": prompt,
            "permission_mode": mode,
            "repos": [AttachRepoRequest { repo_id: repo.id.clone(), mode: None }],
        }))?;
        let id = self.manager.create_session(request).await?.session.id;
        self.sessions.push((id, 0));
        Ok(())
    }

    async fn until(&mut self, session: &str, reached: impl Fn(&EventBody) -> bool) -> Result<()> {
        let (id, seen) = &mut self.sessions[session.parse::<usize>()?];
        let mut events = self.manager.store().subscribe(id, *seen).await?;
        for event in events.backlog {
            *seen = event.seq;
            if reached(&event.body) {
                return Ok(());
            }
        }
        loop {
            let event = tokio::time::timeout(PATIENCE, events.live.recv())
                .await
                .map_err(|_| "it never happened")?
                .map_err(|_| "the events ended")?;
            *seen = event.seq;
            if reached(&event.body) {
                return Ok(());
            }
        }
    }

    async fn resolve(&self, session: &str, decision: PermissionDecision, why: &str) -> Result<()> {
        let id = self.id(session)?;
        let open = self.manager.store().open_permissions(Some(&id)).await?;
        let request = &open.first().ok_or("nothing is asked")?.request_id;
        let why = (!why.is_empty()).then(|| why.to_owned());
        self.manager
            .resolve_permission(&id, request, decision, why)
            .await?;
        Ok(())
    }

    async fn step(&mut self, step: &[&str]) -> Result<()> {
        match step {
            ["create", mode, prompt] => self.create(mode, prompt).await?,
            ["until", session, status] => {
                self.until(session, |body| {
                    matches!(body, EventBody::SessionStatus { status: now, .. } if json!(now) == *status)
                })
                .await?;
            }
            ["received", session] => {
                self.until(session, |body| {
                    matches!(body, EventBody::MessageReceived { .. })
                })
                .await?;
            }
            ["message", session, text] => {
                self.manager.send_message(&self.id(session)?, text).await?;
            }
            ["allow", session] => {
                self.resolve(session, PermissionDecision::Allow, "").await?;
            }
            ["deny", session, why] => {
                self.resolve(session, PermissionDecision::Deny, why).await?;
            }
            ["interrupt", session] => self.manager.interrupt(&self.id(session)?).await?,
            ["stop", session] => self.manager.stop(&self.id(session)?).await?,
            ["dispatch", session, title, brief] => {
                let agent = self.agent(session).await?;
                let child = self
                    .manager
                    .agent_dispatch(&agent, title, brief, None)
                    .await?;
                self.sessions.push((child.session.id, 0));
            }
            ["report", session, summary] => {
                let agent = self.agent(session).await?;
                self.manager.agent_report(&agent, summary).await?;
            }
            ["restart"] => {
                self.manager.shutdown().await;
                self.manager.store().close().await;
                self.manager = manager_in(&self.home).await?;
            }
            _ => return Err(format!("no such step: {step:?}").into()),
        }
        Ok(())
    }
}

#[tokio::main]
async fn main() -> Result<()> {
    let args: Vec<String> = std::env::args().skip(1).collect();
    let [flag, home] = args.as_slice() else {
        return Err(HELP.into());
    };
    if flag != "--home" || Path::new(home).exists() {
        return Err(HELP.into());
    }
    std::fs::create_dir_all(home)?;
    let home = std::fs::canonicalize(home)?;
    let scripts: BTreeMap<String, Vec<Vec<String>>> = serde_json::from_reader(std::io::stdin())?;
    let mut player = Player {
        manager: manager_in(&home).await?,
        repo: None,
        sessions: Vec::new(),
        home: home.clone(),
    };
    let clone = RegisterRepoRequest {
        path: clone_in(&home)?,
        name: None,
    };
    player.repo = Some(player.manager.register_repo(clone).await?);
    for (scenario, steps) in scripts {
        player.sessions.clear();
        for step in steps {
            let step: Vec<&str> = step.iter().map(String::as_str).collect();
            player
                .step(&step)
                .await
                .map_err(|err| format!("{scenario}: {step:?}: {err}"))?;
        }
        let ids: Vec<&String> = player.sessions.iter().map(|(id, _)| id).collect();
        writeln!(
            std::io::stdout(),
            "{}",
            json!({"scenario": scenario, "sessions": ids})
        )?;
    }
    player.manager.shutdown().await;
    player.manager.store().close().await;
    Ok(())
}
