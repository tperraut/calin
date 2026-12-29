package store

import (
	_ "embed"
	"slices"

	"calin/internal/core"
	"calin/internal/proto"
)

// The index holds session and agent projections, plus one row per event pointing into the
// session's log. All of it can be rebuilt from the logs.
//
// A projection row is derived from its own session's events only, in log order: a rebuild gives
// the same rows whichever order the sessions are read in.

// schemaVersion is bumped when the tables change. A database with another version is dropped and
// rebuilt from the logs.
const schemaVersion = 24

//go:embed schema.sql
var schema string

var projections = []string{
	"usage_observations", "steps", "work_links", "usage", "workflow_edges", "workflow_nodes",
	"workflow_runs", "session_states", "agent_states", "file_changes", "messages", "spans",
	"questions", "pull_requests", "permissions", "session_repos", "events", "agents",
}

const sessionColumns = `id, title, prompt, status, runner, branch, parent_session_id, 
     root_session_id, head_seq, created_at, updated_at, permission_mode, workflow, issue, 
     automation_id, model, archived, 
     (SELECT CASE WHEN COUNT(*) = COUNT(u.display_cost) THEN COALESCE(SUM(u.display_cost), 0.0) 
                  ELSE 0.0 END FROM display_usage u WHERE u.session_id = sessions.id), 
     wait_reason, 
     EXISTS (SELECT 1 FROM questions q WHERE q.session_id = sessions.id AND q.answered = 0), 
     EXISTS (SELECT 1 FROM permissions p WHERE p.session_id = sessions.id AND p.resolved = 0), 
     pinned, effort, role, auto_resume, advisor, selected_model, (SELECT 1 FROM imported WHERE id=sessions.id)`

const agentColumns = `id, session_id, parent_agent_id, kind, role, runner, model, status, 
     cost_usd, tokens_in, tokens_out, native_session_id, effort, team_role`

const repoColumns = `id, session_id, repo_id, name, mode, path, branch, base_ref, is_primary`

func openIndex(path string) (*database, error) {
	db, err := openDatabase(path)
	if err != nil {
		return nil, err
	}
	if err := prepareIndex(db); err != nil {
		db.close()
		return nil, err
	}
	return db, nil
}

func prepareIndex(db *database) error {
	// With WAL, NORMAL cannot corrupt the database; a power cut may drop the newest index rows,
	// and those are caught up from the logs on startup.
	if err := db.script("PRAGMA journal_mode = WAL; PRAGMA synchronous = NORMAL"); err != nil {
		return err
	}
	var version int64
	if _, err := db.queryOne("PRAGMA user_version", func(r *row) { version = r.integer(0) }); err != nil {
		return err
	}
	if version != schemaVersion {
		if err := recreate(db); err != nil {
			return err
		}
	}
	if err := db.script("CREATE TEMP TABLE imported (id TEXT PRIMARY KEY)"); err != nil {
		return err
	}
	return createPriceTables(db)
}

func recreate(db *database) error {
	for _, table := range append(slices.Clone(projections), "sessions") {
		if err := db.script("DROP TABLE IF EXISTS " + table); err != nil {
			return err
		}
	}
	if err := db.script(schema); err != nil {
		return err
	}
	return db.script("PRAGMA user_version = 24")
}

// indexed says where the index stands for one session.
type indexed struct {
	headSeq uint64
	logLen  int64
}

// indexedUpTo is nil for a session the index does not have.
func indexedUpTo(db *database, sessionID string) (*indexed, error) {
	var at *indexed
	_, err := db.queryOne("SELECT head_seq, log_len FROM sessions WHERE id = ?1", func(r *row) {
		at = &indexed{r.unsigned(0), r.integer(1)}
	}, text(sessionID))
	return at, err
}

func sessionIDs(db *database) ([]string, error) {
	return queryAll(db, "SELECT id FROM sessions", firstText)
}

