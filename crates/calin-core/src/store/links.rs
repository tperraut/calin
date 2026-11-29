//! The `work_links` projection and its one query (GitHub work spec,
//! section 1). Rows come from `work_linked`, `work_unlinked` and the pull
//! request events; the issue a session started from comes from its row.

use std::collections::HashSet;

use calin_proto::{Event, IssueRef, LinkOrigin, PullRequest, WorkKind, WorkLink, WorkRef};
use rusqlite::{Connection, OptionalExtension, Row, params};

use super::index::{from_wire_name, query_all, wire_name};
use crate::error::Result;

/// Which links to read: every field that is set must match. The default
/// reads every link.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct LinkFilter {
    pub session_id: Option<String>,
    pub repo_id: Option<String>,
    pub kind: Option<WorkKind>,
    pub number: Option<u32>,
    /// A pull request's head branch. Issues have none, so it leaves them out.
    pub branch: Option<String>,
}

impl LinkFilter {
    /// The links of one session.
    pub fn session(session_id: &str) -> Self {
        Self {
            session_id: Some(session_id.to_owned()),
            ..Self::default()
        }
    }

    /// The sessions linked to one item.
    pub fn item(item: &WorkRef) -> Self {
        Self {
            repo_id: Some(item.repo_id.clone()),
            kind: Some(item.kind),
            number: Some(item.number),
            ..Self::default()
        }
    }

    fn admits(&self, link: &WorkLink) -> bool {
        let is =
            |wanted: &Option<String>, value: &str| wanted.as_deref().is_none_or(|w| w == value);
        is(&self.session_id, &link.session_id)
            && is(&self.repo_id, &link.repo_id)
            && self.kind.is_none_or(|kind| kind == link.kind)
            && self.number.is_none_or(|number| number == link.number)
            && self
                .branch
                .as_deref()
                .is_none_or(|branch| link.branch.as_deref() == Some(branch))
    }
}

/// The session opened, found or updated this pull request: it is linked,
/// as `opened`, whatever linked it before.
pub(super) fn index_opened(
    db: &Connection,
    event: &Event,
    pull_request: &PullRequest,
) -> Result<()> {
    let repo: Option<(String, Option<String>)> = db
        .prepare_cached("SELECT repo_id, branch FROM session_repos WHERE id = ?1")?
        .query_row([&pull_request.session_repo_id], |row| {
            Ok((row.get(0)?, row.get(1)?))
        })
        .optional()?;
    // A pull request of a repo the log never attached has nothing to link to.
    let Some((repo_id, branch)) = repo else {
        return Ok(());
    };
    db.prepare_cached(
        "INSERT INTO work_links (session_id, repo_id, kind, number, url, title, origin, branch, \
         linked_at, seq) VALUES (?1, ?2, 'pull_request', ?3, ?4, ?5, 'opened', ?6, ?7, ?8) \
         ON CONFLICT (session_id, repo_id, kind, number) DO UPDATE SET url = excluded.url, \
         title = excluded.title, origin = 'opened', branch = excluded.branch",
    )?
    .execute(params![
        event.session_id,
        repo_id,
        pull_request.number,
        pull_request.url,
        pull_request.title,
        branch,
        event.ts,
        event.seq as i64,
    ])?;
    Ok(())
}

/// A link the event makes. One that exists already stays as it is.
pub(super) fn index_linked(db: &Connection, event: &Event, link: &WorkLink) -> Result<()> {
    db.prepare_cached(
        "INSERT INTO work_links (session_id, repo_id, kind, number, url, title, origin, branch, \
         linked_at, seq) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10) \
         ON CONFLICT (session_id, repo_id, kind, number) DO NOTHING",
    )?
    .execute(params![
        event.session_id,
        link.repo_id,
        wire_name(&link.kind)?,
        link.number,
        link.url,
        link.title,
        wire_name(&link.origin)?,
        link.branch,
        link.linked_at,
        event.seq as i64,
    ])?;
    Ok(())
}

/// Only what a `work_linked` event made can be unlinked.
pub(super) fn index_unlinked(db: &Connection, event: &Event, item: &WorkRef) -> Result<()> {
    db.prepare_cached(
        "DELETE FROM work_links WHERE session_id = ?1 AND repo_id = ?2 AND kind = ?3 \
         AND number = ?4 AND origin IN ('branch', 'user')",
    )?
    .execute(params![
        event.session_id,
        item.repo_id,
        wire_name(&item.kind)?,
        item.number
    ])?;
    Ok(())
}

