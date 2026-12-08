//! One GitHub project (Projects v2), optional (GitHub work spec, section 5):
//! its items grouped by its status field, moving an item, adding an issue.
//! `gh project` needs the token's `project` scope to change a project and `read:project` to read
//! one; without it every call is [`Error::Conflict`] with [`MISSING_SCOPE`] in its words, which
//! the caller turns into the command the user runs. Calin never runs that command.
//!
//! The JSON shapes are those of `gh project … --format json` in gh 2.x; they
//! could not be observed on the owner's account, whose token lacks the scope.

use std::collections::HashMap;

use calin_proto::{
    ChoiceColor, IssueChoice, IssueSprint, IssueState, ProjectItem, ProjectStatus, WorkKind,
};
use serde::Deserialize;

use super::{GitHub, IssueQuery, parse};
use crate::error::{Error, Result};

/// What a refusal for want of the scope says, in Calin's words.
pub const MISSING_SCOPE: &str = "the GitHub token lacks the scope for GitHub projects";
/// The command that adds the scope to change a project, for the user to run.
pub const SCOPE_COMMAND: &str = "gh auth refresh -s project";
/// The command that adds the scope to read a project: all the issues list needs.
pub const READ_SCOPE_COMMAND: &str = "gh auth refresh -s read:project";
/// What a refusal for want of the scope says GitHub answered when a project does not exist or the
/// login cannot see it (a GraphQL `NOT_FOUND`).
pub const NOT_FOUND_WORDS: &str = "Could not resolve to";
/// How a refusal for want of a scope is worded: by `gh` itself (`gh project …`), and by the
/// GraphQL API (`gh api graphql`), which says it once per field asked.
const SCOPE_WORDS: [&str; 2] = [
    "missing required scopes",
    "has not been granted the required scopes",
];

/// What a project call needs of the token.
#[derive(Clone, Copy)]
pub(super) enum Access {
    Read,
    Write,
}

/// The command in `reason`, a refusal for want of the scope.
pub fn scope_command_in(reason: &str) -> Option<&'static str> {
    if !reason.contains(MISSING_SCOPE) {
        None
    } else if reason.contains(READ_SCOPE_COMMAND) {
        Some(READ_SCOPE_COMMAND)
    } else {
        Some(SCOPE_COMMAND)
    }
}
/// The most items one board lists.
const ITEM_LIMIT: &str = "--limit=200";
/// The field whose single-select options are the board's columns.
const STATUS_FIELD: &str = "Status";
/// The name of the field that is an issue's priority, as a project field and as an issue field.
const PRIORITY_FIELD: &str = "Priority";

/// What an issue says of the project fields: shared with the one search that lists the viewer's
/// own issues (`mine.rs`), which asks for them in the same query. It also asks for the issue's own
/// single-select fields (GitHub's organisation "issue fields"): a project's `Priority` field can
/// mirror one, with no options and no value of its own.
macro_rules! project_items {
    () => {
        "issueFieldValues(first:10){nodes{... on IssueFieldSingleSelectValue{name color optionId \
field{... on IssueFieldSingleSelect{name options{id name color}}}}}} \
projectItems(first:10){nodes{project{number owner{... on Organization{login} ... on User{login}} \
priorityField:field(name:\"Priority\"){... on ProjectV2SingleSelectField{options{id name color}}} \
statusField:field(name:\"Status\"){... on ProjectV2SingleSelectField{options{id name color}}}} \
sprint:fieldValueByName(name:\"Sprint\"){... on ProjectV2ItemFieldIterationValue{title startDate}} \
priority:fieldValueByName(name:\"Priority\"){... on ProjectV2ItemFieldSingleSelectValue{name optionId color}} \
status:fieldValueByName(name:\"Status\"){... on ProjectV2ItemFieldSingleSelectValue{name optionId color}}}}"
    };
}
pub(super) use project_items;

/// What one GraphQL search asks of a repository's issues: for each, the values of the
/// project fields the Work page shows and, once per item, the options of `Priority` and `Status`,
/// whose order is the choices' rank. Measured on the real project: 1.6 s where
/// `gh project item-list` takes 17 s and stops at 200 items.
const FIELDS_QUERY: &str = concat!(
    "query($q:String!){search(query:$q,type:ISSUE,first:100){nodes{... on Issue{number ",
    project_items!(),
    "}}}}"
);

/// Asks for the project's title, by an owner that is an organization or a user. One query per
/// kind, so that the kind that does not match cannot fail the other.
fn title_query(owner_kind: &str) -> String {
    format!(
        "query($login:String!,$number:Int!){{{owner_kind}(login:$login){{projectV2(number:$number){{title}}}}}}"
    )
}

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