func firstText(r *row) string { return r.text(0) }

func insertSession(db *database, s *proto.Session) error {
	var issue value
	if s.Issue != nil {
		json, err := proto.Marshal(s.Issue)
		if err != nil {
			return core.EncodingFailure(err)
		}
		issue = text(json)
	}
	return db.exec(`INSERT OR REPLACE INTO sessions (id, title, prompt, status, runner, branch, 
         parent_session_id, root_session_id, head_seq, created_at, updated_at, 
         permission_mode, workflow, log_len, issue, automation_id, model, effort, role, 
         auto_resume, advisor, selected_model) 
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, 0, ?14, ?15, ?16, ?17, 
         ?18, ?19, ?20, ?16)`,
		text(s.ID), text(s.Title), text(s.Prompt), text(s.Status), text(s.Runner),
		optionalText(s.Branch), optionalText(s.ParentSessionID), text(s.RootSessionID),
		integer(s.HeadSeq), integer(s.CreatedAt), integer(s.UpdatedAt), text(s.PermissionMode),
		optionalText(s.Workflow), issue, optionalText(s.AutomationID), optionalText(s.Model),
		optionalText(s.Effort), optionalText(s.Role), optional(s.AutoResume, boolean),
		optional(s.Advisor, boolean))
}

// deleteSession forgets a session. The log, if any, is left alone.
func deleteSession(db *database, sessionID string) error {
	return clearSession(db, sessionID, "DELETE FROM sessions WHERE id = ?1")
}

// resetSession returns a session to its state before any event, keeping what it was created with.
func resetSession(db *database, sessionID string) error {
	return clearSession(db, sessionID, `UPDATE sessions SET status = 'queued', branch = NULL, 
         head_seq = 0, log_len = 0, updated_at = created_at WHERE id = ?1`)
}

func clearSession(db *database, sessionID, then string) error {
	for _, table := range projections {
		if err := db.exec("DELETE FROM "+table+" WHERE session_id = ?1", text(sessionID)); err != nil {
			return err
		}
	}
	return db.exec(then, text(sessionID))
}

func logOffset(db *database, sessionID string, seq uint64) (offset int64, found bool, err error) {
	found, err = db.queryOne("SELECT log_offset FROM events WHERE session_id = ?1 AND seq = ?2",
		func(r *row) { offset = r.integer(0) }, text(sessionID), integer(seq))
	return offset, found, err
}

// agentWork is what the agents of one session add up to.
type agentWork struct {
	tokens uint64
	// background is true while a subagent runs.
	background bool
}

// querySessions reads the sessions the clauses select, which must all be in the scope.
func querySessions(db *database, of scope, clauses string, id ...string) ([]proto.Session, error) {
	args := texts(id)
	work := make(map[string]agentWork)
	// The "+" stops SQLite from grouping through agents_by_session, which looks up every agent on its own.
	err := db.query(`SELECT session_id, SUM(tokens_in + tokens_out), MAX(kind = 'subagent' AND status = 'running') 
         FROM agents `+string(of)+" GROUP BY +session_id", func(r *row) bool {
		work[r.text(0)] = agentWork{r.unsigned(1), r.boolean(2)}
		return true
	}, args...)
	if err != nil {
		return nil, err
	}
	return queryAll(db, "SELECT "+sessionColumns+" FROM sessions "+clauses,
		func(r *row) proto.Session { return sessionFromRow(r, work[r.text(0)]) }, args...)
}

