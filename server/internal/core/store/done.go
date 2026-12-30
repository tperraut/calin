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
