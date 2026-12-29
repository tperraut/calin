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
