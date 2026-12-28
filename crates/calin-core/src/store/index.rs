//! The SQLite index: session and agent projections plus one row per event
//! pointing into the session's log, and what the graph and the timeline are
//! read from (`views.rs`). Everything here can be rebuilt from the logs.
//!
//! A projection row is derived from its own session's events only, in log
//! order. That is what makes a reindex give the same rows whichever order
//! the sessions are read in.

use std::collections::HashMap;
use std::path::Path;

use calin_agents::TokenTotals;
use calin_proto::{
    Agent, AgentKind, AgentMessage, AgentStatus, Effort, Event, EventBody, Item, ItemContent,
    LinkOrigin, LinkedIssue, NodePhase, NodeRunState, PullRequest, PullRequestBrief, Session,
    SessionRepo, SessionRepoSummary, SessionStatus, SessionUsage, WorkKind, WorkLink, WorkRef,
    WorkflowEdge, WorkflowGraph, WorkflowNodeRun, WorkflowRun, WorkflowStatus,
};
use calin_proto::{Attention, TeamMember};
use rusqlite::types::{FromSql, Type};
use rusqlite::{Connection, OptionalExtension, Params, Row, params};
use serde::Serialize;
use serde::de::DeserializeOwned;

use super::active_time::{Intervals, Scope};
use super::attention;
use super::links::{self, LinkFilter};
use super::{OpenCompaction, OpenPermission, OpenQuestion, TeamCost};
use crate::error::Result;
use crate::title::excerpt;
use crate::workflows::loop_max;

/// Bumped when the tables change. A database with another version is
/// dropped and rebuilt from the logs, so there are no migrations to write.
const SCHEMA_VERSION: i64 = 24;

const SCHEMA: &str = "
CREATE TABLE sessions (
    id                TEXT PRIMARY KEY,
    title             TEXT NOT NULL,
    prompt            TEXT NOT NULL,
    status            TEXT NOT NULL,
    runner            TEXT NOT NULL,
    permission_mode   TEXT NOT NULL,
    -- The workflow the session was created with; NULL for the built-in `quick`.
    workflow          TEXT,
    branch            TEXT,
    parent_session_id TEXT,
    root_session_id   TEXT NOT NULL,
    head_seq          INTEGER NOT NULL,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL,
    -- Bytes of the log that are indexed. A longer log has events to catch up on.
    log_len           INTEGER NOT NULL,
    -- The issue the session was started from, as JSON; NULL for none.
    issue             TEXT,
    automation_id     TEXT,
    -- The lead agent's model, as it was started or reported; NULL for the runner's default.
    model             TEXT,
    selected_model    TEXT,
    -- The newest `session_archived`: 1 when archived (workspace spec, section 5).
    archived          INTEGER NOT NULL DEFAULT 0,
    -- The reason of the newest `session_status` when it is `waiting`; NULL otherwise.
    wait_reason       TEXT,
    -- The newest `session_pinned`: 1 when pinned.
    pinned            INTEGER NOT NULL DEFAULT 0,
    -- The lead's effort, as created or last changed; NULL for the runner's default.
    effort            TEXT,
    -- The lead's role from the settings, if it has one.
    role              TEXT,
    -- Automatic resume after a usage limit, as created or last changed; NULL is on.
    auto_resume       INTEGER,
    -- The lead's advisor, as created or last changed; NULL is off.
    advisor           INTEGER
) WITHOUT ROWID;
CREATE INDEX sessions_by_root ON sessions (root_session_id);
CREATE INDEX sessions_by_automation ON sessions (automation_id) WHERE automation_id IS NOT NULL;

CREATE TABLE agents (
    id              TEXT PRIMARY KEY,
    session_id      TEXT NOT NULL,
    parent_agent_id TEXT,
    kind            TEXT NOT NULL,
    role            TEXT NOT NULL,
    runner          TEXT NOT NULL,
    model           TEXT,
    native_session_id TEXT,
    status          TEXT NOT NULL,
    cost_usd        REAL NOT NULL,
    tokens_in       INTEGER NOT NULL,
    tokens_out      INTEGER NOT NULL,
    spawned_seq     INTEGER NOT NULL,
    spawned_ts      INTEGER NOT NULL,
    -- What a subagent was asked to do: the title of the tool call that started it.
    label           TEXT,
    -- A lead's effort, as started or last changed.
    effort          TEXT,
    -- A lead's role from the settings.
    team_role       TEXT,
    -- When the agent last produced anything: an item started or completed.
    last_output_ts  INTEGER
) WITHOUT ROWID;
CREATE INDEX agents_by_session ON agents (session_id, spawned_seq);

CREATE TABLE events (
    session_id TEXT NOT NULL,
    seq        INTEGER NOT NULL,
    id         TEXT NOT NULL,
    agent_id   TEXT,
    parent_id  TEXT,
    kind       TEXT NOT NULL,
    log_offset INTEGER NOT NULL,
    ts         INTEGER NOT NULL,
    -- For an event that can start a turn (a user message, a message that
    -- arrived, an answer): its first line, which titles the turn.
    label      TEXT,
    conversation_key TEXT,
    tool_item_id TEXT,
    item_kind TEXT,
    PRIMARY KEY (session_id, seq)
) WITHOUT ROWID;
CREATE UNIQUE INDEX events_by_id ON events (id);

-- The repo set, learned from `repo_attached` events.
CREATE TABLE session_repos (
    id           TEXT PRIMARY KEY,
    session_id   TEXT NOT NULL,
    repo_id      TEXT NOT NULL,
    name         TEXT NOT NULL,
    mode         TEXT NOT NULL,
    path         TEXT NOT NULL,
    branch       TEXT,
    base_ref     TEXT,
    is_primary   INTEGER NOT NULL,
    attached_seq INTEGER NOT NULL,
    attached_ts  INTEGER NOT NULL
) WITHOUT ROWID;
CREATE INDEX session_repos_by_session ON session_repos (session_id, attached_seq);
CREATE INDEX session_repos_by_repo ON session_repos (repo_id);

-- Permission requests and whether each was answered.
CREATE TABLE permissions (
    session_id TEXT NOT NULL,
    request_id TEXT NOT NULL,
    agent_id   TEXT,
    -- The `permission_requested` event, the cause of the answer.
    event_id   TEXT NOT NULL,
    resolved   INTEGER NOT NULL,
    -- The tool asked for, and how the request was answered once it was.
    tool_name  TEXT,
    decision   TEXT,
    PRIMARY KEY (session_id, request_id)
) WITHOUT ROWID;
CREATE INDEX permissions_open ON permissions (resolved, session_id);

-- The pull request of each repo of a session, as last recorded: one per
-- session repo, replaced when a newer event describes it.
CREATE TABLE pull_requests (
    session_repo_id TEXT PRIMARY KEY,
    session_id      TEXT NOT NULL,
    number          INTEGER NOT NULL,
    url             TEXT NOT NULL,
    title           TEXT NOT NULL,
    state           TEXT NOT NULL,
    checks          TEXT NOT NULL,
    review          TEXT NOT NULL,
    updated_at      INTEGER NOT NULL
) WITHOUT ROWID;
CREATE INDEX pull_requests_by_session ON pull_requests (session_id);

-- Questions put to the user and whether each was answered.
CREATE TABLE questions (
    session_id  TEXT NOT NULL,
    question_id TEXT NOT NULL,
    agent_id    TEXT,
    -- The `question_asked` event, the cause of the answer.
    event_id    TEXT NOT NULL,
    answered    INTEGER NOT NULL,
    PRIMARY KEY (session_id, question_id)
) WITHOUT ROWID;

-- The timeline's spans: turns, tool calls and waiting periods, each in the
-- lane of one agent. `end_ts` is NULL while the span is open.
CREATE TABLE spans (
    session_id TEXT NOT NULL,
    -- `<kind>:<id of the event that opened it>`: unique across sessions.
    id         TEXT NOT NULL,
    agent_id   TEXT NOT NULL,
    kind       TEXT NOT NULL,
    title      TEXT NOT NULL,
    tool_kind  TEXT,
    status     TEXT,
    -- For a tool span: the item, which is how its completion finds it.
    item_id    TEXT,
    start_ts   INTEGER NOT NULL,
    end_ts     INTEGER,
    seq        INTEGER NOT NULL,
    PRIMARY KEY (session_id, id)
) WITHOUT ROWID;
CREATE INDEX spans_open ON spans (session_id, kind, agent_id) WHERE end_ts IS NULL;
CREATE INDEX spans_by_item ON spans (session_id, item_id) WHERE item_id IS NOT NULL;

-- One row per `message_sent` and per `message_received`, in the session
-- whose log holds the event.
CREATE TABLE messages (
    session_id      TEXT NOT NULL,
    seq             INTEGER NOT NULL,
    id              TEXT NOT NULL,
    sent            INTEGER NOT NULL,
    kind            TEXT NOT NULL,
    from_session_id TEXT NOT NULL,
    from_agent_id   TEXT,
    to_session_id   TEXT NOT NULL,
    to_agent_id     TEXT,
    -- The first line of the body, cut to fit an edge.
    label           TEXT NOT NULL,
    ts              INTEGER NOT NULL,
    -- Ids sort in the order events were written, across sessions.
    event_id        TEXT NOT NULL,
    PRIMARY KEY (session_id, seq)
) WITHOUT ROWID;

CREATE TABLE file_changes (
    session_id      TEXT NOT NULL,
    seq             INTEGER NOT NULL,
    agent_id        TEXT,
    session_repo_id TEXT,
    path            TEXT NOT NULL,
    ts              INTEGER NOT NULL,
    PRIMARY KEY (session_id, seq)
) WITHOUT ROWID;

-- Every change of an agent's status or totals, so that the graph can say
-- what they were at any moment. A row sets the columns that are not NULL.
CREATE TABLE agent_states (
    session_id TEXT NOT NULL,
    seq        INTEGER NOT NULL,
    agent_id   TEXT NOT NULL,
    ts         INTEGER NOT NULL,
    status     TEXT,
    cost_usd   REAL,
    tokens_in  INTEGER,
    tokens_out INTEGER,
    PRIMARY KEY (session_id, seq)
) WITHOUT ROWID;

CREATE TABLE session_states (
    session_id TEXT NOT NULL,
    seq        INTEGER NOT NULL,
    ts         INTEGER NOT NULL,
    status     TEXT NOT NULL,
    PRIMARY KEY (session_id, seq)
) WITHOUT ROWID;

-- The workflow run of a session, from its `workflow_started` and
-- `workflow_finished` events (workflows spec, section 6).
CREATE TABLE workflow_runs (
    session_id  TEXT PRIMARY KEY,
    workflow_id TEXT NOT NULL,
    name        TEXT NOT NULL,
    -- The graph as it was when the run started, as JSON.
    graph       TEXT NOT NULL,
    budget_usd  REAL,
    status      TEXT NOT NULL,
    reason      TEXT
) WITHOUT ROWID;

-- One row per node of the run's graph, kept current by `workflow_node` events.
CREATE TABLE workflow_nodes (
    session_id TEXT NOT NULL,
    -- Position in the graph, which is the order they are served in.
    position   INTEGER NOT NULL,
    node_id    TEXT NOT NULL,
    is_loop    INTEGER NOT NULL,
    -- A loop's limit.
    max        INTEGER,
    state      TEXT NOT NULL,
    runs       INTEGER NOT NULL,
    last_port  TEXT,
    outcome    TEXT,
    PRIMARY KEY (session_id, position)
) WITHOUT ROWID;
CREATE INDEX workflow_nodes_by_id ON workflow_nodes (session_id, node_id);

