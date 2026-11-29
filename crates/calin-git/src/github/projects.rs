//! One GitHub project (Projects v2), optional (GitHub work spec, section 5):
//! its items grouped by its status field, moving an item, adding an issue.
//! `gh project` needs the token's `project` scope; without it every call is
//! [`Error::Conflict`] with [`MISSING_SCOPE`] in its words, which the caller
//! turns into the command the user runs. Calin never runs that command.
//!
//! The JSON shapes are those of `gh project … --format json` in gh 2.x; they
//! could not be observed on the owner's account, whose token lacks the scope.

use calin_proto::{ProjectItem, ProjectStatus, WorkKind};
use serde::Deserialize;

use super::{GitHub, parse};
use crate::error::{Error, Result};

/// What a refusal for want of the scope says, in Calin's words.
pub const MISSING_SCOPE: &str = "the GitHub token lacks the `project` scope";
/// The command that adds it, for the user to run.
pub const SCOPE_COMMAND: &str = "gh auth refresh -s project";
/// The most items one board lists.
const ITEM_LIMIT: &str = "--limit=200";
/// The field whose single-select options are the board's columns.
const STATUS_FIELD: &str = "Status";

/// Names a project: its owner (a user or an organization) and number.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ProjectRef {
    pub owner: String,
    pub number: u32,
}

impl ProjectRef {
    /// `owner/number`, or a project URL (`…/users/<owner>/projects/<n>` or
    /// `…/orgs/<owner>/projects/<n>`). `None` for anything else.
    pub fn parse(text: &str) -> Option<Self> {
        let text = text.trim().trim_end_matches('/');
        let parts: Vec<&str> = text.split('/').collect();
        let (owner, number) = match parts.as_slice() {
            [owner, number] => (*owner, *number),
            [.., kind, owner, "projects", number] if matches!(*kind, "users" | "orgs") => {
                (*owner, *number)
            }
            _ => return None,
        };
        let valid_owner = !owner.is_empty()
            && !owner.starts_with('-')
            && owner.chars().all(|c| c.is_ascii_alphanumeric() || c == '-');
        let number = number.parse::<u32>().ok().filter(|n| *n > 0)?;
        valid_owner.then(|| Self {
            owner: owner.to_owned(),
            number,
        })
    }
}

/// A project as one read of it gives it.
#[derive(Clone, Debug, PartialEq)]
pub struct ProjectRead {
    pub id: String,
    pub title: String,
    pub url: String,
    pub status_field: Option<String>,
    pub statuses: Vec<ProjectStatus>,
    /// Without sessions and catalog repos: the caller adds them.
    pub items: Vec<ProjectItem>,
}

impl GitHub {
    /// The project, its status field and its items.
    pub fn project(&self, project: &ProjectRef) -> Result<ProjectRead> {
        let (number, owner) = (
            project.number.to_string(),
            format!("--owner={}", project.owner),
        );
        let viewed = self.project_call(&["project", "view", &number, &owner, "--format=json"])?;
        let viewed: RawProject = parse("project view", &viewed)?;
        let fields =
            self.project_call(&["project", "field-list", &number, &owner, "--format=json"])?;
        let fields: RawFields = parse("project field-list", &fields)?;
        let items = self.project_call(&[
            "project",
            "item-list",
            &number,
            &owner,
            ITEM_LIMIT,
            "--format=json",
        ])?;
        let items: RawItems = parse("project item-list", &items)?;
        let status = fields
            .fields
            .into_iter()
            .find(|field| field.name == STATUS_FIELD && !field.options.is_empty());
        let statuses: Vec<ProjectStatus> = status
            .as_ref()
            .map(|field| {
                field
                    .options
                    .iter()
                    .map(|option| ProjectStatus {
                        id: option.id.clone(),
                        name: option.name.clone(),
                    })
                    .collect()
            })
            .unwrap_or_default();
        let items = items
            .items
            .into_iter()
            .map(|raw| raw.into_item(&statuses))
            .collect();
        Ok(ProjectRead {
            id: viewed.id,
            title: viewed.title,
            url: viewed.url,
            status_field: status.map(|field| field.id),
            statuses,
            items,
        })
    }