// readSession is nil for an unknown session.
func readSession(db *database, sessionID string) (*proto.Session, error) {
	found, err := querySessions(db, ofTree, "WHERE root_session_id = ?1 ORDER BY id != ?1", sessionID)
	if len(found) == 0 && err == nil {
		found, err = querySessions(db, ofSession, "WHERE id = ?1", sessionID)
	}
	if len(found) == 0 || err != nil {
		return nil, err
	}
	s, children := &found[0], found[1:]
	repos, err := sessionRepos(db, sessionID)
	if err != nil {
		return nil, err
	}
	s.AttachedRepos = summaries(repos)
	briefs, err := pullRequestBriefs(db, &sessionID)
	if err != nil {
		return nil, err
	}
	s.PullRequests = briefs[sessionID]
	links, err := readLinks(db, LinkFilter{SessionID: &sessionID})
	if err != nil {
		return nil, err
	}
	fillLinked(s, links)
	if s.ParentSessionID != nil {
		intervals, err := readIntervals(db, ofSession, sessionID)
		if err != nil {
			return nil, err
		}
		own := intervals.own(sessionID)
		s.ActiveTime = &own
		return s, nil
	}
	intervals, err := readIntervals(db, ofTree, sessionID)
	if err != nil {
		return nil, err
	}
	return s, coverTeam(db, s, children, intervals)
}

func coverTeam(db *database, root *proto.Session, children []proto.Session, all intervals) error {
	active, err := all.tree(db, root.ID, children)
	if err != nil {
		return err
	}
	root.ActiveTime = &active
	attentions := make([]proto.Attention, len(children))
	for i := range children {
		attentions[i] = *children[i].Attention
	}
	team := teamAttention(*root.Attention, attentions)
	root.Attention = &team
	return nil
}

// fillLinked adds the session's links in short, as a list of sessions shows them: without the
// issue it started from and the pull requests it shipped, which have their own fields.
func fillLinked(s *proto.Session, links []proto.WorkLink) {
	for i := range links {
		link := &links[i]
		switch link.Kind {
		case proto.WorkKindIssue:
			own := s.Issue != nil && s.Issue.RepoID == link.RepoID && s.Issue.Number == link.Number
			if link.Origin == proto.LinkOriginStartedFrom && own {
				continue
			}
			s.LinkedIssues = append(s.LinkedIssues,
				proto.LinkedIssue{RepoID: link.RepoID, Number: link.Number, Title: link.Title})
		case proto.WorkKindPullRequest:
			if link.Origin == proto.LinkOriginStartedFrom ||
				link.Origin == proto.LinkOriginOpened && shipped(s, link) {
				continue
			}
			s.LinkedPullRequests = append(s.LinkedPullRequests, linkedItem(link))
		}
	}
}

func shipped(s *proto.Session, link *proto.WorkLink) bool {
	return slices.ContainsFunc(s.PullRequests, func(pull proto.PullRequestBrief) bool {
		return pull.RepoID != nil && *pull.RepoID == link.RepoID && pull.Number == link.Number
	})
}

// readSessions lists every session, newest first, with one query per table rather than one per
// session.
func readSessions(db *database) ([]proto.Session, error) {
	sessions, err := querySessions(db, ofEverySession, "ORDER BY created_at DESC, id DESC")
	if err != nil {
		return nil, err
	}
	repos, err := queryAll(db,
		"SELECT "+repoColumns+" FROM session_repos ORDER BY attached_seq, id", repoFromRow)
	if err != nil {
		return nil, err
	}
	reposOf := make(map[string][]proto.SessionRepo)
	for _, repo := range repos {
		reposOf[repo.SessionID] = append(reposOf[repo.SessionID], repo)
	}
	briefs, err := pullRequestBriefs(db, nil)
	if err != nil {
		return nil, err
	}
	links, err := readLinks(db, LinkFilter{})
	if err != nil {
		return nil, err
	}
	linksOf := make(map[string][]proto.WorkLink)
	for _, link := range links {
		linksOf[link.SessionID] = append(linksOf[link.SessionID], link)
	}
	intervals, err := readIntervals(db, ofEverySession)
	if err != nil {
		return nil, err
	}
	childrenOf := make(map[string][]proto.Session)
	for i := range sessions {
		s := &sessions[i]
		s.AttachedRepos = summaries(reposOf[s.ID])
		s.PullRequests = briefs[s.ID]
		fillLinked(s, linksOf[s.ID])
		if s.ParentSessionID != nil {
			own := intervals.own(s.ID)
			s.ActiveTime = &own
			childrenOf[s.RootSessionID] = append(childrenOf[s.RootSessionID], *s)
		}
	}
	for i := range sessions {
		if s := &sessions[i]; s.ParentSessionID == nil {
			if err := coverTeam(db, s, childrenOf[s.ID], intervals); err != nil {
				return nil, err
			}
		}
	}
	return sessions, nil
}