-- The edges a run went through, in order: one row per node that finished
-- through a wired port.
CREATE TABLE workflow_edges (
    session_id TEXT NOT NULL,
    seq        INTEGER NOT NULL,
    from_node  TEXT NOT NULL,
    port       TEXT NOT NULL,
    to_node    TEXT NOT NULL,
    PRIMARY KEY (session_id, seq)
) WITHOUT ROWID;

-- What each `usage` event added to its agent's running totals, attributed
-- to the moment it was reported (integrations spec, section 1), with the
-- runner and model the agent had then.
CREATE TABLE usage (
    session_id TEXT NOT NULL,
    seq        INTEGER NOT NULL,
    agent_id   TEXT NOT NULL,
    ts         INTEGER NOT NULL,
    runner     TEXT NOT NULL,
    model      TEXT,
    cost_usd   REAL NOT NULL,
    tokens_in  INTEGER NOT NULL,
    tokens_out INTEGER NOT NULL,
    reported_cost REAL NOT NULL,
    reported_in INTEGER NOT NULL,
    reported_out INTEGER NOT NULL,
    reported_read INTEGER,
    reported_write INTEGER,
    cache_read INTEGER,
    cache_write INTEGER,
    counter_reset INTEGER NOT NULL,
    PRIMARY KEY (session_id, seq)
) WITHOUT ROWID;
CREATE INDEX usage_by_ts ON usage (ts);
CREATE INDEX usage_by_agent ON usage (session_id, agent_id, seq);

CREATE TABLE usage_observations (
    session_id TEXT NOT NULL,
    seq INTEGER NOT NULL,
    ts INTEGER NOT NULL,
    agent_id TEXT,
    kind TEXT NOT NULL,
    value INTEGER,
    secondary INTEGER,
    PRIMARY KEY (session_id, seq)
) WITHOUT ROWID;
CREATE INDEX usage_observations_by_ts ON usage_observations (ts);

-- Issues and pull requests each session is linked to (GitHub work spec,
-- section 1), from `work_linked`, `work_unlinked` and the pull request events.
-- The issue a session started from is read from `sessions.issue`.
CREATE TABLE work_links (
    session_id TEXT NOT NULL,
    repo_id    TEXT NOT NULL,
    kind       TEXT NOT NULL,
    number     INTEGER NOT NULL,
    url        TEXT NOT NULL,
    title      TEXT NOT NULL,
    origin     TEXT NOT NULL,
    branch     TEXT,
    linked_at  INTEGER NOT NULL,
    seq        INTEGER NOT NULL,
    PRIMARY KEY (session_id, repo_id, kind, number)
) WITHOUT ROWID;
CREATE INDEX work_links_by_item ON work_links (repo_id, kind, number);

-- The task's steps as the lead last declared them (`steps_set`), with when
-- each ran (`steps.rs`).
CREATE TABLE steps (
    session_id  TEXT NOT NULL,
    position    INTEGER NOT NULL,
    title       TEXT NOT NULL,
    state       TEXT NOT NULL,
    detail      TEXT,
    todos       TEXT NOT NULL,
    started_at  INTEGER,
    finished_at INTEGER,
    PRIMARY KEY (session_id, position)
) WITHOUT ROWID;
";

/// Every table, for dropping a database of another schema version.
const TABLES: [&str; 19] = [
    "usage_observations",
    "steps",
    "work_links",
    "usage",
    "workflow_edges",
    "workflow_nodes",
    "workflow_runs",
    "session_states",
    "agent_states",
    "file_changes",
    "messages",
    "spans",
    "questions",
    "pull_requests",
    "permissions",
    "session_repos",
    "events",
    "agents",
    "sessions",
];

/// The tables that hold what a session's events projected, keyed by `session_id`.
const PROJECTIONS: [&str; 18] = [
    "usage_observations",
    "steps",
    "work_links",
    "usage",
    "workflow_edges",
    "workflow_nodes",
    "workflow_runs",
    "session_states",
    "agent_states",
    "file_changes",
    "messages",
    "spans",
    "questions",
    "pull_requests",
    "permissions",
    "session_repos",
    "events",
    "agents",
];

/// The usage is the session's own agents' (integrations spec, section 1).
const SESSION_COLUMNS: &str = "id, title, prompt, status, runner, branch, parent_session_id, \
     root_session_id, head_seq, created_at, updated_at, permission_mode, workflow, issue, \
     automation_id, model, archived, \
     (SELECT CASE WHEN COUNT(*) = COUNT(u.display_cost) THEN COALESCE(SUM(u.display_cost), 0.0) \
                  ELSE 0.0 END FROM display_usage u WHERE u.session_id = sessions.id), \
     (SELECT COALESCE(SUM(a.tokens_in + a.tokens_out), 0) FROM agents a \
      WHERE a.session_id = sessions.id), \
     wait_reason, \
     EXISTS (SELECT 1 FROM questions q WHERE q.session_id = sessions.id AND q.answered = 0), \
     EXISTS (SELECT 1 FROM permissions p WHERE p.session_id = sessions.id AND p.resolved = 0), \
     pinned, effort, role, auto_resume, advisor, \
     EXISTS (SELECT 1 FROM agents a WHERE a.session_id = sessions.id \
             AND a.kind = 'subagent' AND a.status = 'running'), selected_model";

const AGENT_COLUMNS: &str = "id, session_id, parent_agent_id, kind, role, runner, model, status, \
     cost_usd, tokens_in, tokens_out, native_session_id, effort, team_role";

const REPO_COLUMNS: &str =
    "id, session_id, repo_id, name, mode, path, branch, base_ref, is_primary";

pub(super) fn open(path: &Path) -> Result<Connection> {
    let db = Connection::open(path)?;
    db.pragma_update(None, "journal_mode", "WAL")?;
    // With WAL, NORMAL cannot corrupt the database; a power cut may drop the
    // newest index rows, and those are caught up from the logs on startup.
    db.pragma_update(None, "synchronous", "NORMAL")?;
    let version: i64 = db.query_row("PRAGMA user_version", [], |row| row.get(0))?;
    if version != SCHEMA_VERSION {
        recreate(&db)?;
    }
    super::pricing::init(&db)?;
    Ok(db)
}

/// Drops whatever tables there are and creates the current ones, empty.
fn recreate(db: &Connection) -> Result<()> {
    for table in TABLES {
        db.execute_batch(&format!("DROP TABLE IF EXISTS {table};"))?;
    }
    db.execute_batch(SCHEMA)?;
    db.pragma_update(None, "user_version", SCHEMA_VERSION)?;
    Ok(())
}

/// Where the index stands for one session.
pub(super) struct Indexed {
    pub head_seq: u64,
    pub log_len: u64,
}

pub(super) fn indexed(db: &Connection, session_id: &str) -> Result<Option<Indexed>> {
    Ok(db
        .prepare_cached("SELECT head_seq, log_len FROM sessions WHERE id = ?1")?
        .query_row([session_id], |row| {
            Ok(Indexed {
                head_seq: uint(row, 0)?,
                log_len: uint(row, 1)?,
            })
        })
        .optional()?)
}

pub(super) fn session_ids(db: &Connection) -> Result<Vec<String>> {
    query_all(db, "SELECT id FROM sessions", [], |row| row.get(0))
}

/// Inserts the session with nothing indexed yet, replacing any earlier row.
pub(super) fn insert_session(db: &Connection, session: &Session) -> Result<()> {
    db.prepare_cached(
        "INSERT OR REPLACE INTO sessions (id, title, prompt, status, runner, branch, \
         parent_session_id, root_session_id, head_seq, created_at, updated_at, \
         permission_mode, workflow, log_len, issue, automation_id, model, effort, role, \
         auto_resume, advisor, selected_model) \
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, 0, ?14, ?15, ?16, ?17, \
         ?18, ?19, ?20, ?16)",
    )?
    .execute(params![
        session.id,
        session.title,
        session.prompt,
        wire_name(&session.status)?,
        session.runner,
        session.branch,
        session.parent_session_id,
        session.root_session_id,
        session.head_seq as i64,
        session.created_at,
        session.updated_at,
        wire_name(&session.permission_mode)?,
        session.workflow,
        session
            .issue
            .as_ref()
            .map(serde_json::to_string)
            .transpose()?,
        session.automation_id,
        session.model,
        session.effort.map(Effort::as_str),
        session.role,
        session.auto_resume,
        session.advisor,
    ])?;
    Ok(())
}

/// Forgets a session. The log, if any, is left alone.
pub(super) fn delete_session(db: &Connection, session_id: &str) -> Result<()> {
    clear_session(db, session_id, "DELETE FROM sessions WHERE id = ?1")
}

/// Returns a session to its state before any event, keeping what it was created with.
pub(super) fn reset_session(db: &Connection, session_id: &str) -> Result<()> {
    clear_session(
        db,
        session_id,
        "UPDATE sessions SET status = 'queued', branch = NULL, head_seq = 0, log_len = 0, \
         updated_at = created_at WHERE id = ?1",
    )
}

/// Deletes what the session's events projected, then runs `then` on its own row.
fn clear_session(db: &Connection, session_id: &str, then: &str) -> Result<()> {
    for table in PROJECTIONS {
        db.execute(
            &format!("DELETE FROM {table} WHERE session_id = ?1"),
            [session_id],
        )?;
    }
    db.execute(then, [session_id])?;
    Ok(())
}

pub(super) fn session(db: &Connection, session_id: &str) -> Result<Option<Session>> {
    let Some(mut session) = db
        .prepare_cached(&format!(
            "SELECT {SESSION_COLUMNS} FROM sessions WHERE id = ?1"
        ))?
        .query_row([session_id], session_from_row)
        .optional()?
    else {
        return Ok(None);
    };
    session.attached_repos = session_repos(db, session_id)?
        .iter()
        .map(SessionRepoSummary::from)
        .collect();
    session.pull_requests = briefs(db, Some(session_id))?
        .into_iter()
        .map(|(_, brief)| brief)
        .collect();
    let filter = LinkFilter::session(session_id);
    fill_linked(&mut session, links::links(db, &filter)?);
    if session.parent_session_id.is_none() {
        let children = query_all(
            db,
            &format!(
                "SELECT {SESSION_COLUMNS} FROM sessions WHERE root_session_id = ?1 AND id != ?1"
            ),
            [session_id],
            session_from_row,
        )?;
        let intervals = Intervals::read(db, Scope::Tree(session_id))?;
        cover_team(db, &mut session, &children, &intervals)?;
    } else {
        session.active_time = Some(Box::new(
            Intervals::read(db, Scope::One(session_id))?.own(session_id),
        ));
    }
    Ok(Some(session))
}

fn cover_team(
    db: &Connection,
    root: &mut Session,
    children: &[Session],
    intervals: &Intervals,
) -> Result<()> {
    root.active_time = Some(Box::new(intervals.tree(db, &root.id, children)?));
    if let Some(own) = root.attention {
        let team = attention::team(own, children.iter().filter_map(|child| child.attention));
        root.attention = Some(team);
    }
    Ok(())
}

