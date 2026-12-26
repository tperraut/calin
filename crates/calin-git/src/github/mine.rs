//! The viewer's own issues and pull requests, of every repo in one call each. The issues are a
//! GraphQL search, with the project fields in the
//! same query: one call where one `gh issue list` and one fields call per repo took 2 × N
//! (GitHub work spec, section 4). The caller keeps the answers that belong to its repos.

use calin_proto::{Issue, IssueState, IssueStateReason};
use serde::Deserialize;

use super::issues::{RawAuthor, RawLabel, logins, timestamp};
use super::projects::{
    Access, ProjectFields, ProjectRef, RawIssueFieldValues, RawProjectItems, project_items,
};
use super::{GitHub, parse, parse_work_url};
use crate::error::Result;

/// The most issues one search returns; more than that is [`Mine::complete`] = false.
pub const MINE_LIMIT: usize = 100;

/// Labels and assignees an issue shows; a rare issue with more shows the first of them.
const SMALL_LISTS: &str = "labels(first:20){nodes{name}} assignees(first:20){nodes{login}}";

/// One search for the issues; the project fields part is added when a project is asked for.
fn mine_query(project: bool) -> String {
    let fields = if project { project_items!() } else { "" };
    format!(
        "query($q:String!){{search(query:$q,type:ISSUE,first:{MINE_LIMIT}){{pageInfo{{hasNextPage}} \
         nodes{{... on Issue{{number title state stateReason url createdAt updatedAt \
         author{{login}} {SMALL_LISTS} repository{{nameWithOwner}} {fields}}}}}}}}}"
    )
}

/// The viewer's newest pull requests, read from their account and not from a search: GitHub's
/// search index does not have a pull request that was just created yet.
const MY_PULLS_QUERY: &str = "query MyPulls{viewer{pullRequests(first:100,\
     orderBy:{field:CREATED_AT,direction:DESC}){nodes{title url createdAt headRefName \
     isCrossRepository}}}}";

/// A pull request the viewer created.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct MyPullRequest {
    /// `owner/name`, lowercase.
    pub repository: String,
    pub number: u32,
    pub url: String,
    pub title: String,
    /// The head branch, in the repository or, with `from_fork`, in a fork of it.
    pub branch: String,
    pub from_fork: bool,
    /// Unix milliseconds, of a whole second.
    pub created_at: i64,
}

/// An issue of the viewer, and the repository it is in.
#[derive(Clone, Debug, PartialEq)]
pub struct MineIssue {
    /// `owner/name`.
    pub repository: String,
    pub issue: Issue,
    /// The project fields, when the issue sits in the project asked for.
    pub fields: Option<ProjectFields>,
}

/// What the search found.
#[derive(Clone, Debug, PartialEq)]
pub struct Mine {
    pub issues: Vec<MineIssue>,
    /// False when GitHub has more than [`MINE_LIMIT`] issues: the caller asks repo by repo.
    pub complete: bool,
}

impl GitHub {
    /// The issues of `state` assigned to the signed-in user, in every repository, with their
    /// project fields when `project` is given. One call. A token without the project scope is
    /// a `Conflict` (see [`ProjectFields`]'s callers), which the caller retries without `project`.
    pub fn my_issues(&self, state: IssueState, project: Option<&ProjectRef>) -> Result<Mine> {
        let state = match state {
            IssueState::Open => "is:open",
            IssueState::Closed => "is:closed",
        };
        let search = format!("q=is:issue {state} assignee:@me archived:false sort:created-desc");
        let graphql = format!("query={}", mine_query(project.is_some()));
        let answer = self.project_call(
            Access::Read,
            &["api", "graphql", "-f", &graphql, "-f", &search],
        )?;
        let answer: RawAnswer = parse("api graphql", &answer)?;
        let search = answer.data.search;
        let issues = search
            .nodes
            .into_iter()
            .flatten()
            .filter_map(|node| node.into_mine(project))
            .collect::<Result<Vec<_>>>()?;
        Ok(Mine {
            issues,
            complete: !search.page_info.has_next_page,
        })
    }