// pullRequestBriefs reads the pull requests of one session or of all, by session, each list in
// the order of that session's repos.
func pullRequestBriefs(db *database, sessionID *string) (map[string][]proto.PullRequestBrief, error) {
	briefs := make(map[string][]proto.PullRequestBrief)
	err := db.query(`SELECT p.session_id, p.session_repo_id, p.number, p.url, p.title, p.state, p.checks, 
         p.review, p.updated_at, r.repo_id FROM pull_requests p 
         LEFT JOIN session_repos r ON r.id = p.session_repo_id 
         WHERE (?1 IS NULL OR p.session_id = ?1) 
         ORDER BY r.attached_seq IS NULL, r.attached_seq, p.session_repo_id`, func(r *row) bool {
		id, pull := r.text(0), pullRequestAt(r, 1)
		briefs[id] = append(briefs[id], proto.PullRequestBrief{
			RepoID: r.optionalText(9),
			Number: pull.Number,
			State:  pull.State,
			Checks: pull.Checks,
			Review: pull.Review,
		})
		return true
	}, optionalText(sessionID))
	return briefs, err
}

func summaries(repos []proto.SessionRepo) []proto.SessionRepoSummary {
	short := make([]proto.SessionRepoSummary, len(repos))
	for i, repo := range repos {
		short[i] = proto.SessionRepoSummary{
			ID: repo.ID, RepoID: repo.RepoID, Name: repo.Name, Mode: repo.Mode, Primary: repo.Primary,
		}
	}
	return short
}

func readAgents(db *database, sessionID string) ([]proto.Agent, error) {
	return queryAll(db, "SELECT "+agentColumns+
		" FROM agents WHERE session_id = ?1 ORDER BY spawned_seq, id", agentFromRow, text(sessionID))
}

// sessionRepos is the repo set of a session in the order the repos were attached, which puts the
// primary repo first.
func sessionRepos(db *database, sessionID string) ([]proto.SessionRepo, error) {
	return queryAll(db, "SELECT "+repoColumns+
		" FROM session_repos WHERE session_id = ?1 ORDER BY attached_seq, id", repoFromRow, text(sessionID))
}

// pullRequests lists the session's pull requests, in the order of its repo set.
func pullRequests(db *database, sessionID string) ([]proto.PullRequest, error) {
	return queryAll(db, `SELECT p.session_repo_id, p.number, p.url, p.title, p.state, p.checks, p.review, 
         p.updated_at FROM pull_requests p 
         LEFT JOIN session_repos r ON r.id = p.session_repo_id 
         WHERE p.session_id = ?1 
         ORDER BY r.attached_seq IS NULL, r.attached_seq, p.session_repo_id`,
		func(r *row) proto.PullRequest { return pullRequestAt(r, 0) }, text(sessionID))
}

// OpenPermission is a permission request nobody answered yet.
type OpenPermission struct {
	SessionID string
	RequestID string
	// AgentID is the agent that asked.
	AgentID *string
	// EventID is the `permission_requested` event.
	EventID string
}

func openPermissions(db *database, sessionID *string) ([]OpenPermission, error) {
	return queryAll(db, `SELECT session_id, request_id, agent_id, event_id FROM permissions 
         WHERE resolved = 0 AND (?1 IS NULL OR session_id = ?1) ORDER BY event_id`,
		func(r *row) OpenPermission {
			return OpenPermission{r.text(0), r.text(1), r.optionalText(2), r.text(3)}
		}, optionalText(sessionID))
}