/// The session's links in short, as a list of sessions shows them: the
/// issues and the pull requests it is linked to, without the issue it
/// started from and the pull requests it shipped, which have their own fields.
/// The other issues it started from are linked issues here.
fn fill_linked(session: &mut Session, links: impl IntoIterator<Item = WorkLink>) {
    let own = session
        .issue
        .as_ref()
        .map(|issue| (issue.repo_id.clone(), issue.number));
    for link in links {
        let is_own = own.as_ref() == Some(&(link.repo_id.clone(), link.number));
        match (link.kind, link.origin) {
            (WorkKind::Issue, LinkOrigin::StartedFrom) if is_own => {}
            // What Calin shipped has its own field; one the agent opened itself has the link only.
            (WorkKind::PullRequest, LinkOrigin::Opened)
                if session.pull_requests.iter().any(|pull| {
                    pull.repo_id.as_deref() == Some(link.repo_id.as_str())
                        && pull.number == link.number
                }) => {}
            (WorkKind::PullRequest, LinkOrigin::StartedFrom) => {}
            (WorkKind::Issue, _) => session.linked_issues.push(LinkedIssue {
                repo_id: link.repo_id,
                number: link.number,
                title: link.title,
            }),
            (WorkKind::PullRequest, _) => session.linked_pull_requests.push(WorkRef {
                repo_id: link.repo_id,
                kind: link.kind,
                number: link.number,
            }),
        }
    }
}

/// Every session, newest first.
pub(super) fn sessions(db: &Connection) -> Result<Vec<Session>> {
    let mut sessions = query_all(
        db,
        &format!("SELECT {SESSION_COLUMNS} FROM sessions ORDER BY created_at DESC, id DESC"),
        [],
        session_from_row,
    )?;
    // One query for every repo set rather than one per session.
    let repos = query_all(
        db,
        &format!("SELECT {REPO_COLUMNS} FROM session_repos ORDER BY attached_seq, id"),
        [],
        repo_from_row,
    )?;
    let mut by_session = summaries_by_session(&repos);
    // And one for every session's pull requests.
    let mut pulls: HashMap<String, Vec<PullRequestBrief>> = HashMap::new();
    for (session_id, brief) in briefs(db, None)? {
        pulls.entry(session_id).or_default().push(brief);
    }
    // And one for every session's links.
    let mut linked: HashMap<String, Vec<WorkLink>> = HashMap::new();
    for link in links::links(db, &LinkFilter::default())? {
        linked
            .entry(link.session_id.clone())
            .or_default()
            .push(link);
    }
    let intervals = Intervals::read(db, Scope::All)?;
    let mut children: HashMap<String, Vec<Session>> = HashMap::new();
    for session in &mut sessions {
        session.attached_repos = by_session.remove(&session.id).unwrap_or_default();
        session.pull_requests = pulls.remove(&session.id).unwrap_or_default();
        fill_linked(session, linked.remove(&session.id).unwrap_or_default());
        if session.parent_session_id.is_some() {
            session.active_time = Some(Box::new(intervals.own(&session.id)));
            let team = children.entry(session.root_session_id.clone()).or_default();
            team.push(session.clone());
        }
    }
    for session in sessions
        .iter_mut()
        .filter(|s| s.parent_session_id.is_none())
    {
        let team = children.get(&session.id).map(Vec::as_slice).unwrap_or(&[]);
        cover_team(db, session, team, &intervals)?;
    }
    Ok(sessions)
}

/// The pull requests of one session or of all, in short, each with its
/// session and in the order of that session's repos.
fn briefs(db: &Connection, session_id: Option<&str>) -> Result<Vec<(String, PullRequestBrief)>> {
    query_all(
        db,
        "SELECT p.session_id, p.session_repo_id, p.number, p.url, p.title, p.state, p.checks, \
         p.review, p.updated_at, r.repo_id FROM pull_requests p \
         LEFT JOIN session_repos r ON r.id = p.session_repo_id \
         WHERE (?1 IS NULL OR p.session_id = ?1) \
         ORDER BY r.attached_seq IS NULL, r.attached_seq, p.session_repo_id",
        [session_id],
        |row| {
            let brief = PullRequestBrief {
                repo_id: row.get(9)?,
                ..PullRequestBrief::from(&pull_request_at(row, 1)?)
            };
            Ok((row.get(0)?, brief))
        },
    )
}

/// Each session's repos in short, keeping the order they come in.
fn summaries_by_session(repos: &[SessionRepo]) -> HashMap<String, Vec<SessionRepoSummary>> {
    let mut by_session: HashMap<String, Vec<SessionRepoSummary>> = HashMap::new();
    for repo in repos {
        by_session
            .entry(repo.session_id.clone())
            .or_default()
            .push(repo.into());
    }
    by_session
}

/// The tools the user allowed for the whole session (`allow_session`).
pub(super) fn allowed_tools(db: &Connection, session_id: &str) -> Result<Vec<String>> {
    query_all(
        db,
        "SELECT DISTINCT tool_name FROM permissions WHERE session_id = ?1 \
         AND decision = 'allow_session' AND tool_name IS NOT NULL ORDER BY tool_name",
        [session_id],
        |row| row.get(0),
    )
}

/// The team of the tree `session_id` belongs to (`Store::team`); `None`
/// for an unknown session.
pub(super) fn team(
    db: &Connection,
    session_id: &str,
    cost: TeamCost,
) -> Result<Option<Vec<TeamMember>>> {
    let root: Option<String> = db
        .prepare_cached("SELECT root_session_id FROM sessions WHERE id = ?1")?
        .query_row([session_id], |row| row.get(0))
        .optional()?;
    let Some(root) = root else {
        return Ok(None);
    };
    let sessions = query_all(
        db,
        &format!(
            "SELECT {SESSION_COLUMNS} FROM sessions WHERE root_session_id = ?1 \
             ORDER BY id != ?1, created_at, id"
        ),
        [&root],
        session_from_row,
    )?;
    let mut activity = super::activity::of_tree(db, &root)?;
    let intervals = Intervals::read(db, Scope::Tree(&root))?;
    let mut team = Vec::with_capacity(sessions.len());
    for session in sessions {
        let members = agents(db, &session.id)?;
        let lead = members
            .iter()
            .rev()
            .find(|agent| agent.kind == AgentKind::Process);
        let message_count: u32 = match &lead {
            Some(lead) => db
                .prepare_cached(
                    "SELECT COUNT(*) FROM messages WHERE sent = 1 \
                     AND (from_agent_id = ?1 OR to_agent_id = ?1)",
                )?
                .query_row([&lead.id], |row| row.get(0))?,
            None => 0,
        };
        let usage = session.usage.unwrap_or_default();
        team.push(TeamMember {
            agent_id: lead.as_ref().map(|lead| lead.id.clone()),
            name: session.title,
            role: session.role,
            runner: lead
                .as_ref()
                .map_or(session.runner, |lead| lead.runner.clone()),
            model: lead
                .as_ref()
                .and_then(|lead| lead.model.clone())
                .or(session.model),
            selected_model: session.selected_model,
            effort: session.effort,
            state: session.attention.unwrap_or(Attention::Working),
            failed_at: failed_at(db, &session.id, session.status)?,
            message_count,
            cost_usd: match cost {
                TeamCost::Display => usage.cost_usd,
                TeamCost::Reported => members.iter().map(|agent| agent.cost_usd).sum(),
            },
            tokens: usage.tokens,
            activity: lead.as_ref().and_then(|lead| activity.remove(&lead.id)),
            active_time: Some(intervals.own(&session.id)),
            session_id: session.id,
        });
    }
    Ok(Some(team))
}

/// When a session that has failed did; `None` for any other.
fn failed_at(db: &Connection, session_id: &str, status: SessionStatus) -> Result<Option<i64>> {
    if status != SessionStatus::Failed {
        return Ok(None);
    }
    query_optional(
        db,
        "SELECT ts FROM session_states WHERE session_id = ?1 AND status = 'failed' \
         ORDER BY seq DESC LIMIT 1",
        [session_id],
    )
}

/// The agents of a session in the order they were spawned.
pub(super) fn agents(db: &Connection, session_id: &str) -> Result<Vec<Agent>> {
    query_all(
        db,
        &format!(
            "SELECT {AGENT_COLUMNS} FROM agents WHERE session_id = ?1 ORDER BY spawned_seq, id"
        ),
        [session_id],
        agent_from_row,
    )
}

/// The repo set of a session in the order the repos were attached, which
/// puts the primary repo first.
pub(super) fn session_repos(db: &Connection, session_id: &str) -> Result<Vec<SessionRepo>> {
    query_all(
        db,
        &format!(
            "SELECT {REPO_COLUMNS} FROM session_repos WHERE session_id = ?1 \
             ORDER BY attached_seq, id"
        ),
        [session_id],
        repo_from_row,
    )
}

/// The session's pull requests, in the order of its repo set.
pub(super) fn pull_requests(db: &Connection, session_id: &str) -> Result<Vec<PullRequest>> {
    query_all(
        db,
        "SELECT p.session_repo_id, p.number, p.url, p.title, p.state, p.checks, p.review, \
         p.updated_at FROM pull_requests p \
         LEFT JOIN session_repos r ON r.id = p.session_repo_id \
         WHERE p.session_id = ?1 \
         ORDER BY r.attached_seq IS NULL, r.attached_seq, p.session_repo_id",
        [session_id],
        pull_request_from_row,
    )
}

fn pull_request_from_row(row: &Row<'_>) -> rusqlite::Result<PullRequest> {
    pull_request_at(row, 0)
}

/// A pull request from eight columns of a row starting at `at`: session
/// repo, number, URL, title, state, checks, review, when.
pub(super) fn pull_request_at(row: &Row<'_>, at: usize) -> rusqlite::Result<PullRequest> {
    Ok(PullRequest {
        session_repo_id: row.get(at)?,
        number: row.get(at + 1)?,
        url: row.get(at + 2)?,
        title: row.get(at + 3)?,
        state: from_wire_name(row, at + 4)?,
        checks: from_wire_name(row, at + 5)?,
        review: from_wire_name(row, at + 6)?,
        updated_at: row.get(at + 7)?,
    })
}

/// The highest number among the pull requests recorded for `repo_id`, in any
/// session, whose URL starts with `url_prefix`. 0 when there is none.
pub(super) fn last_pull_request_number(
    db: &Connection,
    repo_id: &str,
    url_prefix: &str,
) -> Result<u32> {
    Ok(db
        .prepare_cached(
            "SELECT COALESCE(MAX(p.number), 0) FROM pull_requests p \
             JOIN session_repos r ON r.id = p.session_repo_id \
             WHERE r.repo_id = ?1 AND substr(p.url, 1, length(?2)) = ?2",
        )?
        .query_row([repo_id, url_prefix], |row| row.get(0))?)
}

/// True when the repo is attached to a session that may still work in it.
pub(super) fn repo_in_use(db: &Connection, repo_id: &str) -> Result<bool> {
    Ok(db
        .prepare_cached(
            "SELECT 1 FROM session_repos r JOIN sessions s ON s.id = r.session_id \
             WHERE r.repo_id = ?1 AND s.status NOT IN ('done', 'failed', 'cancelled') LIMIT 1",
        )?
        .query_row([repo_id], |_| Ok(()))
        .optional()?
        .is_some())
}

/// Whether a permission request was answered; `None` when there is no such request.
pub(super) fn permission_resolved(
    db: &Connection,
    session_id: &str,
    request_id: &str,
) -> Result<Option<bool>> {
    query_optional(
        db,
        "SELECT resolved FROM permissions WHERE session_id = ?1 AND request_id = ?2",
        [session_id, request_id],
    )
}

