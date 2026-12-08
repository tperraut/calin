//! Roles from the settings: the planner by default for a new session's
//! lead, a named one for a session or a child, each as defaults that what
//! the request names overrides.

use calin_proto::{Effort, Role};

use super::orchestration::play;
use super::*;

const TOOLS: &str = "http://127.0.0.1:4680/api/v1/mcp";

fn role(name: &str, runner: Option<&str>, model: Option<&str>, effort: Option<Effort>) -> Role {
    Role {
        name: name.to_owned(),
        runner: runner.map(str::to_owned),
        model: model.map(str::to_owned),
        effort,
        agent: None,
        instructions: format!("Act as the {name}."),
    }
}

async fn with_roles(manager: &SessionManager, roles: Vec<Role>) {
    let settings = Settings {
        roles: Some(roles),
        ..Settings::default()
    };
    manager.update_settings(settings).await.unwrap();
}

#[tokio::test]
async fn a_new_lead_is_the_planner_unless_the_request_names_a_role() {
    let mut f = fixture().await;
    let created = f
        .manager
        .create_session(request("go", Some("puppet")))
        .await
        .unwrap();
    assert_eq!(created.session.role.as_deref(), Some("planner"));
    let played = play(&mut f.starts).await;
    let prompt = played.params.system_prompt.unwrap_or_default();
    assert!(prompt.contains("## Your role: planner"), "{prompt}");
    emit(&played.io, RunnerOutput::TurnEnded).await;
    let detail = f.manager.get(&played.id).await.unwrap();
    assert_eq!(detail.agents[0].team_role.as_deref(), Some("planner"));
    assert_eq!(detail.agents[0].role, "lead");

    // A named role brings its runner, model and effort; the request's own win.
    let reviewer = role("reviewer", Some("puppet"), Some("big"), Some(Effort::Low));
    with_roles(&f.manager, vec![reviewer]).await;
    let mut wanted = request("look", None);
    wanted.role = Some("reviewer".to_owned());
    wanted.effort = Some(Effort::Xhigh);
    let created = f.manager.create_session(wanted).await.unwrap().session;
    assert_eq!(
        (created.runner.as_str(), created.model.as_deref()),
        ("puppet", Some("big"))
    );
    assert_eq!(created.effort, Some(Effort::Xhigh));
    assert_eq!(created.role.as_deref(), Some("reviewer"));
    let played = play(&mut f.starts).await;
    let prompt = played.params.system_prompt.unwrap_or_default();
    assert!(prompt.contains("Act as the reviewer."), "{prompt}");

    // Another runner than the role's: the role's model means nothing there.
    let mut wanted = request("look", Some("mock"));
    wanted.role = Some("reviewer".to_owned());
    let created = f.manager.create_session(wanted).await.unwrap().session;
    assert_eq!((created.runner.as_str(), created.model), ("mock", None));
    assert_eq!(created.effort, None);

    // No planner in the settings: no role. An unknown one is refused.
    let created = f.manager.create_session(request("go", None)).await.unwrap();
    assert_eq!(created.session.role, None);
    let mut wanted = request("go", None);
    wanted.role = Some("poet".to_owned());
    let refused = f.manager.create_session(wanted).await.unwrap_err();
    assert!(matches!(&refused, Error::Invalid(why) if why.contains("the roles are: reviewer")));
}

#[tokio::test]
async fn a_child_is_dispatched_in_a_role() {
    let Fixture {
        manager,
        mut starts,
        dir: _dir,
    } = fixture().await;
    manager.set_tool_endpoint(TOOLS);
    let coder = role("coder", None, None, Some(Effort::Medium));
    with_roles(&manager, vec![coder]).await;
    manager
        .create_session(request("start", Some("puppet")))
        .await
        .unwrap();
    let lead = play(&mut starts).await;
    let spec = ChildSpec {
        role: Some("coder".to_owned()),
        ..ChildSpec::default()
    };
    let dispatched = manager.agent_dispatch_on(&lead.agent, "Part A", "Do A.", None, spec);
    let child = within(dispatched).await.unwrap().session;
    assert_eq!(child.role.as_deref(), Some("coder"));
    assert_eq!(child.effort, Some(Effort::Medium));
    let played = play(&mut starts).await;
    assert_eq!(played.params.effort, Some(Effort::Medium));
    let prompt = played.params.system_prompt.unwrap_or_default();
    assert!(
        prompt.contains("## Your role: coder\n\nAct as the coder."),
        "{prompt}"
    );

    let spec = ChildSpec {
        role: Some("poet".to_owned()),
        ..ChildSpec::default()
    };
    let refused = manager.agent_dispatch_on(&lead.agent, "Part B", "Do B.", None, spec);
    let refused = within(refused).await.unwrap_err().to_string();
    assert!(refused.contains("no role is named poet"), "{refused}");
}