    /// The 100 newest pull requests the signed-in user created, in every repository. One call.
    pub fn my_pull_requests(&self) -> Result<Vec<MyPullRequest>> {
        let what = "api graphql";
        let query = format!("query={MY_PULLS_QUERY}");
        let ran = self.run(None, &["api", "graphql", "-f", &query], None);
        // `gh` fails when GitHub hides one of them (an organization's sign-in): the rest counts.
        let partial = ran
            .as_ref()
            .ok()
            .and_then(|ran| serde_json::from_str::<RawMyAnswer>(&ran.stdout).ok());
        let answer = match partial {
            Some(answer) => answer,
            None => parse(what, &self.check_result(what, ran)?.stdout)?,
        };
        let nodes = answer.data.viewer.pull_requests.nodes;
        nodes
            .into_iter()
            .flatten()
            .filter_map(|raw| {
                let (_, repository, number) = parse_work_url(&raw.url)?;
                Some((repository.to_ascii_lowercase(), number, raw))
            })
            .map(|(repository, number, raw)| {
                Ok(MyPullRequest {
                    repository,
                    number,
                    created_at: timestamp(what, &raw.created_at)?,
                    url: raw.url,
                    title: raw.title,
                    branch: raw.head_ref_name,
                    from_fork: raw.is_cross_repository,
                })
            })
            .collect()
    }
}

#[derive(Deserialize)]
struct RawMyAnswer {
    data: RawMyData,
}

#[derive(Deserialize)]
struct RawMyData {
    viewer: RawViewer,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawViewer {
    pull_requests: Nodes<RawMyPull>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawMyPull {
    title: String,
    url: String,
    created_at: String,
    head_ref_name: String,
    is_cross_repository: bool,
}

#[derive(Deserialize)]
struct RawAnswer {
    data: RawData,
}

#[derive(Deserialize)]
struct RawData {
    search: RawSearch,
}

#[derive(Deserialize)]
struct RawSearch {
    #[serde(rename = "pageInfo")]
    page_info: RawPageInfo,
    nodes: Vec<Option<RawMineIssue>>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawPageInfo {
    has_next_page: bool,
}

/// A node that is not an issue is `{}`: every field is optional.
#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawMineIssue {
    number: Option<u32>,
    title: Option<String>,
    state: Option<String>,
    state_reason: Option<String>,
    url: Option<String>,
    created_at: Option<String>,
    updated_at: Option<String>,
    author: Option<RawAuthor>,
    labels: Option<Nodes<RawLabel>>,
    assignees: Option<Nodes<RawAuthor>>,
    repository: Option<RawRepository>,
    project_items: Option<RawProjectItems>,
    issue_field_values: Option<RawIssueFieldValues>,
}

#[derive(Deserialize)]
struct Nodes<T> {
    nodes: Vec<Option<T>>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawRepository {
    name_with_owner: String,
}

impl RawMineIssue {
    /// `None` for a node that is not an issue (no number, title, address or repository).
    fn into_mine(self, project: Option<&ProjectRef>) -> Option<Result<MineIssue>> {
        let (number, title, url) = (self.number?, self.title?, self.url?);
        let repository = self.repository?.name_with_owner;
        let updated_at = self.updated_at?;
        let state = match self.state.as_deref()? {
            "OPEN" => IssueState::Open,
            "CLOSED" => IssueState::Closed,
            _ => return None,
        };
        let fields = project.and_then(|project| {
            self.project_items?
                .nodes
                .into_iter()
                .flatten()
                .find(|item| item.project.is_in(project))
                .map(|item| item.into_fields(self.issue_field_values))
        });
        let issue = || -> Result<Issue> {
            Ok(Issue {
                number,
                title,
                state,
                state_reason: match self.state_reason.as_deref() {
                    Some("COMPLETED") => Some(IssueStateReason::Completed),
                    Some("NOT_PLANNED") => Some(IssueStateReason::NotPlanned),
                    _ => None,
                },
                labels: self
                    .labels
                    .map(|list| list.nodes.into_iter().flatten().map(|l| l.name).collect())
                    .unwrap_or_default(),
                author: self.author.map(|author| author.login),
                created_at: self
                    .created_at
                    .map(|at| timestamp("api graphql", &at))
                    .transpose()?,
                assignees: logins(
                    self.assignees
                        .map(|list| list.nodes.into_iter().flatten().collect()),
                ),
                updated_at: timestamp("api graphql", &updated_at)?,
                url,
            })
        };
        Some(issue().map(|issue| MineIssue {
            repository,
            issue,
            fields,
        }))
    }
}

#[cfg(test)]
mod tests;
