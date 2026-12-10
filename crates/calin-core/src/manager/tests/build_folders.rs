//! Archiving a task frees the build folders of its worktrees, and
//! unarchiving it runs the setup again (workspace spec, section 5, "Freeing
//! build folders").

use calin_proto::{CleanEnd, CleanOutcome};

use super::orchestration::{Tree, all_events, end_turn, head, input, repo_path, tree, until_label};
use super::*;

/// A root with a child, both settled, each with a worktree of `api`.
async fn settled_tree() -> (Tree, String, String) {
    let mut tree = tree().await;
    let manager = tree.manager.clone();
    let root = tree.root.id.clone();
    let (_, child) = tree.dispatch_with("Build it", "Build.", None).await;
    let root_before = head(&manager, &root).await;
    end_turn(&manager, &child).await;
    events_until(&manager, &child.id, 0, is_status(SessionStatus::Review)).await;
    until_label(&manager, &root, root_before, "message_received:report").await;
    emit(&tree.root.io, RunnerOutput::TurnEnded).await;
    input(&mut tree.root).await;
    let before = head(&manager, &root).await;
    emit(&tree.root.io, RunnerOutput::TurnEnded).await;
    events_until(&manager, &root, before, is_status(SessionStatus::Review)).await;
    (tree, root, child.id)
}

/// What a build and an install leave in a worktree, beside a secret and work of the user's.
fn built(worktree: &Path) {
    write_file(worktree, ".gitignore", "target/\nnode_modules/\n.env\n");
    write_file(
        worktree,
        "target/CACHEDIR.TAG",
        "Signature: 8a477f597d28d172789f06886806bc55\n",
    );
    write_file(worktree, "target/debug/app", "binary");
    write_file(worktree, "node_modules/left-pad/index.js", "x");
    write_file(worktree, ".env", "TOKEN=1\n");
    write_file(worktree, "notes/todo.md", "not ignored\n");
}

/// The home repo declares `api` with a setup command that leaves a mark.
async fn declare_setup(manager: &SessionManager, parent: &Path) {
    declare(manager, parent, "{ setup: \"echo again > setup.txt\" }").await;
    let repos = manager.list_repos().await;
    let api = repos.iter().find(|repo| repo.name == "api").unwrap();
    assert!(api.setup.is_some(), "{api:?}");
}

/// The home repo declares `api` as `entry` says.
async fn declare(manager: &SessionManager, parent: &Path, entry: &str) {
    let home = git_repo(parent, "home");
    let yaml = format!("repos:\n  api: {entry}\n");
    write_file(&home, ".calin/repos.yaml", &yaml);
    let settings = Settings {
        home_repo: Some(home.to_str().unwrap().to_owned()),
        ..Settings::default()
    };
    manager.update_settings(settings).await.unwrap();
}

/// The `clean` outcome of each `build_folders_freed` event of `root`, by worktree session.
async fn cleans(manager: &SessionManager, root: &str) -> Vec<(String, Option<CleanOutcome>)> {
    all_events(manager, root)
        .await
        .into_iter()
        .filter_map(|event| match event.body {
            EventBody::BuildFoldersFreed {
                worktree_session_id,
                clean,
                ..
            } => Some((worktree_session_id, clean)),
            _ => None,
        })
        .collect()
}

#[tokio::test]
async fn archiving_runs_the_clean_command_first_and_reports_tracked_files_it_changed() {
    let (tree, root, child) = settled_tree().await;
    let manager = tree.manager.clone();
    let worktrees = [
        repo_path(&manager, &root, "api").await,
        repo_path(&manager, &child, "api").await,
    ];
    for worktree in &worktrees {
        built(worktree);
        assert!(worktree.join("README.md").exists());
    }
    let parent = TempDir::new().unwrap();
    declare(
        &manager,
        parent.path(),
        "{ clean: \"echo cleaned > cleaned.txt && rm README.md\" }",
    )
    .await;

    let before = head(&manager, &root).await;
    manager.set_archived(&root, true).await.unwrap();
    let first = until_label(
        &manager,
        &root,
        before,
        "build_folders_freed:node_modules,target",
    )
    .await;
    until_label(
        &manager,
        &root,
        first.last().unwrap().seq,
        "build_folders_freed:node_modules,target",
    )
    .await;

    let cleaned = cleans(&manager, &root).await;
    let sessions: Vec<&str> = cleaned.iter().map(|(id, _)| id.as_str()).collect();
    assert_eq!(sessions, [root.as_str(), child.as_str()]);
    for (_, clean) in &cleaned {
        let clean = clean.as_ref().expect("the clean ran");
        assert_eq!(clean.command, "echo cleaned > cleaned.txt && rm README.md");
        assert_eq!(clean.end, CleanEnd::Succeeded);
        assert_eq!(clean.changed_tracked, ["README.md"]);
    }
    for worktree in &worktrees {
        // Ran in the worktree, and nothing it deleted was put back.
        assert!(worktree.join("cleaned.txt").exists());
        assert!(!worktree.join("README.md").exists());
        assert!(!worktree.join("target").exists());
        assert!(worktree.join(".env").exists());
    }
}