/// What a project says of one issue. Each is absent for an issue the project does not hold and
/// for a field that is not set.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct ProjectFields {
    pub sprint: Option<IssueSprint>,
    pub priority: Option<IssueChoice>,
    pub status: Option<IssueChoice>,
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
        let read = Access::Read;
        let viewed =
            self.project_call(read, &["project", "view", &number, &owner, "--format=json"])?;
        let viewed: RawProject = parse("project view", &viewed)?;
        let fields = self.project_call(
            read,
            &["project", "field-list", &number, &owner, "--format=json"],
        )?;
        let fields: RawFields = parse("project field-list", &fields)?;
        let items = self.project_call(
            read,
            &[
                "project",
                "item-list",
                &number,
                &owner,
                ITEM_LIMIT,
                "--format=json",
            ],
        )?;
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

    /// The `Sprint` and `Priority` of the issues `query` lists in `repository` (`owner/name`),
    /// by issue number, for the issues that sit in `project`. One call, whatever the project's
    /// size. Like every project call, a token without the scope is a `Conflict`.
    pub fn project_fields(
        &self,
        project: &ProjectRef,
        repository: &str,
        query: &IssueQuery,
    ) -> Result<HashMap<u32, ProjectFields>> {
        let state = match query.state {
            IssueState::Open => "is:open",
            IssueState::Closed => "is:closed",
        };
        let mine = if query.assignee_me {
            " assignee:@me"
        } else {
            ""
        };
        let search = format!("q=repo:{repository} is:issue {state} sort:created-desc{mine}");
        let graphql = format!("query={FIELDS_QUERY}");
        let answer = self.project_call(
            Access::Read,
            &["api", "graphql", "-f", &graphql, "-f", &search],
        )?;
        let answer: RawFieldsAnswer = parse("api graphql", &answer)?;
        Ok(answer
            .data
            .search
            .nodes
            .into_iter()
            .flatten()
            .filter_map(|node| {
                let number = node.number?;
                let item = node
                    .project_items?
                    .nodes
                    .into_iter()
                    .flatten()
                    .find(|item| item.project.is_in(project))?;
                Some((number, item.into_fields(node.issue_field_values)))
            })
            .collect())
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
        self.project_call(Access::Write, &args).map(drop)
    }

    /// Adds the issue or pull request at `url` to the project.
    pub fn add_item(&self, project: &ProjectRef, url: &str) -> Result<()> {
        let (number, owner) = (
            project.number.to_string(),
            format!("--owner={}", project.owner),
        );
        let url = format!("--url={url}");
        self.project_call(
            Access::Write,
            &[
                "project",
                "item-add",
                &number,
                &owner,
                &url,
                "--format=json",
            ],
        )
        .map(drop)
    }

    /// The title of `project`, which proves that it exists and that the token reads it; one cheap
    /// call, not the board. `Conflict` with [`NOT_FOUND_WORDS`] in its words when GitHub knows no
    /// such project for this login, as for any other failure of a project call.
    pub fn project_title(&self, project: &ProjectRef) -> Result<String> {
        let number = format!("number={}", project.number);
        let login = format!("login={}", project.owner);
        let mut last = None;
        // The owner is an organization or a user: ask as each in turn.
        for kind in ["organization", "user"] {
            let query = format!("query={}", title_query(kind));
            let args = ["api", "graphql", "-f", &query, "-f", &login, "-F", &number];
            match self.project_call(Access::Read, &args) {
                Ok(answer) => {
                    let answer: RawTitleAnswer = parse("api graphql", &answer)?;
                    let title = answer
                        .data
                        .and_then(|data| data.owner)
                        .and_then(|owner| owner.project)
                        .map(|project| project.title);
                    if let Some(title) = title {
                        return Ok(title);
                    }
                }
                Err(Error::Conflict(reason)) if reason.contains(NOT_FOUND_WORDS) => {
                    last = Some(Error::Conflict(reason));
                }
                Err(err) => return Err(err),
            }
        }
        Err(last.unwrap_or_else(|| {
            Error::Conflict(format!(
                "{NOT_FOUND_WORDS} a project {}/{}",
                project.owner, project.number
            ))
        }))
    }

    /// Runs `gh project …` outside any repository. A refusal for want of the scope `access`
    /// needs becomes [`MISSING_SCOPE`]; a GraphQL `NOT_FOUND` is a `Conflict` that keeps gh's
    /// words, which carry [`NOT_FOUND_WORDS`].
    pub(super) fn project_call(&self, access: Access, args: &[&str]) -> Result<String> {
        let what = format!("project {}", args.get(1).copied().unwrap_or_default());
        match self.gh_anywhere(&what, args) {
            Err(Error::Git { stderr, .. }) if SCOPE_WORDS.iter().any(|w| stderr.contains(w)) => {
                let command = match access {
                    Access::Read => READ_SCOPE_COMMAND,
                    Access::Write => SCOPE_COMMAND,
                };
                Err(Error::Conflict(format!(
                    "{MISSING_SCOPE}: run `{command}` on the server's machine"
                )))
            }
            Err(Error::Git { stderr, .. }) if stderr.contains(NOT_FOUND_WORDS) => {
                Err(Error::Conflict(stderr))
            }
            other => other,
        }
    }
}

/// The answer to [`FIELDS_QUERY`]. A node that is not an issue is `{}`, a field that is not set
/// is `null` or `{}`: every field is optional.
#[derive(Deserialize)]
struct RawFieldsAnswer {
    data: RawFieldsData,
}

