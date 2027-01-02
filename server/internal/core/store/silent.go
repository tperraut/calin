package store

import (
	"context"
	"fmt"
	"time"
)

// SilentAfter is how long a lead runs with no tool call open and nothing out before its session asks
// for the user.
const SilentAfter = 15 * time.Minute

// isSilentLead holds for a row of agents that is a lead silent for SilentAfter. What its turn answers, or
// the session, may have waited before it ran: that time is not the lead's.
func isSilentLead() string {
	return fmt.Sprintf(`(agents.kind = 'process' AND agents.status = 'running' AND COALESCE(last_output_ts, 0) <= %[1]d
         AND EXISTS (SELECT 1 FROM spans t WHERE t.session_id = agents.session_id AND t.kind = 'turn'
             AND t.agent_id = agents.id AND t.end_ts IS NULL
             AND (SELECT ts FROM events b WHERE b.session_id = t.session_id AND b.seq = t.seq) <= %[1]d)
         AND NOT EXISTS (SELECT 1 FROM session_states r WHERE r.session_id = agents.session_id
             AND r.status = 'running' AND r.ts > %[1]d)
         AND NOT EXISTS (SELECT 1 FROM spans c WHERE c.session_id = agents.session_id AND c.kind = 'tool'
             AND c.agent_id = agents.id AND c.end_ts IS NULL))`, time.Now().Add(-SilentAfter).UnixMilli())
}

// AnnounceSilent announces the sessions that fell silent since the last call: no event says so.
func (s *Store) AnnounceSilent(ctx context.Context) error {
	_, err := call(ctx, s, func() (none struct{}, err error) {
		ids, err := queryAll(s.db, `SELECT id FROM sessions WHERE status = 'running'
             AND EXISTS (SELECT 1 FROM agents WHERE session_id = sessions.id AND `+isSilentLead()+")", firstText)
		if err != nil {
			return none, err
		}
		silent := make(map[string]bool, len(ids))
		for _, id := range ids {
			silent[id] = true
			if !s.silent[id] {
				s.upsert(id, time.Now())
			}
		}
		s.silent = silent
		return none, nil
	})
	return err
}