/// The requests nobody answered yet, of one session or of all of them, oldest first.
pub(super) fn open_permissions(
    db: &Connection,
    session_id: Option<&str>,
) -> Result<Vec<OpenPermission>> {
    query_all(
        db,
        "SELECT session_id, request_id, agent_id, event_id FROM permissions \
         WHERE resolved = 0 AND (?1 IS NULL OR session_id = ?1) ORDER BY event_id",
        [session_id],
        |row| {
            Ok(OpenPermission {
                session_id: row.get(0)?,
                request_id: row.get(1)?,
                agent_id: row.get(2)?,
                event_id: row.get(3)?,
            })
        },
    )
}

pub(super) fn open_compactions(
    db: &Connection,
) -> Result<std::collections::BTreeMap<String, OpenCompaction>> {
    let rows = query_all(
        db,
        "SELECT r.session_id, e.id, r.agent_id FROM usage_observations r \
         JOIN events e ON e.session_id = r.session_id AND e.seq = r.seq \
         WHERE r.kind = 'requested' AND NOT EXISTS (\
             SELECT 1 FROM usage_observations o WHERE o.session_id = r.session_id \
             AND o.seq > r.seq AND o.kind IN ('completed', 'failed', 'requested'))",
        [],
        |row| {
            Ok((
                row.get(0)?,
                OpenCompaction {
                    event_id: row.get(1)?,
                    agent_id: row.get(2)?,
                },
            ))
        },
    )?;
    Ok(rows.into_iter().collect())
}

/// Byte offset of an event's line in its session log.
pub(super) fn log_offset(db: &Connection, session_id: &str, seq: u64) -> Result<Option<u64>> {
    Ok(db
        .prepare_cached("SELECT log_offset FROM events WHERE session_id = ?1 AND seq = ?2")?
        .query_row(params![session_id, seq as i64], |row| uint(row, 0))
        .optional()?)
}

/// Indexes one logged event and brings the projections up to date.
/// `offset..end` is the event's line in the log. Call inside a transaction.
pub(super) fn index_event(db: &Connection, event: &Event, offset: u64, end: u64) -> Result<()> {
    let (key, tool) = super::conversation::keys(event);
    db.prepare_cached(
        "INSERT INTO events (session_id, seq, id, agent_id, parent_id, kind, log_offset, ts, \
         label, conversation_key, tool_item_id, item_kind) \
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12)",
    )?
    .execute(params![
        event.session_id,
        event.seq as i64,
        event.id,
        event.agent_id,
        event.parent_id,
        kind(&event.body),
        offset as i64,
        event.ts,
        input_label(&event.body),
        key,
        tool,
        super::conversation::item_kind(event),
    ])?;
    project(db, event)?;
    db.prepare_cached(
        "UPDATE sessions SET head_seq = ?1, updated_at = ?2, log_len = ?3 WHERE id = ?4",
    )?
    .execute(params![
        event.seq as i64,
        event.ts,
        end as i64,
        event.session_id
    ])?;
    Ok(())
}

/// Brings the projections this event touches up to date: one call per kind.
fn project(db: &Connection, event: &Event) -> Result<()> {
    match &event.body {
        EventBody::SessionStatus { status, reason } => {
            index_session_status(db, event, *status, reason.as_deref())
        }
        EventBody::AgentSpawned { agent } => index_agent_spawned(db, event, agent),
        EventBody::AgentSession {
            native_session_id,
            model,
        } => index_agent_session(db, event, native_session_id, model.as_deref()),
        EventBody::RepoAttached { repo } => index_repo_attached(db, event, repo),
        EventBody::PermissionRequested { request } => {
            ask_opened(db, event, OPEN_PERMISSION, &request.id)?;
            db.prepare_cached(
                "UPDATE permissions SET tool_name = ?1 WHERE session_id = ?2 AND request_id = ?3",
            )?
            .execute(params![request.tool_name, event.session_id, request.id])?;
            Ok(())
        }
        EventBody::PermissionResolved {
            request_id,
            decision,
            ..
        } => {
            ask_answered(db, event, RESOLVE_PERMISSION, request_id)?;
            db.prepare_cached(
                "UPDATE permissions SET decision = ?1 WHERE session_id = ?2 AND request_id = ?3",
            )?
            .execute(params![wire_name(decision)?, event.session_id, request_id])?;
            Ok(())
        }
        EventBody::AgentStatus { status } => index_agent_status(db, event, *status),
        EventBody::Usage {
            cost_usd,
            tokens_in,
            tokens_out,
            cache_read,
            cache_write,
        } => index_usage(
            db,
            event,
            (*cost_usd, *tokens_in, *tokens_out),
            (*cache_read, *cache_write),
        ),
        // Opened or updated, the event carries the whole value: the newest wins.
        EventBody::PullRequestOpened { pull_request }
        | EventBody::PullRequestUpdated { pull_request } => {
            index_pull_request(db, event, pull_request)?;
            links::index_opened(db, event, pull_request)
        }
        EventBody::WorkLinked { link } => links::index_linked(db, event, link),
        EventBody::WorkUnlinked { item } => links::index_unlinked(db, event, item),
        EventBody::ItemStarted { item } => {
            note_output(db, event)?;
            index_item_started(db, event, item)
        }
        EventBody::ItemCompleted { item } => {
            note_output(db, event)?;
            index_item_completed(db, event, item)
        }
        EventBody::MessageSent { message } => index_message(db, event, message, true),
        EventBody::MessageReceived { message } => index_message(db, event, message, false),
        EventBody::QuestionAsked { question } => ask_opened(db, event, OPEN_QUESTION, &question.id),
        EventBody::QuestionAnswered { question_id, .. } => {
            ask_answered(db, event, ANSWER_QUESTION, question_id)
        }
        EventBody::FileChanged {
            session_repo_id,
            path,
            ..
        } => index_file_changed(db, event, session_repo_id.as_deref(), path),
        EventBody::WorkflowStarted {
            workflow_id,
            name,
            graph,
            budget_usd,
        } => index_workflow_started(db, event, (workflow_id, name), graph, *budget_usd),
        EventBody::WorkflowNode {
            node_id,
            phase: NodePhase::Started,
            ..
        } => index_node_started(db, event, node_id),
        EventBody::WorkflowNode {
            node_id,
            phase: NodePhase::Finished,
            port,
            outcome,
        } => index_node_finished(db, event, node_id, port.as_deref(), outcome.as_deref()),
        EventBody::WorkflowFinished { status, reason } => {
            index_workflow_finished(db, event, *status, reason.as_deref())
        }
        EventBody::SessionArchived { archived } => {
            db.prepare_cached("UPDATE sessions SET archived = ?1 WHERE id = ?2")?
                .execute(params![archived, event.session_id])?;
            Ok(())
        }
        EventBody::ModelChanged { model } => {
            db.prepare_cached("UPDATE sessions SET selected_model = ?1 WHERE id = ?2")?
                .execute(params![model, event.session_id])?;
            Ok(())
        }
        EventBody::EffortChanged { effort } => {
            let effort = effort.map(Effort::as_str);
            db.prepare_cached("UPDATE sessions SET effort = ?1 WHERE id = ?2")?
                .execute(params![effort, event.session_id])?;
            db.prepare_cached("UPDATE agents SET effort = ?1 WHERE id = ?2 AND session_id = ?3")?
                .execute(params![effort, event.agent_id, event.session_id])?;
            Ok(())
        }
        EventBody::AutoResumeChanged { enabled } => {
            db.prepare_cached("UPDATE sessions SET auto_resume = ?1 WHERE id = ?2")?
                .execute(params![enabled, event.session_id])?;
            Ok(())
        }
        EventBody::AdvisorChanged { enabled } => {
            db.prepare_cached("UPDATE sessions SET advisor = ?1 WHERE id = ?2")?
                .execute(params![enabled, event.session_id])?;
            Ok(())
        }
        EventBody::StepsSet { steps } => super::steps::index_steps_set(db, event, steps),
        EventBody::TodoChanged { todo, resumed } => {
            super::steps::index_todo_changed(db, event, todo, *resumed)
        }
        EventBody::SessionRenamed { title } => {
            db.prepare_cached("UPDATE sessions SET title = ?1 WHERE id = ?2")?
                .execute(params![title, event.session_id])?;
            Ok(())
        }
        EventBody::SessionPinned { pinned } => {
            db.prepare_cached("UPDATE sessions SET pinned = ?1 WHERE id = ?2")?
                .execute(params![pinned, event.session_id])?;
            Ok(())
        }
        EventBody::ContextUsage { used_tokens, .. } => {
            usage_observation(db, event, "context", Some(*used_tokens), None)
        }
        EventBody::Compaction { action, .. } => {
            usage_observation(db, event, &wire_name(action)?, None, None)
        }
        EventBody::ToolOutputMeasured {
            model_bytes,
            bound,
            reads_back,
            ..
        } => {
            let original = bound
                .as_ref()
                .filter(|b| {
                    b.kind == calin_proto::OutputBoundKind::Saved
                        && b.unit == calin_proto::SizeUnit::Bytes
                })
                .map(|b| b.full);
            let kind = if reads_back.is_some() {
                "tool_readback"
            } else {
                "tool_output"
            };
            usage_observation(db, event, kind, original, Some(*model_bytes))
        }
        EventBody::UserMessage { .. }
        | EventBody::IdleReturn { .. }
        | EventBody::InputQueued { .. }
        | EventBody::InputHanded { .. }
        | EventBody::InputWithdrawn { .. }
        | EventBody::ItemDelta { .. }
        | EventBody::PlanUpdated { .. }
        | EventBody::Limits { .. }
        | EventBody::AutoResumeArmed { .. }
        | EventBody::AttachmentsDeleted { .. }
        | EventBody::WorktreeRemoved { .. }
        | EventBody::WorktreeRestored { .. }
        | EventBody::BranchDeleted { .. }
        | EventBody::BuildFoldersFreed { .. }
        | EventBody::RepoCommandsProposed { .. }
        | EventBody::Error { .. }
        | EventBody::Ignored => Ok(()),
    }
}

fn index_session_status(
    db: &Connection,
    event: &Event,
    status: SessionStatus,
    reason: Option<&str>,
) -> Result<()> {
    record_session_status(db, event, status)?;
    let wait_reason = reason.filter(|_| status == SessionStatus::Waiting);
    db.prepare_cached("UPDATE sessions SET wait_reason = ?1 WHERE id = ?2")?
        .execute(params![wait_reason, event.session_id])?;
    // Whatever the session moved to, it is no longer the waiting it was in.
    db.prepare_cached(
        "UPDATE spans SET end_ts = ?1 \
         WHERE session_id = ?2 AND kind = 'waiting' AND end_ts IS NULL",
    )?
    .execute(params![event.ts, event.session_id])?;
    if status == SessionStatus::Waiting {
        open_wait(db, event, reason)?;
    }
    Ok(())
}

fn record_session_status(db: &Connection, event: &Event, status: SessionStatus) -> Result<()> {
    let name = wire_name(&status)?;
    db.prepare_cached("UPDATE sessions SET status = ?1 WHERE id = ?2")?
        .execute(params![name, event.session_id])?;
    db.prepare_cached(
        "INSERT OR REPLACE INTO session_states (session_id, seq, ts, status) \
         VALUES (?1, ?2, ?3, ?4)",
    )?
    .execute(params![event.session_id, event.seq as i64, event.ts, name])?;
    Ok(())
}