    /// Sets an item's status to `option_id`.
    pub fn move_item(
        &self,
        project_id: &str,
        field_id: &str,
        item_id: &str,
        option_id: &str,
    ) -> Result<()> {
        let args = [
            "project".to_owned(),
            "item-edit".to_owned(),
            format!("--id={item_id}"),
            format!("--project-id={project_id}"),
            format!("--field-id={field_id}"),
            format!("--single-select-option-id={option_id}"),
        ];
        let args: Vec<&str> = args.iter().map(String::as_str).collect();
        self.project_call(&args).map(drop)
    }

    /// Adds the issue or pull request at `url` to the project.
    pub fn add_item(&self, project: &ProjectRef, url: &str) -> Result<()> {
        let (number, owner) = (
            project.number.to_string(),
            format!("--owner={}", project.owner),
        );
        let url = format!("--url={url}");
        self.project_call(&[
            "project",
            "item-add",
            &number,
            &owner,
            &url,
            "--format=json",
        ])
        .map(drop)
    }

    /// Runs `gh project …` outside any repository. A refusal for want of the
    /// `project` scope becomes [`MISSING_SCOPE`].
    fn project_call(&self, args: &[&str]) -> Result<String> {
        let what = format!("project {}", args.get(1).copied().unwrap_or_default());
        match self.gh_anywhere(&what, args) {
            Err(Error::Git { stderr, .. }) if stderr.contains("missing required scopes") => {
                Err(Error::Conflict(format!(
                    "{MISSING_SCOPE}: run `{SCOPE_COMMAND}` on the server's machine"
                )))
            }
            other => other,
        }
    }
}

#[derive(Deserialize)]
struct RawProject {
    id: String,
    #[serde(default)]
    title: String,
    #[serde(default)]
    url: String,
}

#[derive(Deserialize)]
struct RawFields {
    #[serde(default)]
    fields: Vec<RawField>,
}

#[derive(Deserialize)]
struct RawField {
    id: String,
    name: String,
    #[serde(default)]
    options: Vec<RawOption>,
}

#[derive(Deserialize)]
struct RawOption {
    id: String,
    name: String,
}

#[derive(Deserialize)]
struct RawItems {
    #[serde(default)]
    items: Vec<RawItem>,
}

#[derive(Deserialize)]
struct RawItem {
    id: String,
    #[serde(default)]
    title: String,
    /// The status option's name, when the item has one.
    #[serde(default)]
    status: Option<String>,
    #[serde(default)]
    content: Option<RawContent>,
}

#[derive(Deserialize)]
struct RawContent {
    #[serde(default, rename = "type")]
    kind: String,
    #[serde(default)]
    number: Option<u32>,
    /// `owner/name`.
    #[serde(default)]
    repository: Option<String>,
    #[serde(default)]
    url: Option<String>,
}

impl RawItem {
    fn into_item(self, statuses: &[ProjectStatus]) -> ProjectItem {
        let status_id = self.status.as_deref().and_then(|name| {
            statuses
                .iter()
                .find(|status| status.name == name)
                .map(|status| status.id.clone())
        });
        let content = self.content;
        let kind = content.as_ref().and_then(|c| match c.kind.as_str() {
            "Issue" => Some(WorkKind::Issue),
            "PullRequest" => Some(WorkKind::PullRequest),
            _ => None,
        });
        ProjectItem {
            id: self.id,
            title: self.title,
            status_id,
            kind,
            repository: content.as_ref().and_then(|c| c.repository.clone()),
            repo_id: None,
            number: content.as_ref().and_then(|c| c.number),
            url: content
                .and_then(|c| c.url)
                .filter(|url| url.starts_with("https://")),
            sessions: Vec::new(),
        }
    }
}

#[cfg(test)]
mod tests;
