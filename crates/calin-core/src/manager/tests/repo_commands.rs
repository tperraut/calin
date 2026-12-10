//! A repo's setup, checks and clean commands, edited from Settings or
//! proposed by an agent and accepted by the user (workspace spec, section 6,
//! "Repo commands").

use calin_proto::{RepoCommandKey, RepoCommands};

use super::orchestration::{all_events, tree};
use super::*;

const YAML: &str = "\
repos:
  # The API.
  api:
    setup: \"echo first\"
";

/// Makes a home repo declaring `api` (the repo the tree's sessions work in) the home repo.
async fn declare_api(manager: &SessionManager, parent: &Path) -> PathBuf {
    let home = git_repo(parent, "home");
    write_file(&home, ".calin/repos.yaml", YAML);
    git(&home, &["add", "-A"]);
    git(&home, &["commit", "-q", "-m", "repos"]);
    let settings = Settings {
        home_repo: Some(home.to_str().unwrap().to_owned()),
        ..Settings::default()
    };
    manager.update_settings(settings).await.unwrap();
    home
}

fn api_of(repos: &[Repo]) -> &Repo {
    repos.iter().find(|repo| repo.name == "api").unwrap()
}

#[tokio::test]
async fn editing_writes_repos_yaml_keeping_its_comments_and_applies_at_once() {
    let tree = tree().await;
    let manager = tree.manager.clone();
    let parent = TempDir::new().unwrap();
    let home = declare_api(&manager, parent.path()).await;
    let api = api_of(&manager.list_repos().await).id.clone();

    let commands = RepoCommands {
        setup: Some("bun install".to_owned()),
        checks: vec!["bun test".to_owned(), " ".to_owned()],
        clean: Some("rm -rf node_modules".to_owned()),
    };
    let saved = manager.set_repo_commands(&api, commands).await.unwrap();

    let listed = api_of(&saved.repos);
    assert_eq!(listed.setup.as_deref(), Some("bun install"));
    assert_eq!(listed.checks, ["bun test"]);
    assert_eq!(listed.clean.as_deref(), Some("rm -rf node_modules"));
    assert!(saved.status.repos_file_uncommitted);
    let text = std::fs::read_to_string(home.join(".calin/repos.yaml")).unwrap();
    assert!(text.contains("  # The API.\n  api:\n"), "{text}");

    // Clearing a command removes its key.
    let cleared = RepoCommands {
        setup: Some("bun install".to_owned()),
        ..RepoCommands::default()
    };
    let saved = manager.set_repo_commands(&api, cleared).await.unwrap();
    assert_eq!(api_of(&saved.repos).clean, None);
    let text = std::fs::read_to_string(home.join(".calin/repos.yaml")).unwrap();
    assert!(!text.contains("clean"), "{text}");
}

#[tokio::test]
async fn a_repo_the_home_repo_does_not_declare_cannot_be_edited() {
    let tree = tree().await;
    let manager = tree.manager.clone();
    // No home repo: `api` is registered by hand only.
    let api = api_of(&manager.list_repos().await).id.clone();
    let edited = manager
        .set_repo_commands(&api, RepoCommands::default())
        .await;
    assert!(matches!(edited, Err(Error::Conflict(_))), "{edited:?}");
    let missing = manager
        .set_repo_commands("nope", RepoCommands::default())
        .await;
    assert!(matches!(missing, Err(Error::Missing(_))), "{missing:?}");
}