/// The waiting span of a session, in its lead's lane; none before it has a lead.
fn open_wait(db: &Connection, event: &Event, reason: Option<&str>) -> Result<()> {
    let Some(lead) = lead_agent(db, &event.session_id)? else {
        return Ok(());
    };
    let title = waiting_title(reason);
    open_span(db, event, "wait", &lead, "waiting", title, event.ts)
}

fn waiting_title(reason: Option<&str>) -> &'static str {
    match reason {
        Some(attention::WAITING_FOR_PERMISSION) => "Waiting for permission",
        Some(attention::WAITING_FOR_ANSWER) => "Waiting for an answer",
        Some(attention::WAITING_AT_GATE) => "Waiting at a gate",
        _ => "Waiting",
    }
}

fn index_agent_spawned(db: &Connection, event: &Event, agent: &Agent) -> Result<()> {
    let label = subagent_label(db, event, agent)?;
    insert_agent(db, event, agent, label.as_deref())?;
    agent_state(db, event, &agent.id, Some(agent.status), None)?;
    if is_lead(agent) {
        // A new lead takes the session over: the list shows what runs it.
        db.prepare_cached("UPDATE sessions SET runner = ?1, model = ?2 WHERE id = ?3")?
            .execute(params![agent.runner, agent.model, event.session_id])?;
    }
    open_first_turn(db, event, agent, label)
}

/// A subagent is described by the tool call that started it.
fn subagent_label(db: &Connection, event: &Event, agent: &Agent) -> Result<Option<String>> {
    match (agent.kind, &event.parent_id) {
        (AgentKind::Subagent, Some(started)) => {
            span_title(db, &event.session_id, &format!("tool:{started}"))
        }
        _ => Ok(None),
    }
}

fn insert_agent(db: &Connection, event: &Event, agent: &Agent, label: Option<&str>) -> Result<()> {
    db.prepare_cached(
        "INSERT OR REPLACE INTO agents (id, session_id, parent_agent_id, kind, role, \
         runner, model, status, cost_usd, tokens_in, tokens_out, spawned_seq, \
         native_session_id, spawned_ts, label, effort, team_role) \
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17)",
    )?
    .execute(params![
        agent.id,
        event.session_id,
        agent.parent_agent_id,
        wire_name(&agent.kind)?,
        agent.role,
        agent.runner,
        agent.model,
        wire_name(&agent.status)?,
        agent.cost_usd,
        agent.tokens_in as i64,
        agent.tokens_out as i64,
        event.seq as i64,
        agent.native_session_id,
        event.ts,
        label,
        agent.effort.map(Effort::as_str),
        agent.team_role,
    ])?;
    Ok(())
}

/// The turn an agent spawned at work starts with.
fn open_first_turn(
    db: &Connection,
    event: &Event,
    agent: &Agent,
    label: Option<String>,
) -> Result<()> {
    if agent_ended(agent.status) {
        return Ok(());
    }
    match agent.kind {
        // Its one turn: from its start to its end.
        AgentKind::Subagent => {
            let title = label.unwrap_or_else(|| agent.role.clone());
            open_turn(db, event, &agent.id, &title, event.ts)
        }
        AgentKind::Process => open_caused_turn(db, event, &agent.id),
    }
}

fn index_agent_session(
    db: &Connection,
    event: &Event,
    native_session_id: &str,
    model: Option<&str>,
) -> Result<()> {
    let Some(agent_id) = &event.agent_id else {
        return Ok(());
    };
    // A report without a model keeps the one already known.
    db.prepare_cached(
        "UPDATE agents SET native_session_id = ?1, model = COALESCE(?2, model) \
         WHERE id = ?3 AND session_id = ?4",
    )?
    .execute(params![
        native_session_id,
        model,
        agent_id,
        event.session_id
    ])?;
    // The lead's model, as its runner reports it, is the session's.
    db.prepare_cached(
        "UPDATE sessions SET model = COALESCE(?1, model) WHERE id = ?2 AND EXISTS \
         (SELECT 1 FROM agents WHERE id = ?3 AND session_id = ?2 AND kind = 'process' \
          AND role = 'lead' AND parent_agent_id IS NULL)",
    )?
    .execute(params![model, event.session_id, agent_id])?;
    Ok(())
}

/// The agent that runs a session: a process of its own, with no parent.
fn is_lead(agent: &Agent) -> bool {
    agent.kind == AgentKind::Process && agent.role == "lead" && agent.parent_agent_id.is_none()
}

fn index_repo_attached(db: &Connection, event: &Event, repo: &SessionRepo) -> Result<()> {
    // A repo attached again, from `read` to `write`, replaces its read row
    // and keeps its place in the repo set.
    db.prepare_cached(
        "INSERT OR REPLACE INTO session_repos (id, session_id, repo_id, name, mode, \
         path, branch, base_ref, is_primary, attached_seq, attached_ts) \
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, \
         COALESCE((SELECT attached_seq FROM session_repos \
                   WHERE session_id = ?2 AND repo_id = ?3 AND id != ?1), ?10), \
         COALESCE((SELECT attached_ts FROM session_repos \
                   WHERE session_id = ?2 AND repo_id = ?3 AND id != ?1), ?11))",
    )?
    .execute(params![
        repo.id,
        event.session_id,
        repo.repo_id,
        repo.name,
        wire_name(&repo.mode)?,
        repo.path,
        repo.branch,
        repo.base_ref,
        repo.primary,
        event.seq as i64,
        event.ts,
    ])?;
    db.prepare_cached(
        "DELETE FROM session_repos WHERE session_id = ?1 AND repo_id = ?2 AND id != ?3",
    )?
    .execute(params![event.session_id, repo.repo_id, repo.id])?;
    // The session's branch is the one of the first repo that has one.
    db.prepare_cached("UPDATE sessions SET branch = ?1 WHERE id = ?2 AND branch IS NULL")?
        .execute(params![repo.branch, event.session_id])?;
    Ok(())
}

const OPEN_PERMISSION: &str = "INSERT OR REPLACE INTO permissions (session_id, request_id, \
     agent_id, event_id, resolved) VALUES (?1, ?2, ?3, ?4, 0)";
const RESOLVE_PERMISSION: &str =
    "UPDATE permissions SET resolved = 1 WHERE session_id = ?1 AND request_id = ?2";
const OPEN_QUESTION: &str = "INSERT OR REPLACE INTO questions (session_id, question_id, \
     agent_id, event_id, answered) VALUES (?1, ?2, ?3, ?4, 0)";
const ANSWER_QUESTION: &str =
    "UPDATE questions SET answered = 1 WHERE session_id = ?1 AND question_id = ?2";

/// Records a permission request or a question, open until it is answered.
fn ask_opened(db: &Connection, event: &Event, insert: &str, ask_id: &str) -> Result<()> {
    db.prepare_cached(insert)?.execute(params![
        event.session_id,
        ask_id,
        event.agent_id,
        event.id
    ])?;
    Ok(())
}

/// Marks a permission request or a question as answered.
fn ask_answered(db: &Connection, event: &Event, update: &str, ask_id: &str) -> Result<()> {
    db.prepare_cached(update)?
        .execute(params![event.session_id, ask_id])?;
    Ok(())
}

fn index_agent_status(db: &Connection, event: &Event, status: AgentStatus) -> Result<()> {
    let Some(agent_id) = &event.agent_id else {
        return Ok(());
    };
    db.prepare_cached("UPDATE agents SET status = ?1 WHERE id = ?2 AND session_id = ?3")?
        .execute(params![wire_name(&status)?, agent_id, event.session_id])?;
    agent_state(db, event, agent_id, Some(status), None)?;
    follow_turn(db, event, agent_id, status)
}

/// The lead's `running` opens a turn; any other status ends the one in
/// progress (the semantics of `TimelineSpan`).
fn follow_turn(db: &Connection, event: &Event, agent_id: &str, status: AgentStatus) -> Result<()> {
    if status == AgentStatus::Running {
        open_caused_turn(db, event, agent_id)?;
    } else if status != AgentStatus::Starting {
        close_turn(db, event, agent_id)?;
    }
    Ok(())
}

fn usage_observation(
    db: &Connection,
    event: &Event,
    kind: &str,
    value: Option<u64>,
    secondary: Option<u64>,
) -> Result<()> {
    db.prepare_cached(
        "INSERT OR REPLACE INTO usage_observations (session_id, seq, ts, agent_id, kind, value, secondary) \
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)"
    )?.execute(params![event.session_id, event.seq as i64, event.ts, event.agent_id, kind,
        value.and_then(|n| i64::try_from(n).ok()), secondary.and_then(|n| i64::try_from(n).ok())])?;
    Ok(())
}

type Counters = (f64, u64, u64);
type CacheCounters = (Option<u64>, Option<u64>);

fn index_usage(
    db: &Connection,
    event: &Event,
    reading: Counters,
    cache: CacheCounters,
) -> Result<()> {
    let Some(agent_id) = &event.agent_id else {
        return Ok(());
    };
    let totals = insert_usage_delta(db, event, agent_id, reading, cache)?;
    db.prepare_cached(
        "UPDATE agents SET cost_usd = ?1, tokens_in = ?2, tokens_out = ?3 \
         WHERE id = ?4 AND session_id = ?5",
    )?
    .execute(params![
        totals.0,
        totals.1 as i64,
        totals.2 as i64,
        agent_id,
        event.session_id
    ])?;
    agent_state(db, event, agent_id, None, Some(totals))
}

fn index_pull_request(db: &Connection, event: &Event, pull_request: &PullRequest) -> Result<()> {
    db.prepare_cached(
        "INSERT OR REPLACE INTO pull_requests (session_repo_id, session_id, number, \
         url, title, state, checks, review, updated_at) \
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)",
    )?
    .execute(params![
        pull_request.session_repo_id,
        event.session_id,
        pull_request.number,
        pull_request.url,
        pull_request.title,
        wire_name(&pull_request.state)?,
        wire_name(&pull_request.checks)?,
        wire_name(&pull_request.review)?,
        pull_request.updated_at,
    ])?;
    Ok(())
}

/// An item that starts or ends is output of the agent that emitted it.
fn note_output(db: &Connection, event: &Event) -> Result<()> {
    db.prepare_cached("UPDATE agents SET last_output_ts = ?1 WHERE id = ?2 AND session_id = ?3")?
        .execute(params![event.ts, event.agent_id, event.session_id])?;
    Ok(())
}

/// A tool call is a span in the lane of the agent that made it. The
/// orchestrator's own (a setup command) has no lane.
fn index_item_started(db: &Connection, event: &Event, item: &Item) -> Result<()> {
    let (
        ItemContent::Tool {
            title, tool_kind, ..
        },
        Some(agent_id),
    ) = (&item.content, &event.agent_id)
    else {
        return Ok(());
    };
    open_span(db, event, "tool", agent_id, "tool", title, event.ts)?;
    db.prepare_cached(
        "UPDATE spans SET tool_kind = ?1, status = ?2, item_id = ?3 \
         WHERE session_id = ?4 AND id = ?5",
    )?
    .execute(params![
        wire_name(tool_kind)?,
        wire_name(&item.status)?,
        item.id,
        event.session_id,
        format!("tool:{}", event.id),
    ])?;
    Ok(())
}

