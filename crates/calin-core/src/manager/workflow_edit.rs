//! Editing workflow files from the web app (workspace spec, section 4): the
//! engine checks every draft, the YAML is rendered and read here so the app
//! needs no YAML of its own, and a save writes into the home repo's working
//! tree, committing only that file when asked. Nothing is ever pushed.

use std::path::{Path, PathBuf};
use std::time::Duration;

use calin_proto::{
    SaveWorkflowRequest, SavedWorkflow, WorkflowCheck, WorkflowCheckRequest, WorkflowProblem,
    WorkflowSource,
};
use calin_workflow::Subject;
use serde_json::Value as Json;
use serde_yaml_ng::Value as Yaml;

use super::SessionManager;
use crate::error::{Error, Result};
use crate::repos::blocking;
use crate::workflows::WORKFLOWS_DIR;

/// The built-in workflow, which no file may replace.
const QUICK: &str = "quick";
/// The largest workflow text taken, as the loader's limit for a file.
const MAX_YAML_BYTES: usize = 1024 * 1024;
/// How many events aliases may replay while a draft is read.
const MAX_REPLAYED_EVENTS: usize = 10_000;
/// How long the commit of a saved workflow, hooks included, may take.
const COMMIT_LIMIT: Duration = Duration::from_secs(60);
/// The keys of a workflow file, in the order they are written.
const TOP_KEYS: [&str; 6] = [
    "version",
    "name",
    "description",
    "budget_usd",
    "nodes",
    "edges",
];
/// The keys every node starts with.
const NODE_KEYS: [&str; 2] = ["id", "type"];

/// True for an id a file of the home repo can be saved under.
pub(crate) fn is_workflow_id(id: &str) -> bool {
    let mut chars = id.chars();
    id.len() <= 64
        && id != QUICK
        && chars
            .next()
            .is_some_and(|c| c.is_ascii_lowercase() || c.is_ascii_digit())
        && chars.all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-' || c == '_')
}

/// A JSON value as YAML, the keys of a mapping in `order` first.
fn yaml_of(value: &Json, order: &[&str]) -> Yaml {
    match value {
        Json::Null => Yaml::Null,
        Json::Bool(b) => Yaml::Bool(*b),
        Json::Number(n) => serde_yaml_ng::to_value(n).unwrap_or(Yaml::Null),
        Json::String(s) => Yaml::String(s.clone()),
        Json::Array(items) => {
            Yaml::Sequence(items.iter().map(|item| yaml_of(item, order)).collect())
        }
        Json::Object(map) => mapping_of(map, order),
    }
}

/// The order of the keys inside the lists of mappings a workflow has.
fn inner_order(key: &str) -> &'static [&'static str] {
    match key {
        "nodes" => &NODE_KEYS,
        "branches" => &["id", "prompt", "repos"],
        "edges" => &["from", "to"],
        _ => &[],
    }
}

/// A JSON object as a YAML mapping: the keys in `order` first, the rest by name.
fn mapping_of(map: &serde_json::Map<String, Json>, order: &[&str]) -> Yaml {
    let mut keys: Vec<&String> = map.keys().collect();
    let rank = |key: &str| order.iter().position(|k| *k == key).unwrap_or(order.len());
    keys.sort_by_key(|key| (rank(key), key.as_str()));
    let mut out = serde_yaml_ng::Mapping::new();
    for key in keys {
        out.insert(
            Yaml::String(key.clone()),
            yaml_of(&map[key], inner_order(key)),
        );
    }
    Yaml::Mapping(out)
}

/// The YAML a draft is written as.
pub(crate) fn render(draft: &Json) -> Result<String> {
    if !draft.is_object() {
        return Err(Error::Invalid(
            "a workflow draft is a JSON object".to_owned(),
        ));
    }
    serde_yaml_ng::to_string(&yaml_of(draft, &TOP_KEYS))
        .map_err(|err| Error::Invalid(format!("the draft cannot be written as YAML: {err}")))
}