func permissionResolved(db *database, sessionID, requestID string) (resolved, found bool, err error) {
	found, err = db.queryOne("SELECT resolved FROM permissions WHERE session_id = ?1 AND request_id = ?2",
		func(r *row) { resolved = r.boolean(0) }, text(sessionID), text(requestID))
	return resolved, found, err
}

// OpenQuestion is a question nobody answered yet.
type OpenQuestion struct {
	SessionID  string
	QuestionID string
	// AgentID is the agent that asked.
	AgentID *string
	// EventID is the `question_asked` event.
	EventID string
}

func openQuestions(db *database, sessionID *string) ([]OpenQuestion, error) {
	return queryAll(db, `SELECT session_id, question_id, agent_id, event_id FROM questions 
         WHERE answered = 0 AND (?1 IS NULL OR session_id = ?1) ORDER BY event_id`,
		func(r *row) OpenQuestion {
			return OpenQuestion{r.text(0), r.text(1), r.optionalText(2), r.text(3)}
		}, optionalText(sessionID))
}

func questionAnswered(db *database, sessionID, questionID string) (answered, found bool, err error) {
	found, err = db.queryOne("SELECT answered FROM questions WHERE session_id = ?1 AND question_id = ?2",
		func(r *row) { answered = r.boolean(0) }, text(sessionID), text(questionID))
	return answered, found, err
}

// OpenCompaction is a compaction that was asked for and has not ended.
type OpenCompaction struct {
	// EventID is the `compaction` event that asked.
	EventID string
	AgentID *string
}

func openCompactions(db *database) (map[string]OpenCompaction, error) {
	open := make(map[string]OpenCompaction)
	err := db.query(`SELECT r.session_id, e.id, r.agent_id FROM usage_observations r 
         JOIN events e ON e.session_id = r.session_id AND e.seq = r.seq 
         WHERE r.kind = 'requested' AND NOT EXISTS (
             SELECT 1 FROM usage_observations o WHERE o.session_id = r.session_id 
             AND o.seq > r.seq AND o.kind IN ('completed', 'failed', 'requested'))`, func(r *row) bool {
		open[r.text(0)] = OpenCompaction{r.text(1), r.optionalText(2)}
		return true
	})
	return open, err
}

func allowedTools(db *database, sessionID string) ([]string, error) {
	return queryAll(db, `SELECT DISTINCT tool_name FROM permissions WHERE session_id = ?1 
         AND decision = 'allow_session' AND tool_name IS NOT NULL ORDER BY tool_name`, firstText, text(sessionID))
}

func repoInUse(db *database, repoID string) (bool, error) {
	return db.queryOne(`SELECT 1 FROM session_repos r JOIN sessions s ON s.id = r.session_id 
         WHERE r.repo_id = ?1 AND s.id NOT IN (SELECT id FROM imported) AND s.status NOT IN ('done', 'failed', 'cancelled') LIMIT 1`,
		func(*row) {}, text(repoID))
}

func importedWorktrees(db *database) ([]ImportedWorktree, error) {
	return queryAll(db, `SELECT repo_id, path, COALESCE(branch, '') FROM session_repos 
         WHERE mode = 'write' AND session_id IN (SELECT id FROM imported)`,
		func(r *row) ImportedWorktree { return ImportedWorktree{r.text(0), r.text(1), r.text(2)} })
}

func lastPullRequestNumber(db *database, repoID, urlPrefix string) (last uint32, err error) {
	_, err = db.queryOne(`SELECT COALESCE(MAX(p.number), 0) FROM pull_requests p 
         JOIN session_repos r ON r.id = p.session_repo_id 
         WHERE r.repo_id = ?1 AND substr(p.url, 1, length(?2)) = ?2`,
		func(r *row) { last = r.number(0) }, text(repoID), text(urlPrefix))
	return last, err
}

