//! Issues and open pull requests, for starting work from them
//! (integrations spec, sections 2 and 3). Only a repository whose `origin`
//! is on GitHub is asked about; any other is refused before `gh` runs.

use std::path::Path;

use calin_proto::{Issue, IssueDetail, IssueState, IssueStateReason};
use serde::Deserialize;

use super::work::RawComment;
use super::{GitHub, parse, unexpected};
use crate::cmd::work_dir;
use crate::error::{Error, Result};
use crate::repo::remote_url;

/// The remote whose host decides whether a repository is on GitHub.
const REMOTE: &str = "origin";
/// What is asked of `gh` about an issue, in its `--json` vocabulary.
const ISSUE_FIELDS: &str =
    "number,title,state,stateReason,labels,author,assignees,createdAt,updatedAt,url,body";
/// And about one issue, with its conversation.
const ISSUE_DETAIL_FIELDS: &str =
    "number,title,state,stateReason,labels,author,assignees,createdAt,updatedAt,url,body,comments";
/// And about a pull request that may start an automation.
const PULL_REQUEST_FIELDS: &str =
    "number,title,body,url,author,updatedAt,headRefName,isCrossRepository";
/// `gh` says this when the number names nothing in the repository.
const NO_SUCH_NUMBER: &str = "Could not resolve to";

/// Which issues to list.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct IssueQuery {
    pub state: IssueState,
    /// GitHub's search syntax; plain words match the title and the body.
    pub search: Option<String>,
    /// Only issues with this label.
    pub label: Option<String>,
    /// Only issues assigned to the signed-in user.
    pub assignee_me: bool,
    /// At most this many, newest first.
    pub limit: u32,
}

/// An open pull request, as an automation sees it.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct PullRequestItem {
    pub number: u32,
    pub title: String,
    /// Markdown.
    pub body: String,
    pub url: String,
    pub author: Option<String>,
    /// Unix milliseconds.
    pub updated_at: i64,
    /// The head branch, when it is a branch of the repository itself: a
    /// fork's branch of the same name is not one of its own.
    pub branch: Option<String>,
}

/// What `gh issue list` says of a repository whose issues are turned off (seen with gh 2.x).
const ISSUES_OFF: &str = "has disabled issues";

impl GitHub {
    /// The issues of the repository `dir` is a clone of, with their bodies,
    /// newest first.
    pub fn list_issues(&self, dir: &Path, query: &IssueQuery) -> Result<Vec<IssueDetail>> {
        let dir = on_github(dir)?;
        let state = match query.state {
            IssueState::Open => "--state=open",
            IssueState::Closed => "--state=closed",
        };
        let limit = format!("--limit={}", query.limit.max(1));
        let json = format!("--json={ISSUE_FIELDS}");
        let mut args = vec![
            "issue".to_owned(),
            "list".to_owned(),
            state.to_owned(),
            limit,
            json,
        ];
        // `--flag=value`: a search that starts with a hyphen stays a search.
        if let Some(search) = query.search.as_deref().filter(|s| !s.trim().is_empty()) {
            args.push(format!("--search={}", search.trim()));
        }
        if let Some(label) = query.label.as_deref().filter(|l| !l.trim().is_empty()) {
            args.push(format!("--label={}", label.trim()));
        }
        if query.assignee_me {
            args.push("--assignee=@me".to_owned());
        }
        let args: Vec<&str> = args.iter().map(String::as_str).collect();
        let ran = match self.gh(&dir, "issue list", &args, None) {
            // A repository with issues turned off has none: that is not a failure to report.
            Err(Error::Git { stderr, .. }) if stderr.contains(ISSUES_OFF) => return Ok(Vec::new()),
            ran => ran?,
        };
        let listed: Vec<RawIssue> = parse("issue list", &ran.stdout)?;
        let mut issues = listed
            .into_iter()
            .map(|raw| raw.into_detail("issue list"))
            .collect::<Result<Vec<_>>>()?;
        // Highest number first is newest first, whatever order `gh` keeps.
        issues.sort_by_key(|detail| std::cmp::Reverse(detail.issue.number));
        Ok(issues)
    }

    /// Issue `number` of the repository `dir` is a clone of. `NotFound` when
    /// there is no such issue, or the number is a pull request's.
    pub fn issue(&self, dir: &Path, number: u32) -> Result<IssueDetail> {
        let stdout = self.view_item(dir, &ISSUE_VIEW, number)?;
        let raw: RawIssue = parse("issue view", &stdout)?;
        let detail = raw.into_detail("issue view")?;
        if detail.issue.number != number || detail.issue.url.contains("/pull/") {
            return Err(Error::NotFound(format!("issue #{number}")));
        }
        Ok(detail)
    }