/// A manager whose Claude folder holds the agent `checker`, and whose runner
/// named `claude` is the puppet.
async fn claude_manager(dir: &TempDir, claude: &TempDir) -> (SessionManager, Starts) {
    std::fs::create_dir_all(claude.path().join("agents")).unwrap();
    std::fs::write(
        claude.path().join("agents/checker.md"),
        "---\nname: checker\ndescription: Checks.\n---\n",
    )
    .unwrap();
    let store = Store::open(Home::new(dir.path())).await.unwrap();
    let (registry, starts) = registry_of(false, "claude");
    let config = ManagerConfig {
        claude_dir: Some(claude.path().to_owned()),
        ..config()
    };
    let manager = SessionManager::start_with(store, registry, config)
        .await
        .unwrap();
    (manager, starts)
}

fn agent_role(name: &str, runner: Option<&str>, agent: &str) -> Role {
    Role {
        agent: Some(agent.to_owned()),
        ..role(name, runner, None, None)
    }
}

#[tokio::test]
async fn a_role_runs_a_session_as_its_claude_agent_only_on_claude() {
    let (dir, claude) = (TempDir::new().unwrap(), TempDir::new().unwrap());
    let (manager, mut starts) = claude_manager(&dir, &claude).await;
    manager.set_tool_endpoint(TOOLS);
    let roles = vec![
        agent_role("planner", Some("claude"), "checker"),
        agent_role("other", Some("broken"), "checker"),
        role("plain", Some("claude"), None, None),
    ];
    with_roles(&manager, roles).await;

    // The planner is the default role: its agent reaches the runner.
    manager.create_session(request("go", None)).await.unwrap();
    let played = play(&mut starts).await;
    assert_eq!(played.params.agent.as_deref(), Some("checker"));

    // A role without an agent changes nothing.
    let mut wanted = request("go", None);
    wanted.role = Some("plain".to_owned());
    manager.create_session(wanted).await.unwrap();
    assert_eq!(play(&mut starts).await.params.agent, None);

    // The agent goes only to Claude: any other runner never sees it, and the
    // session is not refused for it.
    let mut wanted = request("go", None);
    wanted.role = Some("other".to_owned());
    let created = manager.create_session(wanted).await.unwrap().session;
    assert_eq!(created.runner, "broken");
}

#[tokio::test]
async fn a_role_whose_agent_is_gone_is_refused_on_claude() {
    let (dir, claude) = (TempDir::new().unwrap(), TempDir::new().unwrap());
    let (manager, mut starts) = claude_manager(&dir, &claude).await;
    manager.set_tool_endpoint(TOOLS);
    with_roles(
        &manager,
        vec![
            agent_role("planner", Some("claude"), "ghost"),
            role("coder", Some("claude"), None, None),
        ],
    )
    .await;

    let refused = manager.create_session(request("go", None)).await;
    let refused = refused.unwrap_err();
    assert!(
        matches!(&refused, Error::Invalid(why) if why.contains("the role planner runs as the agent ghost")),
        "{refused}"
    );

    // The same goes for a child dispatched in that role.
    let mut wanted = request("go", None);
    wanted.role = Some("coder".to_owned());
    manager.create_session(wanted).await.unwrap();
    let lead = play(&mut starts).await;
    with_roles(&manager, vec![agent_role("coder", Some("claude"), "ghost")]).await;
    let spec = ChildSpec {
        role: Some("coder".to_owned()),
        ..ChildSpec::default()
    };
    let refused = manager.agent_dispatch_on(&lead.agent, "Part", "Do it.", None, spec);
    let refused = within(refused).await.unwrap_err().to_string();
    assert!(refused.contains("runs as the agent ghost"), "{refused}");
}

#[tokio::test]
async fn a_child_in_a_role_runs_as_the_roles_agent() {
    let (dir, claude) = (TempDir::new().unwrap(), TempDir::new().unwrap());
    let (manager, mut starts) = claude_manager(&dir, &claude).await;
    manager.set_tool_endpoint(TOOLS);
    with_roles(
        &manager,
        vec![agent_role("coder", Some("claude"), "checker")],
    )
    .await;
    manager
        .create_session(request("start", Some("claude")))
        .await
        .unwrap();
    let lead = play(&mut starts).await;
    assert_eq!(lead.params.agent, None);
    let spec = ChildSpec {
        role: Some("coder".to_owned()),
        ..ChildSpec::default()
    };
    let dispatched = manager.agent_dispatch_on(&lead.agent, "Part A", "Do A.", None, spec);
    within(dispatched).await.unwrap();
    assert_eq!(
        play(&mut starts).await.params.agent.as_deref(),
        Some("checker")
    );
}