/// What the engine says about `yaml`, pointing at nodes and edges.
pub(crate) fn problems_of(id: &str, yaml: &str) -> Vec<WorkflowProblem> {
    match calin_workflow::parse(id, yaml) {
        Ok(_) => Vec::new(),
        Err(problems) => problems
            .iter()
            .map(|problem| WorkflowProblem {
                node_id: match &problem.subject {
                    Subject::Node { id } => Some(id.clone()),
                    _ => None,
                },
                edge_index: match &problem.subject {
                    Subject::Edge { index } => u32::try_from(*index).ok(),
                    _ => None,
                },
                line: problem.line,
                message: problem.message.clone(),
            })
            .collect(),
    }
}

/// True when `yaml` holds a comment. Text that does not scan says false: the
/// engine's problems already say what is wrong with it.
pub(crate) fn has_comments(yaml: &str) -> bool {
    granit_parser::Parser::new_from_str(yaml)
        .map_while(std::result::Result::ok)
        .any(|(event, _)| matches!(event, granit_parser::Event::Comment(..)))
}

/// Checks a draft or a YAML text, and gives back the other form.
pub(crate) fn check(request: WorkflowCheckRequest) -> Result<WorkflowCheck> {
    let (yaml, draft) = match (request.draft, request.yaml) {
        (Some(draft), _) => (render(&draft)?, Some(draft)),
        (None, Some(yaml)) => {
            within_limit(&yaml)?;
            // The loader's reader, which bounds what aliases expand to: a
            // small text must not grow into gigabytes here.
            let mut options = serde_saphyr::Options::default();
            // A workflow needs no aliases to speak of.
            options.alias_limits.max_total_replayed_events = MAX_REPLAYED_EVENTS;
            match serde_saphyr::from_str_with_options::<Json>(&yaml, options) {
                Ok(draft) => (yaml, Some(draft).filter(Json::is_object)),
                // Not YAML, or aliases past the budget: the engine is not asked
                // to read what this reader refused.
                Err(err) => {
                    let problem = WorkflowProblem {
                        node_id: None,
                        edge_index: None,
                        line: None,
                        message: format!("the YAML cannot be read: {err}"),
                    };
                    return Ok(WorkflowCheck {
                        has_comments: has_comments(&yaml),
                        yaml,
                        draft: None,
                        problems: vec![problem],
                    });
                }
            }
        }
        (None, None) => {
            return Err(Error::Invalid("send the YAML or the draft".to_owned()));
        }
    };
    let problems = problems_of("draft", &yaml);
    Ok(WorkflowCheck {
        has_comments: has_comments(&yaml),
        yaml,
        draft,
        problems,
    })
}

fn within_limit(yaml: &str) -> Result<()> {
    if yaml.len() > MAX_YAML_BYTES {
        return Err(Error::Invalid(format!(
            "a workflow is at most {} KB",
            MAX_YAML_BYTES / 1024
        )));
    }
    Ok(())
}

/// The file of workflow `id` in the home repo: the `.yml` one when only that
/// exists, the `.yaml` one otherwise. Relative to the home repo. Read and
/// written through `calin-git`, whose path rules keep it inside the repo and
/// never write through a link.
fn file_of(home: &Path, id: &str) -> String {
    let yml = format!("{WORKFLOWS_DIR}/{id}.yml");
    if home.join(&yml).is_file() {
        yml
    } else {
        format!("{WORKFLOWS_DIR}/{id}.yaml")
    }
}

/// The text of a workflow file, refused when it is not a small text file.
fn read_source(home: &Path, rel: &str) -> Result<String> {
    let max = u64::try_from(MAX_YAML_BYTES).unwrap_or(u64::MAX);
    let content = calin_git::read_file(home, rel, max)?;
    content.text.ok_or_else(|| {
        Error::Invalid(format!(
            "{rel} is not a text file of at most {} KB",
            MAX_YAML_BYTES / 1024
        ))
    })
}

/// Refuses a workflow the engine refuses, with each of its problems.
fn refuse_invalid(id: &str, yaml: &str) -> Result<()> {
    let problems = problems_of(id, yaml);
    if problems.is_empty() {
        return Ok(());
    }
    let lines: Vec<String> = problems.into_iter().map(|p| p.message).collect();
    Err(Error::Invalid(format!(
        "the workflow does not validate:\n{}",
        lines.join("\n")
    )))
}