    /// The open pull requests of the repository `dir` is a clone of, forks'
    /// included, newest first.
    pub fn list_open_pull_requests(&self, dir: &Path, limit: u32) -> Result<Vec<PullRequestItem>> {
        let dir = on_github(dir)?;
        let limit = format!("--limit={}", limit.max(1));
        let json = format!("--json={PULL_REQUEST_FIELDS}");
        let args = ["pr", "list", "--state=open", &limit, &json];
        let ran = self.gh(&dir, "pr list", &args, None)?;
        let listed: Vec<RawPullRequestItem> = parse("pr list", &ran.stdout)?;
        let mut items = listed
            .into_iter()
            .map(|raw| raw.into_item("pr list"))
            .collect::<Result<Vec<_>>>()?;
        items.sort_by_key(|item| std::cmp::Reverse(item.number));
        Ok(items)
    }

    /// Pull request `number`, as an automation sees it. `NotFound` when
    /// there is none.
    pub fn pull_request_item(&self, dir: &Path, number: u32) -> Result<PullRequestItem> {
        let stdout = self.view_item(dir, &PULL_REQUEST_VIEW, number)?;
        let raw: RawPullRequestItem = parse("pr view", &stdout)?;
        let item = raw.into_item("pr view")?;
        if item.number != number {
            return Err(Error::NotFound(format!("pull request #{number}")));
        }
        Ok(item)
    }

    /// What `gh` says of item `number` of the repository `dir` is a clone of.
    /// `NotFound` when the number names nothing.
    fn view_item(&self, dir: &Path, view: &View, number: u32) -> Result<String> {
        let dir = on_github(dir)?;
        let (reference, json) = (number.to_string(), format!("--json={}", view.fields));
        let what = format!("{} view", view.command);
        let ran = self
            .gh(
                &dir,
                &what,
                &[view.command, "view", &reference, &json],
                None,
            )
            .map_err(|err| not_found(err, view.noun, number))?;
        Ok(ran.stdout)
    }
}

/// How to ask `gh` for one item by its number.
struct View {
    /// The `gh` command: `issue` or `pr`.
    command: &'static str,
    /// What is asked for, in its `--json` vocabulary.
    fields: &'static str,
    /// What the item is called in a `NotFound`.
    noun: &'static str,
}

const ISSUE_VIEW: View = View {
    command: "issue",
    fields: ISSUE_DETAIL_FIELDS,
    noun: "issue",
};

const PULL_REQUEST_VIEW: View = View {
    command: "pr",
    fields: PULL_REQUEST_FIELDS,
    noun: "pull request",
};

/// `dir`, canonical, when its `origin` is on GitHub. `Conflict` with the
/// reason otherwise: nothing else can answer for its issues.
pub fn on_github(dir: &Path) -> Result<std::path::PathBuf> {
    github_origin(dir).map(|(dir, _)| dir)
}

/// [`on_github`], with the `owner/name` the `origin` remote names (`None` for a URL of another
/// shape): one `git` call for both.
pub fn github_origin(dir: &Path) -> Result<(std::path::PathBuf, Option<String>)> {
    let dir = work_dir(dir)?;
    match remote_url(&dir, REMOTE)? {
        None => Err(Error::Conflict(format!(
            "the repository has no `{REMOTE}` remote, so it has no GitHub issues"
        ))),
        Some(url) if is_github_url(&url) => {
            let repository = repository_of_remote(&url);
            Ok((dir, repository))
        }
        Some(_) => Err(Error::Conflict(format!(
            "the repository's `{REMOTE}` remote is not on GitHub"
        ))),
    }
}

/// `owner/name` of a remote URL in any of git's forms
/// (`https://host/owner/name.git`, `git@host:owner/name`, `ssh://git@host/owner/name`).
pub(crate) fn repository_of_remote(url: &str) -> Option<String> {
    let url = url.trim().trim_end_matches('/');
    let path = match url.split_once("://") {
        Some((_, rest)) => rest.split_once('/')?.1,
        None => url.split_once(':')?.1,
    };
    let path = path.strip_suffix(".git").unwrap_or(path);
    match path.split('/').collect::<Vec<_>>()[..] {
        [owner, name] if !owner.is_empty() && !name.is_empty() => Some(format!("{owner}/{name}")),
        _ => None,
    }
}

/// True for a remote URL on github.com or on a GitHub Enterprise host
/// (`github.<company>` or `<name>.ghe.com`), in any of git's URL forms.
pub(crate) fn is_github_url(url: &str) -> bool {
    url_host(url.trim()).is_some_and(|host| is_github_host(&host))
}

/// The host of a remote URL, lowercase. `None` for a local path and for a
/// scheme that is not one of git's network ones.
fn url_host(url: &str) -> Option<String> {
    let rest = match url.split_once("://") {
        Some((scheme, rest)) => {
            matches!(scheme, "https" | "http" | "ssh" | "git" | "git+ssh").then_some(rest)?
        }
        // The scp-like form, `user@host:owner/repo`; a local path has no colon before a slash.
        None => url
            .split_once(':')
            .map(|(host, _)| host)
            .filter(|host| !host.contains('/'))?,
    };
    let authority = rest.split('/').next().unwrap_or_default();
    let host = authority.rsplit('@').next().unwrap_or_default();
    Some(
        host.split(':')
            .next()
            .unwrap_or_default()
            .to_ascii_lowercase(),
    )
}

