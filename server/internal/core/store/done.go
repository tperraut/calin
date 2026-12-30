package store

import (
	"context"
	"encoding/json/v2"

	"calin/internal/core"
	"calin/internal/proto"
)

// LastDone is the last time a session became `done` or stopped being so.
type LastDone struct {
	At int64
	// Merged are the pull requests that counted as merged then; nil when the log does not say.
	Merged *[]proto.WorkRef
}

// LastDone is nil for a session that never was `done`.
func (s *Store) LastDone(ctx context.Context, sessionID string) (*LastDone, error) {
	return call(ctx, s, func() (*LastDone, error) { return lastDone(s.db, sessionID) })
}

func lastDone(db *database, sessionID string) (last *LastDone, err error) {
	_, err = db.queryOne(`SELECT ts, merged FROM session_states 
         WHERE session_id = ?1 AND (status = 'done' OR merged IS NOT NULL) ORDER BY seq DESC LIMIT 1`, func(r *row) {
		last = &LastDone{At: r.integer(0)}
		if merged := r.optionalText(1); merged != nil {
			if err := json.Unmarshal([]byte(*merged), &last.Merged); err != nil {
				r.fail(1, err)
			}
		}
	}, text(sessionID))
	return last, err
}

func mergedColumn(merged *[]proto.WorkRef) (value, error) {
	if merged == nil {
		return nil, nil
	}
	written, err := json.Marshal(*merged)
	if err != nil {
		return nil, core.EncodingFailure(err)
	}
	return text(written), nil
}

// lastWorked selects, of the session session_states `s` belongs to, the newest status that work
// brought it to. That is not `done`, nor a return to the status it was at rest in: the `review` that
// unarchiving makes of it, and what follows a message that was taken back from the queue. Only the
// statuses `l` that known holds for are looked at.
func lastWorked(known string) string {
	return `s.status <> 'done' 
         AND NOT (s.status = 'queued' AND EXISTS (SELECT 1 FROM session_states l 
             WHERE l.session_id = s.session_id AND l.seq > s.seq AND ` + known + `)) 
         AND COALESCE((SELECT p.status NOT IN ('review', 'done', 'failed', 'cancelled') 
                 OR s.status NOT IN ('review', p.status) FROM session_states p 
             WHERE p.session_id = s.session_id AND p.seq < s.seq AND p.status <> 'queued' 
             ORDER BY p.seq DESC LIMIT 1), 1) 
         ORDER BY s.seq DESC LIMIT 1`
}

// RunOutcomes is how the work of each session an automation started stands or ended, whether or not
// the session is `done` since.
func (s *Store) RunOutcomes(ctx context.Context) (map[string]proto.SessionStatus, error) {
	return call(ctx, s, func() (map[string]proto.SessionStatus, error) {
		outcomes := make(map[string]proto.SessionStatus)
		err := s.db.query(`SELECT id, (SELECT s.status FROM session_states s WHERE s.session_id = sessions.id AND `+
			lastWorked("TRUE")+`) FROM sessions WHERE automation_id IS NOT NULL`, func(r *row) bool {
			if status := r.optionalText(1); status != nil {
				outcomes[r.text(0)] = proto.SessionStatus(*status)
			}
			return true
		})
		return outcomes, err
	})
}