#[tokio::test]
async fn a_failing_clean_is_recorded_and_the_folders_are_freed_anyway() {
    let (tree, root, _child) = settled_tree().await;
    let manager = tree.manager.clone();
    let worktree = repo_path(&manager, &root, "api").await;
    built(&worktree);
    let parent = TempDir::new().unwrap();
    declare(
        &manager,
        parent.path(),
        "{ clean: \"echo no >&2; exit 3\" }",
    )
    .await;

    let before = head(&manager, &root).await;
    manager.set_archived(&root, true).await.unwrap();
    until_label(
        &manager,
        &root,
        before,
        "build_folders_freed:node_modules,target",
    )
    .await;
    // The child's worktree had nothing to free: the clean's failure is still said.
    until_label(&manager, &root, before, "build_folders_freed:").await;

    let cleaned = cleans(&manager, &root).await;
    assert_eq!(cleaned.len(), 2, "{cleaned:?}");
    for (_, clean) in &cleaned {
        let clean = clean.as_ref().unwrap();
        assert_eq!(clean.end, CleanEnd::Failed);
        assert_eq!(clean.detail.as_deref(), Some("exit status: 3"));
        assert!(clean.changed_tracked.is_empty());
    }
    assert!(!worktree.join("target").exists());
}

#[tokio::test]
async fn archiving_frees_the_build_folders_of_the_whole_tree_and_unarchiving_sets_them_up() {
    let (tree, root, child) = settled_tree().await;
    let manager = tree.manager.clone();
    let worktrees = [
        repo_path(&manager, &root, "api").await,
        repo_path(&manager, &child, "api").await,
    ];
    for worktree in &worktrees {
        built(worktree);
    }
    let parent = TempDir::new().unwrap();
    declare_setup(&manager, parent.path()).await;

    let before = head(&manager, &root).await;
    manager.set_archived(&root, true).await.unwrap();
    let first = until_label(
        &manager,
        &root,
        before,
        "build_folders_freed:node_modules,target",
    )
    .await;
    let after_first = first.last().unwrap().seq;
    until_label(
        &manager,
        &root,
        after_first,
        "build_folders_freed:node_modules,target",
    )
    .await;
    let freed: Vec<(String, u64)> = all_events(&manager, &root)
        .await
        .into_iter()
        .filter_map(|event| match event.body {
            EventBody::BuildFoldersFreed {
                worktree_session_id,
                bytes,
                ..
            } => Some((worktree_session_id, bytes)),
            _ => None,
        })
        .collect();
    let sessions: Vec<&str> = freed.iter().map(|(id, _)| id.as_str()).collect();
    assert_eq!(sessions, [root.as_str(), child.as_str()]);
    assert!(freed.iter().all(|(_, bytes)| *bytes > 0), "{freed:?}");
    for worktree in &worktrees {
        assert!(!worktree.join("target").exists(), "{}", worktree.display());
        assert!(!worktree.join("node_modules").exists());
        for stays in [".env", "notes/todo.md", ".gitignore", "README.md"] {
            assert!(worktree.join(stays).exists(), "{stays} should stay");
        }
    }

    let (root_head, child_head) = (head(&manager, &root).await, head(&manager, &child).await);
    manager.set_archived(&root, false).await.unwrap();
    for (id, after) in [(&root, root_head), (&child, child_head)] {
        events_until(&manager, id, after, |event| {
            matches!(event.body, EventBody::ItemCompleted { .. })
        })
        .await;
    }
    for worktree in &worktrees {
        let mark = std::fs::read_to_string(worktree.join("setup.txt")).unwrap();
        assert_eq!(mark, "again\n");
    }
}

#[tokio::test]
async fn a_task_with_a_terminal_open_or_not_archived_keeps_its_build_folders() {
    let (tree, root, child) = settled_tree().await;
    let manager = tree.manager.clone();
    let worktrees = [
        repo_path(&manager, &root, "api").await,
        repo_path(&manager, &child, "api").await,
    ];
    for worktree in &worktrees {
        built(worktree);
    }
    let parent = TempDir::new().unwrap();
    declare(&manager, parent.path(), "{ clean: \"touch cleaned.txt\" }").await;
    // Not archived: nothing is freed.
    manager.free_build_folders(&root).await.unwrap();
    // A terminal open in every session of the tree: a shell may be building there.
    manager.set_terminal_check(|_| true);
    manager.set_archived(&root, true).await.unwrap();
    manager.free_build_folders(&root).await.unwrap();
    for worktree in &worktrees {
        assert!(worktree.join("target/debug/app").exists());
        assert!(worktree.join("node_modules/left-pad/index.js").exists());
        assert!(!worktree.join("cleaned.txt").exists(), "the clean ran");
    }
    let freed = all_events(&manager, &root)
        .await
        .into_iter()
        .filter(|event| matches!(event.body, EventBody::BuildFoldersFreed { .. }))
        .count();
    assert_eq!(freed, 0);
}