// pullRequestAt reads a pull request from eight columns starting at the given one: session repo,
// number, URL, title, state, checks, review, when.
func pullRequestAt(r *row, at int) proto.PullRequest {
	return proto.PullRequest{
		SessionRepoID: r.text(at),
		Number:        r.number(at + 1),
		URL:           r.text(at + 2),
		Title:         r.text(at + 3),
		State:         proto.PullRequestState(r.text(at + 4)),
		Checks:        proto.CheckState(r.text(at + 5)),
		Review:        proto.ReviewState(r.text(at + 6)),
		UpdatedAt:     r.integer(at + 7),
	}
}

func sessionFromRow(r *row, work agentWork) proto.Session {
	status := proto.SessionStatus(r.text(3))
	reason := r.optionalText(18)
	if reason == nil {
		reason = new(string)
	}
	attention := ownAttention(status, *reason,
		openWork{question: r.boolean(19), permission: r.boolean(20), background: work.background})
	imported := r.optionalBoolean(27)
	if imported != nil {
		attention = proto.AttentionDone
	}
	return proto.Session{
		ID:              r.text(0),
		Title:           r.text(1),
		Prompt:          r.text(2),
		Status:          status,
		Runner:          r.text(4),
		Branch:          r.optionalText(5),
		ParentSessionID: r.optionalText(6),
		RootSessionID:   r.text(7),
		HeadSeq:         r.unsigned(8),
		CreatedAt:       r.integer(9),
		UpdatedAt:       r.integer(10),
		PermissionMode:  proto.PermissionMode(r.text(11)),
		Workflow:        r.optionalText(12),
		Issue:           issueFromRow(r, 13),
		AutomationID:    r.optionalText(14),
		Model:           r.optionalText(15),
		Archived:        r.boolean(16),
		Usage:           &proto.SessionUsage{CostUSD: r.double(17), Tokens: work.tokens},
		Pinned:          r.boolean(21),
		Effort:          optionalWireName[proto.Effort](r, 22),
		Role:            r.optionalText(23),
		AutoResume:      r.optionalBoolean(24),
		Advisor:         r.optionalBoolean(25),
		SelectedModel:   r.optionalText(26),
		Imported:        imported,
		Attention:       &attention,
	}
}

func issueFromRow(r *row, column int) *proto.IssueRef {
	json := r.optionalText(column)
	if json == nil {
		return nil
	}
	issue, err := proto.Unmarshal[proto.IssueRef]([]byte(*json))
	if err != nil {
		r.fail(column, err)
	}
	return &issue
}

func agentFromRow(r *row) proto.Agent {
	return proto.Agent{
		ID:              r.text(0),
		SessionID:       r.text(1),
		ParentAgentID:   r.optionalText(2),
		Kind:            proto.AgentKind(r.text(3)),
		Role:            r.text(4),
		Runner:          r.text(5),
		Model:           r.optionalText(6),
		Status:          proto.AgentStatus(r.text(7)),
		CostUSD:         r.double(8),
		TokensIn:        r.unsigned(9),
		TokensOut:       r.unsigned(10),
		NativeSessionID: r.optionalText(11),
		Effort:          optionalWireName[proto.Effort](r, 12),
		TeamRole:        r.optionalText(13),
	}
}

func repoFromRow(r *row) proto.SessionRepo {
	return proto.SessionRepo{
		ID:        r.text(0),
		SessionID: r.text(1),
		RepoID:    r.text(2),
		Name:      r.text(3),
		Mode:      proto.RepoMode(r.text(4)),
		Path:      r.text(5),
		Branch:    r.optionalText(6),
		BaseRef:   r.optionalText(7),
		Primary:   r.boolean(8),
	}
}