/// github.com, or a GitHub Enterprise host: `github.<company>` or `<name>.ghe.com`.
fn is_github_host(host: &str) -> bool {
    host == "github.com"
        || host == "www.github.com"
        || host.starts_with("github.")
            && host.len() > "github.".len()
            && !host.starts_with("github.com.")
        || host.ends_with(".ghe.com")
}

/// A failure of `gh` that says the number names nothing becomes `NotFound`.
fn not_found(err: Error, what: &str, number: u32) -> Error {
    match &err {
        Error::Git { stderr, .. } if stderr.contains(NO_SUCH_NUMBER) => {
            Error::NotFound(format!("{what} #{number}"))
        }
        _ => err,
    }
}

/// An issue in `gh`'s JSON. Every field asked for must be there; fields
/// `gh` adds are ignored. `author` is null for a deleted account.
#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawIssue {
    number: u32,
    title: String,
    state: RawIssueState,
    /// `COMPLETED`, `NOT_PLANNED`, `REOPENED` or empty; an older `gh` or a
    /// stand-in may leave it out.
    #[serde(default)]
    state_reason: Option<String>,
    labels: Vec<RawLabel>,
    author: Option<RawAuthor>,
    /// A stand-in or an older `gh` may leave these two out.
    assignees: Option<Vec<RawAuthor>>,
    created_at: Option<String>,
    updated_at: String,
    url: String,
    body: Option<String>,
    /// Only asked for when one issue is viewed.
    #[serde(default)]
    comments: Vec<RawComment>,
}

#[derive(Deserialize)]
#[serde(rename_all = "SCREAMING_SNAKE_CASE")]
enum RawIssueState {
    Open,
    Closed,
}

#[derive(Deserialize)]
pub(super) struct RawLabel {
    pub(super) name: String,
}

#[derive(Deserialize)]
pub(super) struct RawAuthor {
    pub(super) login: String,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RawPullRequestItem {
    number: u32,
    title: String,
    body: Option<String>,
    url: String,
    author: Option<RawAuthor>,
    updated_at: String,
    /// Asked for, but a stand-in or an older `gh` may leave them out.
    #[serde(default)]
    head_ref_name: Option<String>,
    #[serde(default)]
    is_cross_repository: bool,
}

impl RawIssue {
    fn into_detail(self, what: &str) -> Result<IssueDetail> {
        Ok(IssueDetail {
            issue: Issue {
                number: self.number,
                title: self.title,
                state: match self.state {
                    RawIssueState::Open => IssueState::Open,
                    RawIssueState::Closed => IssueState::Closed,
                },
                state_reason: match self.state_reason.as_deref() {
                    Some("COMPLETED") => Some(IssueStateReason::Completed),
                    Some("NOT_PLANNED") => Some(IssueStateReason::NotPlanned),
                    _ => None,
                },
                labels: self.labels.into_iter().map(|label| label.name).collect(),
                author: self.author.map(|author| author.login),
                created_at: self.created_at.map(|at| timestamp(what, &at)).transpose()?,
                assignees: logins(self.assignees),
                updated_at: timestamp(what, &self.updated_at)?,
                url: self.url,
            },
            body: self.body.unwrap_or_default(),
            comments: self
                .comments
                .into_iter()
                .map(|raw| raw.into_comment(what))
                .collect::<Result<Vec<_>>>()?,
        })
    }
}

impl RawPullRequestItem {
    fn into_item(self, what: &str) -> Result<PullRequestItem> {
        Ok(PullRequestItem {
            number: self.number,
            title: self.title,
            body: self.body.unwrap_or_default(),
            author: self.author.map(|author| author.login),
            updated_at: timestamp(what, &self.updated_at)?,
            url: self.url,
            branch: self
                .head_ref_name
                .filter(|branch| !self.is_cross_repository && !branch.is_empty()),
        })
    }
}

/// GitHub's RFC 3339 time, in Unix milliseconds.
pub(super) fn timestamp(what: &str, text: &str) -> Result<i64> {
    text.parse::<jiff::Timestamp>()
        .map(jiff::Timestamp::as_millisecond)
        .map_err(|err| unexpected(what, format!("its output is not what was asked for: {err}")))
}

#[cfg(test)]
mod tests;

/// The logins of the assignees `gh` listed; `None` when it did not list any field.
pub(super) fn logins(assignees: Option<Vec<RawAuthor>>) -> Option<Vec<String>> {
    assignees.map(|list| list.into_iter().map(|one| one.login).collect())
}