/// The links `filter` admits, oldest first: the projected rows, and the
/// issue each session started from.
pub(super) fn links(db: &Connection, filter: &LinkFilter) -> Result<Vec<WorkLink>> {
    let mut found: Vec<(i64, WorkLink)> = query_all(
        db,
        "SELECT session_id, repo_id, kind, number, url, title, origin, branch, linked_at, seq \
         FROM work_links WHERE (?1 IS NULL OR session_id = ?1) AND (?2 IS NULL OR repo_id = ?2) \
         AND (?3 IS NULL OR number = ?3)",
        params![filter.session_id, filter.repo_id, filter.number],
        link_from_row,
    )?;
    found.retain(|(_, link)| filter.admits(link));
    let projected: HashSet<(String, String, WorkKind, u32)> =
        found.iter().map(|(_, link)| key(link)).collect();
    for link in started_from(db, filter.session_id.as_deref())? {
        // The session's issue is its origin, whatever else linked it too.
        if filter.admits(&link) {
            if projected.contains(&key(&link)) {
                found.retain(|(_, other)| key(other) != key(&link));
            }
            found.push((0, link));
        }
    }
    found.sort_by(|(a_seq, a), (b_seq, b)| {
        (a.linked_at, &a.session_id, *a_seq).cmp(&(b.linked_at, &b.session_id, *b_seq))
    });
    Ok(found.into_iter().map(|(_, link)| link).collect())
}

/// A pull request a session of this machine recorded, with its branch.
#[derive(Clone, Debug, PartialEq)]
pub struct RecordedPullRequest {
    pub session_id: String,
    pub pull_request: PullRequest,
    pub branch: Option<String>,
}

/// Every pull request recorded for `repo_id`, in any session, newest first.
pub(super) fn recorded_pull_requests(
    db: &Connection,
    repo_id: &str,
) -> Result<Vec<RecordedPullRequest>> {
    query_all(
        db,
        "SELECT p.session_id, p.session_repo_id, p.number, p.url, p.title, p.state, p.checks, \
         p.review, p.updated_at, r.branch FROM pull_requests p \
         JOIN session_repos r ON r.id = p.session_repo_id WHERE r.repo_id = ?1 \
         ORDER BY p.updated_at DESC, p.number DESC",
        [repo_id],
        |row| {
            Ok(RecordedPullRequest {
                session_id: row.get(0)?,
                pull_request: PullRequest {
                    session_repo_id: row.get(1)?,
                    number: row.get(2)?,
                    url: row.get(3)?,
                    title: row.get(4)?,
                    state: from_wire_name(row, 5)?,
                    checks: from_wire_name(row, 6)?,
                    review: from_wire_name(row, 7)?,
                    updated_at: row.get(8)?,
                },
                branch: row.get(9)?,
            })
        },
    )
}

/// The sessions with `branch` checked out in a worktree of `repo_id`.
pub(super) fn sessions_on_branch(
    db: &Connection,
    repo_id: &str,
    branch: &str,
) -> Result<Vec<String>> {
    query_all(
        db,
        "SELECT DISTINCT session_id FROM session_repos WHERE repo_id = ?1 AND branch = ?2 \
         ORDER BY session_id",
        [repo_id, branch],
        |row| row.get(0),
    )
}

fn key(link: &WorkLink) -> (String, String, WorkKind, u32) {
    (
        link.session_id.clone(),
        link.repo_id.clone(),
        link.kind,
        link.number,
    )
}

/// The issue of each session started from one, as a link.
fn started_from(db: &Connection, session_id: Option<&str>) -> Result<Vec<WorkLink>> {
    let rows: Vec<(String, String, i64)> = query_all(
        db,
        "SELECT id, issue, created_at FROM sessions WHERE issue IS NOT NULL \
         AND (?1 IS NULL OR id = ?1)",
        [session_id],
        |row| Ok((row.get(0)?, row.get(1)?, row.get(2)?)),
    )?;
    let mut links = Vec::with_capacity(rows.len());
    for (session_id, issue, created_at) in rows {
        let issue: IssueRef = serde_json::from_str(&issue)?;
        links.push(WorkLink {
            session_id,
            repo_id: issue.repo_id,
            kind: WorkKind::Issue,
            number: issue.number,
            url: issue.url,
            title: issue.title,
            origin: LinkOrigin::StartedFrom,
            branch: None,
            linked_at: created_at,
        });
    }
    Ok(links)
}

fn link_from_row(row: &Row<'_>) -> rusqlite::Result<(i64, WorkLink)> {
    Ok((
        row.get(9)?,
        WorkLink {
            session_id: row.get(0)?,
            repo_id: row.get(1)?,
            kind: from_wire_name(row, 2)?,
            number: row.get(3)?,
            url: row.get(4)?,
            title: row.get(5)?,
            origin: from_wire_name(row, 6)?,
            branch: row.get(7)?,
            linked_at: row.get(8)?,
        },
    ))
}