#[tokio::test]
async fn an_agent_proposes_and_only_the_user_accepts_or_rejects() {
    let tree = tree().await;
    let manager = tree.manager.clone();
    let parent = TempDir::new().unwrap();
    let home = declare_api(&manager, parent.path()).await;
    let agent = &tree.root.agent;
    let yaml_before = std::fs::read_to_string(home.join(".calin/repos.yaml")).unwrap();

    let clean = vec![(RepoCommandKey::Clean, vec!["rm -rf dist".to_owned()])];
    manager
        .agent_propose_repo_commands(agent, "api", clean, "the build writes dist/")
        .await
        .unwrap();
    // A newer proposal for the same repo and key replaces the older one.
    let edits = vec![
        (RepoCommandKey::Clean, vec!["rm -rf dist .cache".to_owned()]),
        (RepoCommandKey::Setup, vec!["make deps".to_owned()]),
    ];
    manager
        .agent_propose_repo_commands(agent, "api", edits, "the Makefile changed")
        .await
        .unwrap();

    // Proposing never writes the file.
    let yaml_after = std::fs::read_to_string(home.join(".calin/repos.yaml")).unwrap();
    assert_eq!(yaml_before, yaml_after);
    let proposals = manager.repo_proposals().await.unwrap();
    let mut keys: Vec<(RepoCommandKey, Vec<String>)> =
        proposals.iter().map(|p| (p.key, p.value.clone())).collect();
    keys.sort();
    assert_eq!(
        keys,
        [
            (RepoCommandKey::Setup, vec!["make deps".to_owned()]),
            (RepoCommandKey::Clean, vec!["rm -rf dist .cache".to_owned()]),
        ]
    );
    assert!(proposals.iter().all(|p| p.reason == "the Makefile changed"));
    assert!(proposals.iter().all(|p| p.session_id == tree.root.id));

    // The proposing session's transcript says so.
    let proposed = all_events(&manager, &tree.root.id)
        .await
        .into_iter()
        .filter(|event| matches!(event.body, EventBody::RepoCommandsProposed { .. }))
        .count();
    assert_eq!(proposed, 2);

    let clean = proposals
        .iter()
        .find(|p| p.key == RepoCommandKey::Clean)
        .unwrap();
    let setup = proposals
        .iter()
        .find(|p| p.key == RepoCommandKey::Setup)
        .unwrap();
    let saved = manager.accept_repo_proposal(&clean.id).await.unwrap();
    let api = api_of(&saved.repos);
    assert_eq!(api.clean.as_deref(), Some("rm -rf dist .cache"));
    // Only the accepted key changed.
    assert_eq!(api.setup.as_deref(), Some("echo first"));
    manager.reject_repo_proposal(&setup.id).await.unwrap();
    assert!(manager.repo_proposals().await.unwrap().is_empty());
    let again = manager.accept_repo_proposal(&clean.id).await;
    assert!(matches!(again, Err(Error::Missing(_))), "{again:?}");
}

#[tokio::test]
async fn a_proposal_is_refused_when_it_could_never_be_written() {
    let tree = tree().await;
    let manager = tree.manager.clone();
    let agent = &tree.root.agent;
    let edits = || vec![(RepoCommandKey::Clean, vec!["make clean".to_owned()])];
    // Not declared in a home repo.
    let refused = manager
        .agent_propose_repo_commands(agent, "api", edits(), "why")
        .await;
    assert!(matches!(refused, Err(Error::Conflict(_))), "{refused:?}");
    let parent = TempDir::new().unwrap();
    declare_api(&manager, parent.path()).await;
    let unknown = manager
        .agent_propose_repo_commands(agent, "nope", edits(), "why")
        .await;
    assert!(matches!(unknown, Err(Error::Missing(_))), "{unknown:?}");
    let two_lines = vec![(RepoCommandKey::Setup, vec!["a\nb".to_owned()])];
    let invalid = manager
        .agent_propose_repo_commands(agent, "api", two_lines, "why")
        .await;
    assert!(matches!(invalid, Err(Error::Invalid(_))), "{invalid:?}");
    let blank = manager
        .agent_propose_repo_commands(agent, "api", edits(), " ")
        .await;
    assert!(matches!(blank, Err(Error::Invalid(_))), "{blank:?}");
    assert!(manager.repo_proposals().await.unwrap().is_empty());
}