#[derive(Deserialize)]
struct RawFieldsData {
    search: RawSearch,
}

#[derive(Deserialize)]
struct RawSearch {
    nodes: Vec<Option<RawIssueFields>>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawIssueFields {
    number: Option<u32>,
    project_items: Option<RawProjectItems>,
    issue_field_values: Option<RawIssueFieldValues>,
}

/// The single-select fields an issue has itself. A value of another kind of field is `{}`.
#[derive(Deserialize)]
pub(super) struct RawIssueFieldValues {
    nodes: Vec<Option<RawIssueFieldValue>>,
}

#[derive(Deserialize)]
struct RawIssueFieldValue {
    #[serde(flatten)]
    value: RawChoice,
    field: Option<RawIssueField>,
}

#[derive(Deserialize)]
struct RawIssueField {
    name: Option<String>,
    #[serde(flatten)]
    options: RawFieldOptions,
}

impl RawIssueFieldValues {
    /// The issue's own `Priority`, as a value and the options it is ranked among.
    fn priority(self) -> Option<(RawChoice, RawFieldOptions)> {
        self.nodes.into_iter().flatten().find_map(|node| {
            let field = node
                .field
                .filter(|f| f.name.as_deref() == Some(PRIORITY_FIELD))?;
            Some((node.value, field.options))
        })
    }
}

#[derive(Deserialize)]
pub(super) struct RawProjectItems {
    pub(super) nodes: Vec<Option<RawProjectItem>>,
}

#[derive(Deserialize)]
pub(super) struct RawProjectItem {
    pub(super) project: RawItemProject,
    sprint: Option<RawSprint>,
    priority: Option<RawChoice>,
    status: Option<RawChoice>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub(super) struct RawItemProject {
    number: u32,
    owner: Option<RawOwner>,
    /// The options of the `Priority` field, in the project's order.
    priority_field: Option<RawFieldOptions>,
    /// The options of the `Status` field, in the board's order.
    status_field: Option<RawFieldOptions>,
}

#[derive(Deserialize)]
struct RawOwner {
    login: Option<String>,
}

#[derive(Deserialize)]
struct RawFieldOptions {
    #[serde(default)]
    options: Vec<RawOption>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawSprint {
    title: Option<String>,
    start_date: Option<String>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawChoice {
    name: Option<String>,
    option_id: Option<String>,
    /// GitHub's colour name of the value (`BLUE`); null when it has none.
    color: Option<String>,
}

/// The answer to [`title_query`]: whichever owner kind was asked, under `owner`.
#[derive(Deserialize)]
struct RawTitleAnswer {
    data: Option<RawTitleData>,
}

#[derive(Deserialize)]
struct RawTitleData {
    #[serde(alias = "organization", alias = "user")]
    owner: Option<RawTitleOwner>,
}

#[derive(Deserialize)]
struct RawTitleOwner {
    #[serde(rename = "projectV2")]
    project: Option<RawTitle>,
}

#[derive(Deserialize)]
struct RawTitle {
    title: String,
}

impl RawItemProject {
    /// Whether this is `project`; GitHub logins are not case sensitive.
    pub(super) fn is_in(&self, project: &ProjectRef) -> bool {
        self.number == project.number
            && self
                .owner
                .as_ref()
                .and_then(|owner| owner.login.as_deref())
                .is_some_and(|login| login.eq_ignore_ascii_case(&project.owner))
    }
}

impl RawProjectItem {
    /// `issue_fields`: the issue's own fields. Its `Priority` wins over the project's, whose
    /// field then has no options to rank by.
    pub(super) fn into_fields(self, issue_fields: Option<RawIssueFieldValues>) -> ProjectFields {
        let RawItemProject {
            priority_field,
            status_field,
            ..
        } = self.project;
        let own_priority = issue_fields
            .and_then(RawIssueFieldValues::priority)
            .and_then(|(value, options)| choice(Some(value), Some(options)));
        ProjectFields {
            status: choice(self.status, status_field),
            priority: own_priority.or_else(|| choice(self.priority, priority_field)),
            sprint: self.sprint.and_then(|sprint| {
                Some(IssueSprint {
                    title: sprint.title?,
                    start_date: sprint.start_date?,
                })
            }),
        }
    }
}

/// A single-select value with its rank: where its option sits among the field's `options`. No
/// name, no choice; no matching option (or no options), a choice without a rank.
fn choice(value: Option<RawChoice>, field: Option<RawFieldOptions>) -> Option<IssueChoice> {
    let value = value?;
    let name = value.name?;
    let option = field.as_ref().and_then(|field| {
        field
            .options
            .iter()
            .enumerate()
            .find(|(_, option)| Some(&option.id) == value.option_id.as_ref())
    });
    let rank = option.and_then(|(at, _)| u32::try_from(at).ok());
    // The value's own colour first, the option's when the value has none.
    let color = [
        value.color.as_deref(),
        option.and_then(|(_, option)| option.color.as_deref()),
    ]
    .into_iter()
    .flatten()
    .find_map(ChoiceColor::from_github);
    Some(IssueChoice { name, rank, color })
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
    color: Option<String>,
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