fn index_item_completed(db: &Connection, event: &Event, item: &Item) -> Result<()> {
    let ItemContent::Tool { title, .. } = &item.content else {
        return Ok(());
    };
    db.prepare_cached(
        "UPDATE spans SET end_ts = ?1, status = ?2, title = ?3 \
         WHERE session_id = ?4 AND item_id = ?5 AND end_ts IS NULL",
    )?
    .execute(params![
        event.ts,
        wire_name(&item.status)?,
        title,
        event.session_id,
        item.id,
    ])?;
    Ok(())
}

fn index_file_changed(
    db: &Connection,
    event: &Event,
    session_repo_id: Option<&str>,
    path: &str,
) -> Result<()> {
    db.prepare_cached(
        "INSERT OR REPLACE INTO file_changes (session_id, seq, agent_id, \
         session_repo_id, path, ts) VALUES (?1, ?2, ?3, ?4, ?5, ?6)",
    )?
    .execute(params![
        event.session_id,
        event.seq as i64,
        event.agent_id,
        session_repo_id,
        path,
        event.ts,
    ])?;
    Ok(())
}

/// `workflow`: the workflow's id and name.
fn index_workflow_started(
    db: &Connection,
    event: &Event,
    workflow: (&str, &str),
    graph: &WorkflowGraph,
    budget_usd: Option<f64>,
) -> Result<()> {
    // A session runs one workflow; a second start would replace it whole.
    for table in ["workflow_nodes", "workflow_edges"] {
        db.prepare_cached(&format!("DELETE FROM {table} WHERE session_id = ?1"))?
            .execute([&event.session_id])?;
    }
    db.prepare_cached(
        "INSERT OR REPLACE INTO workflow_runs (session_id, workflow_id, name, graph, \
         budget_usd, status, reason) VALUES (?1, ?2, ?3, ?4, ?5, ?6, NULL)",
    )?
    .execute(params![
        event.session_id,
        workflow.0,
        workflow.1,
        serde_json::to_string(graph)?,
        budget_usd,
        wire_name(&WorkflowStatus::Running)?,
    ])?;
    insert_workflow_nodes(db, event, graph)
}

fn insert_workflow_nodes(db: &Connection, event: &Event, graph: &WorkflowGraph) -> Result<()> {
    let mut insert = db.prepare_cached(
        "INSERT INTO workflow_nodes (session_id, position, node_id, is_loop, max, \
         state, runs) VALUES (?1, ?2, ?3, ?4, ?5, ?6, 0)",
    )?;
    for (position, node) in graph.nodes.iter().enumerate() {
        insert.execute(params![
            event.session_id,
            position as i64,
            node.id,
            node.kind == "loop",
            loop_max(node),
            wire_name(&NodeRunState::Idle)?,
        ])?;
    }
    Ok(())
}

fn index_node_started(db: &Connection, event: &Event, node_id: &str) -> Result<()> {
    db.prepare_cached(
        "UPDATE workflow_nodes SET state = ?1, runs = runs + 1 \
         WHERE session_id = ?2 AND node_id = ?3",
    )?
    .execute(params![
        wire_name(&NodeRunState::Active)?,
        event.session_id,
        node_id
    ])?;
    Ok(())
}

fn index_node_finished(
    db: &Connection,
    event: &Event,
    node_id: &str,
    port: Option<&str>,
    outcome: Option<&str>,
) -> Result<()> {
    // A node cut short finishes without a port and keeps its last one.
    db.prepare_cached(
        "UPDATE workflow_nodes SET state = ?1, last_port = COALESCE(?2, last_port), \
         outcome = ?3 WHERE session_id = ?4 AND node_id = ?5",
    )?
    .execute(params![
        wire_name(&NodeRunState::Finished)?,
        port,
        outcome,
        event.session_id,
        node_id
    ])?;
    let Some(edge) = wired_edge(db, &event.session_id, node_id, port)? else {
        return Ok(());
    };
    db.prepare_cached(
        "INSERT OR REPLACE INTO workflow_edges (session_id, seq, from_node, port, \
         to_node) VALUES (?1, ?2, ?3, ?4, ?5)",
    )?
    .execute(params![
        event.session_id,
        event.seq as i64,
        edge.from,
        edge.port,
        edge.to
    ])?;
    Ok(())
}

/// The edge of the run's graph that leaves `node_id` through `port`, if one does.
fn wired_edge(
    db: &Connection,
    session_id: &str,
    node_id: &str,
    port: Option<&str>,
) -> Result<Option<WorkflowEdge>> {
    let Some(port) = port else {
        return Ok(None);
    };
    let Some(graph) = workflow_graph(db, session_id)? else {
        return Ok(None);
    };
    let wired = |edge: &WorkflowEdge| edge.from == node_id && edge.port == port;
    Ok(graph.edges.into_iter().find(wired))
}

fn index_workflow_finished(
    db: &Connection,
    event: &Event,
    status: WorkflowStatus,
    reason: Option<&str>,
) -> Result<()> {
    db.prepare_cached("UPDATE workflow_runs SET status = ?1, reason = ?2 WHERE session_id = ?3")?
        .execute(params![wire_name(&status)?, reason, event.session_id])?;
    // Nothing is at work in a run that is over.
    db.prepare_cached("UPDATE workflow_nodes SET state = ?1 WHERE session_id = ?2 AND state = ?3")?
        .execute(params![
            wire_name(&NodeRunState::Finished)?,
            event.session_id,
            wire_name(&NodeRunState::Active)?
        ])?;
    Ok(())
}

/// What the agent's newest usage event before `seq` said.
fn last_report(
    db: &Connection,
    session_id: &str,
    agent_id: &str,
    seq: i64,
) -> Result<Option<(Counters, CacheCounters)>> {
    let report = db
        .prepare_cached(
            "SELECT reported_cost, reported_in, reported_out, reported_read, reported_write \
         FROM usage WHERE session_id = ?1 AND agent_id = ?2 AND seq < ?3 ORDER BY seq DESC LIMIT 1",
        )?
        .query_row(params![session_id, agent_id, seq], |row| {
            Ok((
                totals_from_row(row)?,
                (optional_uint(row, 3)?, optional_uint(row, 4)?),
            ))
        })
        .optional()?;
    Ok(report)
}

/// The token totals the agent last reported; zero before its first report.
pub(super) fn reported_tokens(
    db: &Connection,
    session_id: &str,
    agent_id: &str,
) -> Result<TokenTotals> {
    let ((_, input, output), (cache_read, cache_write)) =
        last_report(db, session_id, agent_id, i64::MAX)?.unwrap_or_default();
    Ok(TokenTotals {
        input,
        output,
        cache_read,
        cache_write,
    })
}

fn insert_usage_delta(
    db: &Connection,
    event: &Event,
    agent_id: &str,
    now: Counters,
    cache: CacheCounters,
) -> Result<Counters> {
    let (lifetime, runner, model) = totals_before(db, event, agent_id)?;
    let (before, prior_cache) =
        last_report(db, &event.session_id, agent_id, event.seq as i64)?.unwrap_or_default();
    let reset = counter_reset(before, now);
    let (cost, tokens_in, tokens_out) = usage_delta(before, now);
    let component = |value: Option<u64>, prior: Option<u64>| {
        let base = if reset || before.1 == 0 { 0 } else { prior? };
        value?.checked_sub(base).filter(|v| *v <= tokens_in)
    };
    db.prepare_cached(
        "INSERT OR REPLACE INTO usage (session_id, seq, agent_id, ts, runner, model, cost_usd, \
         tokens_in, tokens_out, reported_cost, reported_in, reported_out, reported_read, \
         reported_write, cache_read, cache_write, counter_reset) \
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17)",
    )?
    .execute(params![
        event.session_id,
        event.seq as i64,
        agent_id,
        event.ts,
        runner,
        model,
        cost,
        tokens_in as i64,
        tokens_out as i64,
        now.0,
        now.1 as i64,
        now.2 as i64,
        cache.0.map(|n| n as i64),
        cache.1.map(|n| n as i64),
        component(cache.0, prior_cache.0).map(|n| n as i64),
        component(cache.1, prior_cache.1).map(|n| n as i64),
        reset,
    ])?;
    Ok((
        lifetime.0 + cost,
        lifetime.1 + tokens_in,
        lifetime.2 + tokens_out,
    ))
}

/// An agent's totals before this event, with the runner and the model it has.
type KnownTotals = (Counters, String, Option<String>);

fn totals_before(db: &Connection, event: &Event, agent_id: &str) -> Result<KnownTotals> {
    let known = db
        .prepare_cached(
            "SELECT cost_usd, tokens_in, tokens_out, runner, model FROM agents \
             WHERE id = ?1 AND session_id = ?2",
        )?
        .query_row([agent_id, &event.session_id], known_totals_from_row)
        .optional()?;
    if let Some(known) = known {
        return Ok(known);
    }
    // An agent the log never announced, on the session's runner: it has
    // what it last reported, or nothing before its first report.
    let before = db
        .prepare_cached(
            "SELECT cost_usd, tokens_in, tokens_out FROM agent_states \
             WHERE session_id = ?1 AND agent_id = ?2 AND cost_usd IS NOT NULL \
             ORDER BY seq DESC LIMIT 1",
        )?
        .query_row([&event.session_id, agent_id], totals_from_row)
        .optional()?;
    let runner: Option<String> = query_optional(
        db,
        "SELECT runner FROM sessions WHERE id = ?1",
        [&event.session_id],
    )?;
    Ok((
        before.unwrap_or((0.0, 0, 0)),
        runner.unwrap_or_default(),
        None,
    ))
}

fn known_totals_from_row(row: &Row<'_>) -> rusqlite::Result<KnownTotals> {
    Ok((totals_from_row(row)?, row.get(3)?, row.get(4)?))
}

/// Cost and tokens in the first three columns.
fn totals_from_row(row: &Row<'_>) -> rusqlite::Result<(f64, u64, u64)> {
    let tokens_in: i64 = row.get(1)?;
    let tokens_out: i64 = row.get(2)?;
    Ok((
        row.get(0)?,
        tokens_in.max(0) as u64,
        tokens_out.max(0) as u64,
    ))
}

fn counter_reset(before: Counters, now: Counters) -> bool {
    // Cost is a float the CLI rounds; a hair below is not a restart.
    const COST_EPSILON: f64 = 1e-9;
    now.0 < before.0 - COST_EPSILON || now.1 < before.1 || now.2 < before.2
}

pub(super) fn usage_delta(before: Counters, now: Counters) -> Counters {
    if counter_reset(before, now) {
        (now.0.max(0.0), now.1, now.2)
    } else {
        (
            (now.0 - before.0).max(0.0),
            now.1 - before.1,
            now.2 - before.2,
        )
    }
}

/// The first line of an event that can start a turn; `None` for any other.
fn input_label(body: &EventBody) -> Option<String> {
    let text = match body {
        EventBody::UserMessage { text, .. } => text,
        EventBody::MessageReceived { message } => &message.body,
        EventBody::QuestionAnswered { answer, .. } => answer,
        // A workflow's agent node starts a turn on its prompt, whose first
        // line is what the node says it started with.
        EventBody::WorkflowNode {
            phase: NodePhase::Started,
            outcome: Some(line),
            ..
        } => line,
        _ => return None,
    };
    Some(excerpt(text)).filter(|label| !label.is_empty())
}

