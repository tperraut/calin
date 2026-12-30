package store

import (
	"slices"
	"strings"
	"unicode"

	"calin/internal/core"
	"calin/internal/proto"
)

// TeamCost says which cost the members of a team carry.
type TeamCost int

const (
	// DisplayCost is what the runner reported or, where it reports none, an estimate.
	DisplayCost TeamCost = iota
	// ReportedCost is what the runner reported.
	ReportedCost
)

const activityTitleChars = 120

const inTree = "session_id IN (SELECT id FROM sessions WHERE root_session_id = ?1)"

func teamHeads(db *database, root string) (map[string]uint64, error) {
	heads := make(map[string]uint64)
	err := db.query("SELECT id, head_seq FROM sessions WHERE root_session_id = ?1", func(r *row) bool {
		heads[r.text(0)] = r.unsigned(1)
		return true
	}, text(root))
	return heads, err
}

func readTeam(db *database, sessionID string, cost TeamCost) ([]proto.TeamMember, error) {
	root, err := db.queryText("SELECT root_session_id FROM sessions WHERE id = ?1", text(sessionID))
	if err != nil {
		return nil, err
	}
	if root == nil {
		return nil, core.SessionNotFound(sessionID)
	}
	sessions, err := querySessions(db, ofTree, "WHERE root_session_id = ?1 ORDER BY id != ?1, created_at, id", *root)
	if err != nil {
		return nil, err
	}
	activity, err := activityOfTree(db, *root)
	if err != nil {
		return nil, err
	}
	intervals, err := readIntervals(db, ofTree, *root)
	if err != nil {
		return nil, err
	}
	team := make([]proto.TeamMember, len(sessions))
	for i := range sessions {
		if team[i], err = teamMember(db, &sessions[i], cost); err != nil {
			return nil, err
		}
		active := intervals.own(sessions[i].ID)
		team[i].ActiveTime = &active
		if lead := team[i].AgentID; lead != nil {
			team[i].Activity = activity[*lead]
		}
	}
	return team, nil
}

func teamMember(db *database, s *proto.Session, cost TeamCost) (proto.TeamMember, error) {
	member := proto.TeamMember{
		SessionID: s.ID, Name: s.Title, Role: s.Role, Runner: s.Runner, Model: s.Model,
		SelectedModel: s.SelectedModel, Effort: s.Effort, State: proto.AttentionWorking,
	}
	if s.Attention != nil {
		member.State = *s.Attention
	}
	if s.Usage != nil {
		member.CostUSD, member.Tokens = s.Usage.CostUSD, s.Usage.Tokens
	}
	if s.Status == proto.SessionStatusFailed {
		_, err := db.queryOne(`SELECT ts FROM session_states WHERE session_id = ?1 AND status = 'failed' 
             ORDER BY seq DESC LIMIT 1`, func(r *row) { member.FailedAt = r.optionalInteger(0) }, text(s.ID))
		if err != nil {
			return member, err
		}
	}
	agents, err := readAgents(db, s.ID)
	if err != nil {
		return member, err
	}
	if cost == ReportedCost {
		member.CostUSD = 0
		for i := range agents {
			member.CostUSD += agents[i].CostUSD
		}
	}
	for i := range slices.Backward(agents) {
		lead := &agents[i]
		if lead.Kind != proto.AgentKindProcess {
			continue
		}
		member.AgentID, member.Runner = &lead.ID, lead.Runner
		if lead.Model != nil {
			member.Model = lead.Model
		}
		_, err = db.queryOne(`SELECT COUNT(*) FROM messages WHERE sent = 1 
             AND (from_agent_id = ?1 OR to_agent_id = ?1)`,
			func(r *row) { member.MessageCount = r.number(0) }, text(lead.ID))
		break
	}
	return member, err
}

// activityOfTree is what every agent of the tree does right now, by agent id.
func activityOfTree(db *database, root string) (map[string]*proto.AgentActivity, error) {
	all := make(map[string]*proto.AgentActivity)
	of := func(agent string) *proto.AgentActivity {
		if all[agent] == nil {
			all[agent] = new(proto.AgentActivity)
		}
		return all[agent]
	}
	err := db.query("SELECT id, last_output_ts FROM agents WHERE "+inTree, func(r *row) bool {
		of(r.text(0)).LastOutputAt = r.optionalInteger(1)
		return true
	}, text(root))
	if err != nil {
		return nil, err
	}
	err = db.query("SELECT agent_id, tool_kind, title, start_ts FROM spans WHERE "+inTree+
		" AND kind = 'tool' AND end_ts IS NULL ORDER BY start_ts, seq", func(r *row) bool {
		activity := of(r.text(0))
		activity.OpenTools++
		if activity.Running != nil {
			return true
		}
		kind := proto.ToolKindOther
		if known := optionalWireName[proto.ToolKind](r, 1); known != nil {
			kind = *known
		}
		activity.Running = &proto.RunningTool{Kind: kind, Title: cappedTitle(r.text(2)), StartedAt: r.integer(3)}
		return true
	}, text(root))
	if err != nil {
		return nil, err
	}
	for _, moment := range []struct {
		sql string
		set func(*proto.AgentActivity, *int64)
	}{
		{"SELECT agent_id, start_ts FROM spans WHERE " + inTree + " AND kind = 'turn' AND end_ts IS NULL",
			func(a *proto.AgentActivity, at *int64) { a.TurnStartedAt = at }},
		{"SELECT agent_id, MAX(end_ts) FROM spans WHERE " + inTree + ` 
             AND id >= 'turn:' AND id < 'turn;' AND end_ts IS NOT NULL GROUP BY agent_id`,
			func(a *proto.AgentActivity, at *int64) { a.LastTurnEndedAt = at }},
		{"SELECT agent_id, MAX(ts) FROM agent_states WHERE " + inTree + ` 
             AND status = 'failed' AND agent_id IN (SELECT id FROM agents 
             WHERE session_id = agent_states.session_id AND status = 'failed') GROUP BY agent_id`,
			func(a *proto.AgentActivity, at *int64) { a.FailedAt = at }},
	} {
		err = db.query(moment.sql, func(r *row) bool {
			moment.set(of(r.text(0)), r.optionalInteger(1))
			return true
		}, text(root))
		if err != nil {
			return nil, err
		}
	}
	return all, addWaits(db, root, all)
}

// addWaits gives a lead whose turn ended the sessions it dispatched that still work.
func addWaits(db *database, root string, all map[string]*proto.AgentActivity) error {
	return db.query(`SELECT c.id, c.role, c.title, (SELECT a.id FROM agents a 
         WHERE a.session_id = p.id AND a.kind = 'process' 
         ORDER BY a.spawned_seq, a.id LIMIT 1) 
         FROM sessions c JOIN sessions p ON p.id = c.parent_session_id 
         WHERE c.root_session_id = ?1 AND c.status IN ('queued', 'preparing', 'running', 'waiting') 
         AND p.status NOT IN ('done', 'failed', 'cancelled') 
         ORDER BY c.created_at, c.id`, func(r *row) bool {
		if r.isNull(3) {
			return true
		}
		if lead := all[r.text(3)]; lead != nil && lead.TurnStartedAt == nil {
			lead.WaitingFor = append(lead.WaitingFor, proto.WaitedOn{
				SessionID: r.text(0), Role: r.optionalText(1), Title: cappedTitle(r.text(2)),
			})
		}
		return true
	}, text(root))
}

func cappedTitle(title string) string {
	if start := core.FirstChars(title, activityTitleChars); len(start) < len(title) {
		return strings.TrimRightFunc(start, unicode.IsSpace) + "…"
	}
	return title
}
