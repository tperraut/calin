package store

import (
	"cmp"
	"slices"

	"calin/internal/proto"
)

type scope string

const (
	ofEverySession scope = ""
	ofTree         scope = "WHERE session_id IN (SELECT id FROM sessions WHERE root_session_id = ?1)"
	ofSession      scope = "WHERE session_id = ?1"
)

// interval is a time a session worked; end is nil while it still does.
type interval struct {
	start int64
	end   *int64
}

type intervals map[string][]interval

func readIntervals(db *database, of scope, id ...string) (intervals, error) {
	args := make([]value, len(id))
	for i := range id {
		args[i] = text(id[i])
	}
	all := make(intervals)
	err := db.query("SELECT session_id, ts, status FROM session_states "+string(of)+" ORDER BY session_id, seq",
		func(r *row) bool {
			id := r.text(0)
			all[id] = recordStatus(all[id], r.integer(1), proto.SessionStatus(r.text(2)).IsActive())
			return true
		}, args...)
	return all, err
}

func recordStatus(spans []interval, ts int64, active bool) []interval {
	open := len(spans) > 0 && spans[len(spans)-1].end == nil
	switch {
	case open && !active:
		last := &spans[len(spans)-1]
		end := max(ts, last.start)
		last.end = &end
	case !open && active:
		spans = append(spans, interval{start: ts})
	}
	return spans
}

func (all intervals) own(id string) proto.ActiveTime { return totalTime(all[id]) }

func (all intervals) tree(db *database, root string, children []proto.Session) (proto.ActiveTime, error) {
	if len(children) == 0 {
		return all.own(root), nil
	}
	var spans []interval
	for i := range len(children) + 1 {
		id := root
		if i > 0 {
			id = children[i-1].ID
		}
		own := all[id]
		for j := 1; j < len(own); j++ {
			if *own[j-1].end > own[j].start {
				return treeInEventOrder(db, root)
			}
		}
		spans = append(spans, own...)
	}
	return totalTime(joinOverlaps(spans)), nil
}

func joinOverlaps(spans []interval) []interval {
	slices.SortFunc(spans, func(a, b interval) int { return cmp.Compare(a.start, b.start) })
	joined := spans[:0]
	for _, next := range spans {
		if len(joined) == 0 {
			joined = append(joined, next)
			continue
		}
		current := &joined[len(joined)-1]
		switch {
		case current.end != nil && *current.end < next.start:
			joined = append(joined, next)
		case current.end == nil || next.end == nil:
			current.end = nil
		case *next.end > *current.end:
			current.end = next.end
		}
	}
	return joined
}

// treeInEventOrder follows the order events were written in, for a tree whose clock went back.
func treeInEventOrder(db *database, root string) (proto.ActiveTime, error) {
	active := make(map[string]bool)
	var spans []interval
	err := db.query(`SELECT s.session_id, s.ts, s.status FROM session_states s 
         JOIN events e USING (session_id, seq) 
         WHERE s.session_id IN (SELECT id FROM sessions WHERE root_session_id = ?1) 
         ORDER BY e.id`, func(r *row) bool {
		if proto.SessionStatus(r.text(2)).IsActive() {
			active[r.text(0)] = true
		} else {
			delete(active, r.text(0))
		}
		spans = recordStatus(spans, r.integer(1), len(active) > 0)
		return true
	}, text(root))
	return totalTime(spans), err
}

func totalTime(spans []interval) proto.ActiveTime {
	var time proto.ActiveTime
	for _, span := range spans {
		time.StoppedAt = span.end
		if span.end != nil {
			time.SpentMS += *span.end - span.start
		} else {
			time.RunningSince = &span.start
		}
	}
	return time
}