#[tokio::test]
async fn a_child_runs_as_the_agent_dispatch_names_over_its_roles() {
    let (dir, claude) = (TempDir::new().unwrap(), TempDir::new().unwrap());
    let (manager, mut starts) = claude_manager(&dir, &claude).await;
    manager.set_tool_endpoint(TOOLS);
    // The role's agent is gone: naming another one is what lets it start.
    with_roles(&manager, vec![agent_role("coder", Some("claude"), "ghost")]).await;
    manager
        .create_session(request("start", Some("claude")))
        .await
        .unwrap();
    let lead = play(&mut starts).await;
    let named = |agent: &str, role: Option<&str>, runner: Option<&str>| ChildSpec {
        agent: Some(agent.to_owned()),
        role: role.map(str::to_owned),
        runner: runner.map(str::to_owned),
        ..ChildSpec::default()
    };

    // Without a role.
    let spec = named("checker", None, None);
    let dispatched = manager.agent_dispatch_on(&lead.agent, "Part A", "Do A.", None, spec);
    within(dispatched).await.unwrap();
    let played = play(&mut starts).await;
    assert_eq!(played.params.agent.as_deref(), Some("checker"));
    assert_eq!(
        played
            .params
            .system_prompt
            .map(|p| p.contains("## Your role")),
        Some(false)
    );

    // Over the role's agent, keeping the role's instructions.
    let spec = named("checker", Some("coder"), None);
    let dispatched = manager.agent_dispatch_on(&lead.agent, "Part B", "Do B.", None, spec);
    let child = within(dispatched).await.unwrap().session;
    assert_eq!(child.role.as_deref(), Some("coder"));
    let played = play(&mut starts).await;
    assert_eq!(played.params.agent.as_deref(), Some("checker"));
    let prompt = played.params.system_prompt.unwrap_or_default();
    assert!(prompt.contains("## Your role: coder"), "{prompt}");

    // An agent the catalog does not list is refused, with those it lists.
    let spec = named("ghost", None, None);
    let refused = manager.agent_dispatch_on(&lead.agent, "Part C", "Do C.", None, spec);
    let refused = within(refused).await.unwrap_err();
    assert!(
        matches!(&refused, Error::Invalid(why)
            if why.contains("there is no agent named ghost") && why.ends_with("the agents are: checker")),
        "{refused}"
    );

    // On another runner the agent means nothing and is not checked.
    let spec = named("ghost", None, Some("broken"));
    let dispatched = manager.agent_dispatch_on(&lead.agent, "Part D", "Do D.", None, spec);
    assert_eq!(within(dispatched).await.unwrap().session.runner, "broken");
}

#[tokio::test]
async fn the_settings_tools_reach_every_claude_agent_and_only_children_lose_the_advisor() {
    let (dir, claude) = (TempDir::new().unwrap(), TempDir::new().unwrap());
    let (manager, mut starts) = claude_manager(&dir, &claude).await;
    manager.set_tool_endpoint(TOOLS);
    let tools = vec!["Bash".to_owned(), "Skill".to_owned()];
    let settings = Settings {
        default_tools: [
            ("claude".to_owned(), tools.clone()),
            ("puppet".to_owned(), vec!["Read".to_owned()]),
        ]
        .into(),
        ..Settings::default()
    };
    manager.update_settings(settings).await.unwrap();

    // A top-level session: the tools, the advisor, and no file tools to speak of.
    manager
        .create_session(request("start", Some("claude")))
        .await
        .unwrap();
    let lead = play(&mut starts).await;
    assert_eq!(lead.params.tools.as_ref(), Some(&tools));
    assert!(!lead.params.child);
    let prompt = lead.params.system_prompt.clone().unwrap_or_default();
    assert!(
        prompt.contains("This session has no file tools"),
        "{prompt}"
    );

    // Its child: the same tools, without the advisor.
    let dispatched =
        manager.agent_dispatch_on(&lead.agent, "Part", "Do it.", None, ChildSpec::default());
    within(dispatched).await.unwrap();
    let child = play(&mut starts).await;
    assert_eq!(child.params.tools.as_ref(), Some(&tools));
    assert!(child.params.child);

    // Read and Edit both listed, or the CLI's whole default set: the file
    // tools sentence holds again. No shell either: nothing to touch files with.
    for (names, said) in [
        (
            &["Read", "Edit"][..],
            "file tools rather than with shell commands",
        ),
        (
            &["default"][..],
            "file tools rather than with shell commands",
        ),
        (&["Skill"][..], "you cannot read or edit files yourself"),
    ] {
        let list: Vec<String> = names.iter().map(|name| name.to_string()).collect();
        let settings = Settings {
            default_tools: [("claude".to_owned(), list.clone())].into(),
            ..Settings::default()
        };
        manager.update_settings(settings).await.unwrap();
        manager
            .create_session(request("again", Some("claude")))
            .await
            .unwrap();
        let params = play(&mut starts).await.params;
        assert_eq!(params.tools, Some(list));
        let prompt = params.system_prompt.unwrap_or_default();
        assert!(prompt.contains(said), "{names:?}: {prompt}");
    }
}

#[tokio::test]
async fn another_runner_gets_no_tool_list_whatever_the_settings_say() {
    let mut f = fixture().await;
    let settings = Settings {
        default_tools: [("puppet".to_owned(), vec!["Bash".to_owned()])].into(),
        ..Settings::default()
    };
    f.manager.update_settings(settings).await.unwrap();
    f.manager
        .create_session(request("go", Some("puppet")))
        .await
        .unwrap();
    let played = play(&mut f.starts).await;
    assert_eq!(played.params.tools, None);
    assert!(!played.params.child);
}