/// True once the agent is gone for good: done, failed or stopped.
pub(crate) fn agent_ended(status: AgentStatus) -> bool {
    matches!(
        status,
        AgentStatus::Done | AgentStatus::Failed | AgentStatus::Stopped
    )
}

/// The session's lead: its first agent with a process of its own.
fn lead_agent(db: &Connection, session_id: &str) -> Result<Option<String>> {
    query_optional(
        db,
        "SELECT id FROM agents WHERE session_id = ?1 AND kind = 'process' \
         ORDER BY spawned_seq, id LIMIT 1",
        [session_id],
    )
}

fn span_title(db: &Connection, session_id: &str, span_id: &str) -> Result<Option<String>> {
    query_optional(
        db,
        "SELECT title FROM spans WHERE session_id = ?1 AND id = ?2",
        [session_id, span_id],
    )
}

/// Opens a span named after the event that opens it.
fn open_span(
    db: &Connection,
    event: &Event,
    prefix: &str,
    agent_id: &str,
    kind: &str,
    title: &str,
    start_ts: i64,
) -> Result<()> {
    db.prepare_cached(
        "INSERT OR REPLACE INTO spans (session_id, id, agent_id, kind, title, start_ts, seq) \
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)",
    )?
    .execute(params![
        event.session_id,
        format!("{prefix}:{}", event.id),
        agent_id,
        kind,
        title,
        start_ts,
        event.seq as i64,
    ])?;
    Ok(())
}

/// Opens a turn of `agent_id` at `start_ts`, or where its previous turn
/// ended when that is later: the input of a turn may have waited for it.
fn open_turn(
    db: &Connection,
    event: &Event,
    agent_id: &str,
    title: &str,
    start_ts: i64,
) -> Result<()> {
    // A turn the log never closed ends where the next one begins.
    close_turn(db, event, agent_id)?;
    let previous_end: Option<i64> = db
        .prepare_cached(
            "SELECT MAX(end_ts) FROM spans \
             WHERE session_id = ?1 AND id >= 'turn:' AND id < 'turn;' AND agent_id = ?2",
        )?
        .query_row([&event.session_id, agent_id], |row| row.get(0))?;
    let start_ts = start_ts.max(previous_end.unwrap_or(start_ts)).min(event.ts);
    open_span(db, event, "turn", agent_id, "turn", title, start_ts)
}

/// Opens the turn this event starts for a process agent: from the input
/// that caused it (the event's parent), titled with that input's first line.
fn open_caused_turn(db: &Connection, event: &Event, agent_id: &str) -> Result<()> {
    let cause: Option<(i64, Option<String>)> = match &event.parent_id {
        Some(parent) => db
            .prepare_cached("SELECT ts, label FROM events WHERE id = ?1 AND session_id = ?2")?
            .query_row([parent, &event.session_id], |row| {
                Ok((row.get(0)?, row.get(1)?))
            })
            .optional()?,
        None => None,
    };
    let (start_ts, label) = cause.unwrap_or((event.ts, None));
    let title = label.unwrap_or_else(|| "Turn".to_owned());
    open_turn(db, event, agent_id, &title, start_ts)
}

/// Ends the agent's turn, and the tool calls it never completed with it.
fn close_turn(db: &Connection, event: &Event, agent_id: &str) -> Result<()> {
    db.prepare_cached(
        "UPDATE spans SET end_ts = ?1 \
         WHERE session_id = ?2 AND kind = 'turn' AND agent_id = ?3 AND end_ts IS NULL",
    )?
    .execute(params![event.ts, event.session_id, agent_id])?;
    db.prepare_cached(
        "UPDATE spans SET end_ts = ?1, \
         status = CASE status WHEN 'running' THEN 'failed' ELSE status END \
         WHERE session_id = ?2 AND kind = 'tool' AND agent_id = ?3 AND end_ts IS NULL",
    )?
    .execute(params![event.ts, event.session_id, agent_id])?;
    Ok(())
}

/// Records what changed about an agent with this event.
fn agent_state(
    db: &Connection,
    event: &Event,
    agent_id: &str,
    status: Option<AgentStatus>,
    totals: Option<(f64, u64, u64)>,
) -> Result<()> {
    let status = status.as_ref().map(wire_name).transpose()?;
    db.prepare_cached(
        "INSERT OR REPLACE INTO agent_states (session_id, seq, agent_id, ts, status, cost_usd, \
         tokens_in, tokens_out) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)",
    )?
    .execute(params![
        event.session_id,
        event.seq as i64,
        agent_id,
        event.ts,
        status,
        totals.map(|totals| totals.0),
        totals.map(|totals| totals.1 as i64),
        totals.map(|totals| totals.2 as i64),
    ])?;
    Ok(())
}

fn index_message(db: &Connection, event: &Event, message: &AgentMessage, sent: bool) -> Result<()> {
    db.prepare_cached(
        "INSERT OR REPLACE INTO messages (session_id, seq, id, sent, kind, from_session_id, \
         from_agent_id, to_session_id, to_agent_id, label, ts, event_id) \
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12)",
    )?
    .execute(params![
        event.session_id,
        event.seq as i64,
        message.id,
        sent,
        wire_name(&message.kind)?,
        message.from_session_id,
        message.from_agent_id,
        message.to_session_id,
        message.to_agent_id,
        excerpt(&message.body),
        event.ts,
        event.id,
    ])?;
    Ok(())
}

/// Whether a question was answered; `None` when there is no such question.
pub(super) fn question_answered(
    db: &Connection,
    session_id: &str,
    question_id: &str,
) -> Result<Option<bool>> {
    query_optional(
        db,
        "SELECT answered FROM questions WHERE session_id = ?1 AND question_id = ?2",
        [session_id, question_id],
    )
}

/// The questions nobody answered yet, of one session or of all of them, oldest first.
pub(super) fn open_questions(
    db: &Connection,
    session_id: Option<&str>,
) -> Result<Vec<OpenQuestion>> {
    query_all(
        db,
        "SELECT session_id, question_id, agent_id, event_id FROM questions \
         WHERE answered = 0 AND (?1 IS NULL OR session_id = ?1) ORDER BY event_id",
        [session_id],
        |row| {
            Ok(OpenQuestion {
                session_id: row.get(0)?,
                question_id: row.get(1)?,
                agent_id: row.get(2)?,
                event_id: row.get(3)?,
            })
        },
    )
}

/// The graph a session's run started with; `None` when it runs no workflow.
fn workflow_graph(db: &Connection, session_id: &str) -> Result<Option<WorkflowGraph>> {
    let json: Option<String> = query_optional(
        db,
        "SELECT graph FROM workflow_runs WHERE session_id = ?1",
        [session_id],
    )?;
    Ok(match json {
        Some(json) => Some(serde_json::from_str(&json)?),
        None => None,
    })
}

/// What every agent of the tree `session_id` belongs to has cost so far.
pub(super) fn tree_usage(db: &Connection, session_id: &str) -> Result<SessionUsage> {
    Ok(db
        .prepare_cached(
            "SELECT COALESCE(SUM(a.cost_usd), 0.0), COALESCE(SUM(a.tokens_in + a.tokens_out), 0) \
             FROM agents a JOIN sessions s ON s.id = a.session_id \
             WHERE s.root_session_id = (SELECT root_session_id FROM sessions WHERE id = ?1)",
        )?
        .query_row([session_id], |row| {
            Ok(SessionUsage {
                cost_usd: row.get(0)?,
                tokens: uint(row, 1)?,
            })
        })?)
}

/// The session's workflow run as its events left it, with what the tree
/// has cost. `None` for a session without a run.
pub(super) fn workflow_run(db: &Connection, session_id: &str) -> Result<Option<WorkflowRun>> {
    let run = db
        .prepare_cached(
            "SELECT workflow_id, name, graph, budget_usd, status, reason FROM workflow_runs \
             WHERE session_id = ?1",
        )?
        .query_row([session_id], run_from_row)
        .optional()?;
    let Some(run) = run else {
        return Ok(None);
    };
    let nodes = query_all(
        db,
        "SELECT node_id, state, runs, last_port, outcome, is_loop, max FROM workflow_nodes \
         WHERE session_id = ?1 ORDER BY position",
        [session_id],
        node_run_from_row,
    )?;
    let taken = query_all(
        db,
        "SELECT from_node, port, to_node FROM workflow_edges WHERE session_id = ?1 ORDER BY seq",
        [session_id],
        edge_from_row,
    )?;
    Ok(Some(WorkflowRun {
        workflow_id: run.workflow_id,
        name: run.name,
        graph: serde_json::from_str(&run.graph)?,
        nodes,
        taken,
        status: run.status,
        reason: run.reason,
        budget_usd: run.budget_usd,
        cost_usd: tree_usage(db, session_id)?.cost_usd,
    }))
}

/// A `workflow_runs` row; the graph is still JSON.
struct RunRow {
    workflow_id: String,
    name: String,
    graph: String,
    budget_usd: Option<f64>,
    status: WorkflowStatus,
    reason: Option<String>,
}

fn run_from_row(row: &Row<'_>) -> rusqlite::Result<RunRow> {
    Ok(RunRow {
        workflow_id: row.get(0)?,
        name: row.get(1)?,
        graph: row.get(2)?,
        budget_usd: row.get(3)?,
        status: from_wire_name(row, 4)?,
        reason: row.get(5)?,
    })
}

fn node_run_from_row(row: &Row<'_>) -> rusqlite::Result<WorkflowNodeRun> {
    let runs: u32 = row.get(2)?;
    let max: Option<u32> = row.get(6)?;
    // A loop counts its entries up to its limit (spec section 3).
    let iteration = row
        .get::<_, bool>(5)?
        .then(|| max.map_or(runs, |max| runs.min(max)));
    Ok(WorkflowNodeRun {
        id: row.get(0)?,
        state: from_wire_name(row, 1)?,
        runs,
        last_port: row.get(3)?,
        outcome: row.get(4)?,
        iteration,
        max,
    })
}

fn edge_from_row(row: &Row<'_>) -> rusqlite::Result<WorkflowEdge> {
    Ok(WorkflowEdge {
        from: row.get(0)?,
        port: row.get(1)?,
        to: row.get(2)?,
    })
}

