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