/// Writes workflow `id` into the home repo's working tree, and with
/// `commit` commits that file alone.
fn write_workflow(home: &Path, id: &str, request: &SaveWorkflowRequest) -> Result<SavedWorkflow> {
    let rel = file_of(home, id);
    let created = std::fs::symlink_metadata(home.join(&rel)).is_err();
    // Replacing a file takes its hash; creating one takes none.
    let hash = if created {
        None
    } else {
        Some(calin_git::read_file(home, &rel, 0)?.hash)
    };
    calin_git::write_file(home, &rel, &request.yaml, hash.as_deref())?;
    let commit = if request.commit {
        commit_workflow(home, &rel, id, created)?
    } else {
        None
    };
    Ok(SavedWorkflow {
        id: id.to_owned(),
        path: rel,
        created,
        commit,
    })
}

/// Commits the workflow file alone, as `feat(workflows): add|update <id>`.
fn commit_workflow(home: &Path, rel: &str, id: &str, created: bool) -> Result<Option<String>> {
    let verb = if created { "add" } else { "update" };
    let message = format!("feat(workflows): {verb} {id}");
    Ok(
        match calin_git::commit_file(home, rel, &message, COMMIT_LIMIT)? {
            calin_git::CommitOutcome::Committed(id) => Some(id),
            calin_git::CommitOutcome::NothingToCommit => None,
        },
    )
}

fn checked_id(id: &str) -> Result<()> {
    if is_workflow_id(id) {
        Ok(())
    } else {
        Err(Error::Invalid(format!(
            "{id:?} cannot name a workflow file: use lowercase letters, digits, `-` and `_`, \
             not `quick`"
        )))
    }
}

impl SessionManager {
    /// What the engine says about a workflow being edited, with its other form.
    /// Off the async runtime: reading and checking a 1 MB text takes a while.
    pub async fn check_workflow(&self, request: WorkflowCheckRequest) -> Result<WorkflowCheck> {
        blocking(move || check(request)).await
    }

    async fn home_repo(&self) -> Result<PathBuf> {
        self.settings()
            .await
            .home_repo
            .map(PathBuf::from)
            .ok_or_else(|| {
                Error::Conflict(
                    "no home repo is set: workflows are files in the home repo, set one in \
                     Settings first"
                        .to_owned(),
                )
            })
    }

    /// The text of a workflow file of the home repo.
    pub async fn workflow_source(&self, id: &str) -> Result<WorkflowSource> {
        checked_id(id)?;
        let home = self.home_repo().await?;
        let id = id.to_owned();
        blocking(move || {
            let rel = file_of(&home, &id);
            let yaml = read_source(&home, &rel).map_err(|err| match err {
                Error::Missing(_) => Error::Missing(format!("no workflow file {rel}")),
                other => other,
            })?;
            Ok(WorkflowSource {
                id,
                path: rel,
                yaml,
            })
        })
        .await
    }