/// The event's `type` tag, as it appears on the wire.
pub(super) fn kind(body: &EventBody) -> &'static str {
    match body {
        EventBody::SessionStatus { .. } => "session_status",
        EventBody::UserMessage { .. } => "user_message",
        EventBody::InputQueued { .. } => "input_queued",
        EventBody::InputHanded { .. } => "input_handed",
        EventBody::InputWithdrawn { .. } => "input_withdrawn",
        EventBody::AgentSpawned { .. } => "agent_spawned",
        EventBody::AgentStatus { .. } => "agent_status",
        EventBody::AgentSession { .. } => "agent_session",
        EventBody::ItemStarted { .. } => "item_started",
        EventBody::ItemDelta { .. } => "item_delta",
        EventBody::ItemCompleted { .. } => "item_completed",
        EventBody::PlanUpdated { .. } => "plan_updated",
        EventBody::Usage { .. } => "usage",
        EventBody::ContextUsage { .. } => "context_usage",
        EventBody::Compaction { .. } => "compaction",
        EventBody::IdleReturn { .. } => "idle_return",
        EventBody::ToolOutputMeasured { .. } => "tool_output_measured",
        EventBody::RepoAttached { .. } => "repo_attached",
        EventBody::PermissionRequested { .. } => "permission_requested",
        EventBody::PermissionResolved { .. } => "permission_resolved",
        EventBody::FileChanged { .. } => "file_changed",
        EventBody::PullRequestOpened { .. } => "pull_request_opened",
        EventBody::PullRequestUpdated { .. } => "pull_request_updated",
        EventBody::WorkLinked { .. } => "work_linked",
        EventBody::WorkUnlinked { .. } => "work_unlinked",
        EventBody::MessageSent { .. } => "message_sent",
        EventBody::MessageReceived { .. } => "message_received",
        EventBody::QuestionAsked { .. } => "question_asked",
        EventBody::QuestionAnswered { .. } => "question_answered",
        EventBody::WorkflowStarted { .. } => "workflow_started",
        EventBody::WorkflowNode { .. } => "workflow_node",
        EventBody::WorkflowFinished { .. } => "workflow_finished",
        EventBody::Limits { .. } => "limits",
        EventBody::SessionArchived { .. } => "session_archived",
        EventBody::SessionPinned { .. } => "session_pinned",
        EventBody::SessionRenamed { .. } => "session_renamed",
        EventBody::StepsSet { .. } => "steps_set",
        EventBody::TodoChanged { .. } => "todo_changed",
        EventBody::ModelChanged { .. } => "model_changed",
        EventBody::EffortChanged { .. } => "effort_changed",
        EventBody::AutoResumeChanged { .. } => "auto_resume_changed",
        EventBody::AdvisorChanged { .. } => "advisor_changed",
        EventBody::AutoResumeArmed { .. } => "auto_resume_armed",
        EventBody::Ignored => "ignored",
        EventBody::AttachmentsDeleted { .. } => "attachments_deleted",
        EventBody::WorktreeRemoved { .. } => "worktree_removed",
        EventBody::WorktreeRestored { .. } => "worktree_restored",
        EventBody::BranchDeleted { .. } => "branch_deleted",
        EventBody::BuildFoldersFreed { .. } => "build_folders_freed",
        EventBody::RepoCommandsProposed { .. } => "repo_commands_proposed",
        EventBody::Error { .. } => "error",
    }
}

/// A unit enum's wire name, so the index and the log spell statuses alike.
pub(super) fn wire_name<T: Serialize>(value: &T) -> Result<String> {
    match serde_json::to_value(value)? {
        serde_json::Value::String(name) => Ok(name),
        other => Ok(other.to_string()),
    }
}

pub(super) fn from_wire_name<T: DeserializeOwned>(
    row: &Row<'_>,
    index: usize,
) -> rusqlite::Result<T> {
    let name: String = row.get(index)?;
    parse_wire_name(name, index)
}

/// Like [`from_wire_name`], for a column that may be NULL.
pub(super) fn from_optional_wire_name<T: DeserializeOwned>(
    row: &Row<'_>,
    index: usize,
) -> rusqlite::Result<Option<T>> {
    let name: Option<String> = row.get(index)?;
    name.map(|name| parse_wire_name(name, index)).transpose()
}

fn parse_wire_name<T: DeserializeOwned>(name: String, index: usize) -> rusqlite::Result<T> {
    serde_json::from_value(serde_json::Value::String(name))
        .map_err(|err| rusqlite::Error::FromSqlConversionFailure(index, Type::Text, Box::new(err)))
}

pub(super) fn optional_uint(row: &Row<'_>, index: usize) -> rusqlite::Result<Option<u64>> {
    row.get::<_, Option<i64>>(index)?
        .map(|value| {
            u64::try_from(value).map_err(|_| rusqlite::Error::IntegralValueOutOfRange(index, value))
        })
        .transpose()
}

pub(super) fn uint(row: &Row<'_>, index: usize) -> rusqlite::Result<u64> {
    let value: i64 = row.get(index)?;
    u64::try_from(value).map_err(|_| rusqlite::Error::IntegralValueOutOfRange(index, value))
}

/// The first column of the row `sql` finds; `None` when it finds none.
pub(super) fn query_optional<T: FromSql>(
    db: &Connection,
    sql: &str,
    params: impl Params,
) -> Result<Option<T>> {
    Ok(db
        .prepare_cached(sql)?
        .query_row(params, |row| row.get(0))
        .optional()?)
}

/// Every row `sql` finds, each read by `from_row`.
pub(super) fn query_all<T>(
    db: &Connection,
    sql: &str,
    params: impl Params,
    from_row: impl FnMut(&Row<'_>) -> rusqlite::Result<T>,
) -> Result<Vec<T>> {
    let mut statement = db.prepare_cached(sql)?;
    let rows = statement
        .query_map(params, from_row)?
        .collect::<rusqlite::Result<_>>()?;
    Ok(rows)
}

fn session_from_row(row: &Row<'_>) -> rusqlite::Result<Session> {
    Ok(Session {
        id: row.get(0)?,
        title: row.get(1)?,
        prompt: row.get(2)?,
        status: from_wire_name(row, 3)?,
        runner: row.get(4)?,
        branch: row.get(5)?,
        parent_session_id: row.get(6)?,
        root_session_id: row.get(7)?,
        head_seq: uint(row, 8)?,
        created_at: row.get(9)?,
        updated_at: row.get(10)?,
        permission_mode: from_wire_name(row, 11)?,
        workflow: row.get(12)?,
        issue: from_json(row, 13)?,
        automation_id: row.get(14)?,
        model: row.get(15)?,
        selected_model: row.get(28)?,
        archived: row.get(16)?,
        pinned: row.get(22)?,
        effort: from_optional_wire_name(row, 23)?,
        role: row.get(24)?,
        auto_resume: row.get(25)?,
        advisor: row.get(26)?,
        active_time: None,
        imported: None,
        // From `session_repos`: the callers fill it in.
        attached_repos: Vec::new(),
        pull_requests: Vec::new(),
        linked_issues: Vec::new(),
        linked_pull_requests: Vec::new(),
        usage: Some(SessionUsage {
            cost_usd: row.get(17)?,
            tokens: uint(row, 18)?,
        }),
        attention: Some(attention::own(
            from_wire_name(row, 3)?,
            row.get::<_, Option<String>>(19)?.as_deref(),
            attention::Open {
                question: row.get(20)?,
                permission: row.get(21)?,
                background: row.get(27)?,
            },
        )),
    })
}

/// A column that holds a value as JSON, or NULL.
pub(super) fn from_json<T: DeserializeOwned>(
    row: &Row<'_>,
    index: usize,
) -> rusqlite::Result<Option<T>> {
    let Some(json) = row.get::<_, Option<String>>(index)? else {
        return Ok(None);
    };
    serde_json::from_str(&json)
        .map(Some)
        .map_err(|err| rusqlite::Error::FromSqlConversionFailure(index, Type::Text, Box::new(err)))
}

/// An agent from the first columns of a row, in the order of `AGENT_COLUMNS`.
pub(super) fn agent_from_row(row: &Row<'_>) -> rusqlite::Result<Agent> {
    Ok(Agent {
        id: row.get(0)?,
        session_id: row.get(1)?,
        parent_agent_id: row.get(2)?,
        kind: from_wire_name(row, 3)?,
        role: row.get(4)?,
        runner: row.get(5)?,
        model: row.get(6)?,
        status: from_wire_name(row, 7)?,
        cost_usd: row.get(8)?,
        tokens_in: uint(row, 9)?,
        tokens_out: uint(row, 10)?,
        native_session_id: row.get(11)?,
        effort: from_optional_wire_name(row, 12)?,
        team_role: row.get(13)?,
    })
}

fn repo_from_row(row: &Row<'_>) -> rusqlite::Result<SessionRepo> {
    Ok(SessionRepo {
        id: row.get(0)?,
        session_id: row.get(1)?,
        repo_id: row.get(2)?,
        name: row.get(3)?,
        mode: from_wire_name(row, 4)?,
        path: row.get(5)?,
        branch: row.get(6)?,
        base_ref: row.get(7)?,
        primary: row.get(8)?,
    })
}

#[cfg(test)]
mod tests {
    use calin_proto::{AgentStatus, SessionStatus};

    use super::*;

    #[test]
    fn enums_are_stored_under_their_wire_names() {
        assert_eq!(wire_name(&SessionStatus::Review).unwrap(), "review");
        assert_eq!(wire_name(&AgentStatus::Idle).unwrap(), "idle");
    }

    fn pull_request() -> PullRequest {
        PullRequest {
            session_repo_id: "r".into(),
            number: 1,
            url: "https://example.invalid/x/pull/1".into(),
            title: "t".into(),
            state: calin_proto::PullRequestState::Draft,
            checks: calin_proto::CheckState::None,
            review: calin_proto::ReviewState::None,
            updated_at: 0,
        }
    }

    fn note() -> AgentMessage {
        AgentMessage {
            id: "m".into(),
            kind: calin_proto::MessageKind::Note,
            from_session_id: "s".into(),
            from_agent_id: None,
            to_session_id: "s".into(),
            to_agent_id: None,
            body: "b".into(),
            in_reply_to: None,
            ts: 0,
        }
    }

    #[test]
    fn the_kind_column_matches_the_wire_tag() {
        let bodies = [
            EventBody::UserMessage {
                text: "hi".into(),
                attachments: Vec::new(),
            },
            EventBody::AgentStatus {
                status: AgentStatus::Idle,
            },
            EventBody::PlanUpdated { entries: vec![] },
            EventBody::Compaction {
                action: calin_proto::CompactionAction::Observed,
                context: None,
            },
            EventBody::ContextUsage {
                used_tokens: 1,
                max_tokens: 2,
                categories: vec![],
                details: vec![],
                estimated: false,
            },
            EventBody::Usage {
                cost_usd: 0.0,
                cache_read: None,
                cache_write: None,
                tokens_in: 0,
                tokens_out: 0,
            },
            EventBody::Error {
                message: "x".into(),
            },
            EventBody::AgentSession {
                native_session_id: "n".into(),
                model: None,
            },
            EventBody::PermissionResolved {
                request_id: "r".into(),
                decision: calin_proto::PermissionDecision::Deny,
                by: calin_proto::DecisionSource::Expired,
                message: None,
            },
            EventBody::FileChanged {
                session_repo_id: None,
                path: "/x".into(),
                op: calin_proto::FileOp::Edit,
            },
            EventBody::PullRequestOpened {
                pull_request: pull_request(),
            },
            EventBody::PullRequestUpdated {
                pull_request: pull_request(),
            },
            EventBody::MessageSent { message: note() },
            EventBody::MessageReceived { message: note() },
            EventBody::QuestionAsked {
                question: calin_proto::Question {
                    id: "q".into(),
                    text: "?".into(),
                    options: vec![],
                    gate: false,
                },
            },
            EventBody::QuestionAnswered {
                question_id: "q".into(),
                answer: String::new(),
                by: calin_proto::DecisionSource::Expired,
            },
            EventBody::WorkflowStarted {
                workflow_id: "w".into(),
                name: "W".into(),
                graph: WorkflowGraph {
                    nodes: vec![],
                    edges: vec![],
                },
                budget_usd: None,
            },
            EventBody::WorkflowNode {
                node_id: "n".into(),
                phase: NodePhase::Started,
                port: None,
                outcome: None,
            },
            EventBody::WorkflowFinished {
                status: WorkflowStatus::Success,
                reason: None,
            },
        ];
        for body in bodies {
            let json = serde_json::to_value(&body).unwrap();
            assert_eq!(json["type"], kind(&body));
        }
    }
}