    /// Writes a workflow that the engine accepts into the home repo's working
    /// tree, and with `commit` commits that file only. Never pushes.
    pub async fn save_workflow(
        &self,
        id: &str,
        request: SaveWorkflowRequest,
    ) -> Result<SavedWorkflow> {
        checked_id(id)?;
        let home = self.home_repo().await?;
        within_limit(&request.yaml)?;
        refuse_invalid(id, &request.yaml)?;
        let owned = id.to_owned();
        let saved = blocking(move || write_workflow(&home, &owned, &request)).await?;
        let home_repo = self.settings().await.home_repo;
        self.inner.workflows.reload(home_repo.as_deref()).await;
        Ok(saved)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const VALID: &str = "version: 1
name: Try
nodes:
  - { id: start, type: start }
  - { id: work, type: agent, prompt: \"{{task}}\" }
  - { id: ok, type: end }
edges:
  - { from: start, to: work }
  - { from: work.done, to: ok }
";

    #[test]
    fn ids_are_file_names_and_never_quick() {
        assert!(is_workflow_id(&"x".repeat(64)), "64 characters is the most");
        for good in ["review", "a1", "fix-and-test", "x_y"] {
            assert!(is_workflow_id(good), "{good}");
        }
        for bad in [
            "",
            "quick",
            "../x",
            "A",
            "-x",
            "a/b",
            "a.yaml",
            &"x".repeat(65),
        ] {
            assert!(!is_workflow_id(bad), "{bad}");
        }
    }

    #[test]
    fn a_yaml_reads_as_a_draft_and_a_draft_renders_in_the_files_order() {
        let read = check(WorkflowCheckRequest {
            yaml: Some(VALID.to_owned()),
            draft: None,
        })
        .unwrap();
        assert!(read.problems.is_empty(), "{:?}", read.problems);
        let draft = read.draft.unwrap();
        assert_eq!(draft["nodes"][1]["prompt"], "{{task}}");
        let written = check(WorkflowCheckRequest {
            yaml: None,
            draft: Some(draft),
        })
        .unwrap();
        assert!(written.problems.is_empty(), "{:?}", written.problems);
        let yaml = written.yaml;
        let at = |key: &str| yaml.find(key).unwrap();
        assert!(
            at("version") < at("name") && at("name") < at("nodes") && at("nodes") < at("edges")
        );
        assert!(yaml.contains("- id: start\n"), "{yaml}");
        assert!(yaml.contains("from: work.done\n"), "{yaml}");
    }

    #[test]
    fn problems_point_at_the_node_they_are_about() {
        let broken = VALID.replace("prompt: \"{{task}}\"", "prompt: \"\"");
        let found = check(WorkflowCheckRequest {
            yaml: Some(broken),
            draft: None,
        })
        .unwrap();
        assert!(
            found
                .problems
                .iter()
                .any(|p| p.node_id.as_deref() == Some("work")),
            "{:?}",
            found.problems
        );
        let garbage = check(WorkflowCheckRequest {
            yaml: Some("name: [".to_owned()),
            draft: None,
        })
        .unwrap();
        assert!(garbage.draft.is_none() && !garbage.problems.is_empty());
        assert!(
            check(WorkflowCheckRequest {
                yaml: None,
                draft: None
            })
            .is_err()
        );
        assert!(render(&Json::String("x".to_owned())).is_err());
    }

    #[test]
    fn comments_are_told_and_a_hash_in_a_value_is_not_one() {
        assert!(!has_comments(VALID));
        assert!(has_comments(&format!("# why\n{VALID}")));
        assert!(has_comments(
            &VALID.replace("name: Try", "name: Try # short")
        ));
        // A `#` inside a block scalar or a quoted string is text, not a comment.
        let in_text = VALID.replace("prompt: \"{{task}}\"", "prompt: \"# Task {{task}}\"");
        assert!(!has_comments(&in_text));
        let block = "version: 1\nname: x\nnodes:\n  - id: a\n    type: agent\n    prompt: |\n      # Heading\n      text\n";
        assert!(!has_comments(block));
        assert!(!has_comments("name: ["));
        let answer = check(WorkflowCheckRequest {
            yaml: Some(format!("# kept?\n{VALID}")),
            draft: None,
        })
        .unwrap();
        assert!(answer.has_comments);
        let rendered = check(WorkflowCheckRequest {
            yaml: None,
            draft: answer.draft,
        })
        .unwrap();
        assert!(!rendered.has_comments && !rendered.yaml.contains('#'));
    }

    #[test]
    fn aliases_cannot_blow_a_small_text_up() {
        // One anchor of 2,000 items referenced 2,000 times: quadratic for a
        // reader without an alias budget.
        let items = vec!["x"; 2000].join(",");
        let refs = vec!["*a"; 2000].join(",");
        let bomb = format!("a: &a [{items}]\nb: [{refs}]\n");
        let started = std::time::Instant::now();
        let answer = check(WorkflowCheckRequest {
            yaml: Some(bomb),
            draft: None,
        })
        .unwrap();
        assert!(started.elapsed() < std::time::Duration::from_secs(5));
        assert!(!answer.problems.is_empty());
        let huge = "#".repeat(MAX_YAML_BYTES + 1);
        assert!(matches!(
            check(WorkflowCheckRequest {
                yaml: Some(huge),
                draft: None
            }),
            Err(Error::Invalid(_))
        ));
    }
}
