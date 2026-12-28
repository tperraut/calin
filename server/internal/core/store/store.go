// Package store keeps an SQLite index at `<home>/calin.db` and one append-only NDJSON log per
// session. See the invariants in AGENTS.md: append-only, log first, exact replay.
package store

import (
	"context"
	"os"
	"time"

	"calin/internal/core"
	"calin/internal/proto"
)

const (
	// liveBuffer is how many live events a subscriber may fall behind by before it is cut off.
	liveBuffer   = 1024
	upsertBuffer = 256
	// upsertInterval is how often a session that keeps receiving events is announced again.
	upsertInterval = time.Second
)

// Store is safe for concurrent use. One caller at a time holds the index and the log files, in
// the order they asked: that is what makes sequence numbers gapless and replay exact.
type Store struct {
	home core.Home
	// turn is full while a caller holds everything below. Its waiters are served in order.
	turn     chan struct{}
	closed   bool
	lock     *os.File
	db       *database
	ids      core.IDs
	logs     map[string]*logState
	upserts  *broadcast[Feed]
	timer    *time.Timer
	timerSet bool
}

// EventDraft is an event before the store gives it an id, a sequence number and a timestamp.
type EventDraft struct {
	// AgentID is nil for an event of the user or the orchestrator.
	AgentID *string
	// ParentID is the event that caused this one, when it is known.
	ParentID *string
	Body     proto.EventBody
}

// Subscription is a session's events from a point on: Backlog holds every event after the
// requested sequence number up to HeadSeq, Live yields every later one. Together they contain each
// event exactly once.
type Subscription struct {
	Backlog []*proto.Event
	HeadSeq uint64
	Live    *Live[*proto.Event]
}

// Feed is one update of the `sessions` feed. One field is set.
type Feed struct {
	// Session was created or changed.
	Session *proto.Session
	// WorkChanged is the repo whose pull requests differ from the read before.
	WorkChanged *string
}

// Open opens the store under home, creating it if needed and bringing the index in line with the
// logs.
func Open(home core.Home) (*Store, error) {
	if err := os.MkdirAll(home.SessionsDir(), 0o777); err != nil {
		return nil, core.Storage(err)
	}
	lock, err := lockHome(home)
	if err != nil {
		return nil, err
	}
	db, err := openIndex(home.DBPath())
	if err != nil {
		lock.Close()
		return nil, err
	}
	s := &Store{
		home:    home,
		turn:    make(chan struct{}, 1),
		lock:    lock,
		db:      db,
		logs:    make(map[string]*logState),
		upserts: newBroadcast[Feed](upsertBuffer),
	}
	s.timer = time.AfterFunc(time.Hour, s.flushUpserts)
	s.timer.Stop()
	if err := s.catchUp(); err != nil {
		db.close()
		lock.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Home() core.Home { return s.home }

func (s *Store) acquire(ctx context.Context) error {
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	if s.closed {
		s.release()
		return core.ErrClosed()
	}
	return nil
}

func (s *Store) release() { <-s.turn }

// Close ends the store after the calls already waiting for their turn. Later calls fail with a
// [core.Closed] error, and subscriptions end.
func (s *Store) Close() error {
	if err := s.acquire(context.Background()); err != nil {
		return nil
	}
	defer s.release()
	s.closed = true
	s.timer.Stop()
	for id := range s.logs {
		s.forget(id)
	}
	s.upserts.close()
	// Closing the connection checkpoints the WAL before the lock is freed.
	err := s.db.close()
	s.lock.Close()
	return err
}

func call[T any](ctx context.Context, s *Store, do func() (T, error)) (T, error) {
	if err := s.acquire(ctx); err != nil {
		var none T
		return none, err
	}
	defer s.release()
	return do()
}

func (s *Store) CreateSession(ctx context.Context, session *NewSession) (*proto.Session, error) {
	return call(ctx, s, func() (*proto.Session, error) { return s.createSession(session) })
}

// Append adds an event to the session's log, then indexes it, then hands it to subscribers. The
// event it returns is shared with them: nobody changes it.
func (s *Store) Append(ctx context.Context, sessionID string, draft EventDraft) (*proto.Event, error) {
	return call(ctx, s, func() (*proto.Event, error) { return s.append(sessionID, draft) })
}

// Subscribe gives everything after afterSeq: the backlog from the log, then live events. The
// caller closes the subscription's Live.
func (s *Store) Subscribe(ctx context.Context, sessionID string, afterSeq uint64) (*Subscription, error) {
	cut, err := call(ctx, s, func() (*cut, error) { return s.cut(sessionID, afterSeq) })
	if err != nil {
		return nil, err
	}
	subscription := &Subscription{HeadSeq: cut.headSeq, Live: cut.live}
	if cut.start < cut.end {
		// Appends may land meanwhile: the cut fixed the byte range, so it is read without a turn.
		subscription.Backlog, err = readRange(s.home.LogPath(sessionID), sessionID, afterSeq+1, cut.start, cut.end)
		if err != nil {
			cut.live.Close()
			return nil, err
		}
	}
	return subscription, nil
}

// SubscribeSessions gives every session, newest first, and the updates that follow: one when a
// session is created, one each time its status changes or a repo is attached, and at most about one
// a second while other events arrive; and the repos whose pull requests changed. The caller closes
// the stream.
func (s *Store) SubscribeSessions(ctx context.Context) ([]proto.Session, *Live[Feed], error) {
	var updates *Live[Feed]
	sessions, err := call(ctx, s, func() ([]proto.Session, error) {
		updates = s.upserts.subscribe()
		return readSessions(s.db)
	})
	if err != nil {
		if updates != nil {
			updates.Close()
		}
		return nil, nil, err
	}
	return sessions, updates, nil
}

// WorkChanged tells the `sessions` feed that the repo's pull requests changed.
func (s *Store) WorkChanged(repoID string) {
	s.upserts.send(Feed{WorkChanged: &repoID})
}

// Sessions lists every session, newest first.
func (s *Store) Sessions(ctx context.Context) ([]proto.Session, error) {
	return call(ctx, s, func() ([]proto.Session, error) { return readSessions(s.db) })
}

// Session gives a session, its agents in spawn order, its repo set, primary first, and its pull
// requests in the order of the repo set.
func (s *Store) Session(ctx context.Context, sessionID string) (*proto.SessionDetail, error) {
	return call(ctx, s, func() (*proto.SessionDetail, error) { return readDetail(s.db, sessionID) })
}

// Setup is what the session was created with that [proto.Session] does not carry.
func (s *Store) Setup(ctx context.Context, sessionID string) (*SessionSetup, error) {
	return call(ctx, s, func() (*SessionSetup, error) { return s.setup(sessionID) })
}

// RepoInUse is true when the repo is attached to a session that is not `done`, `failed` or
// `cancelled`.
func (s *Store) RepoInUse(ctx context.Context, repoID string) (bool, error) {
	return call(ctx, s, func() (bool, error) { return repoInUse(s.db, repoID) })
}

// PermissionResolved says whether a permission request was answered; found is false when the
// session never had a request with this id.
func (s *Store) PermissionResolved(ctx context.Context, sessionID, requestID string) (resolved, found bool, err error) {
	resolved, err = call(ctx, s, func() (resolved bool, err error) {
		resolved, found, err = permissionResolved(s.db, sessionID, requestID)
		return resolved, err
	})
	return resolved, found, err
}

// OpenPermissions lists the permission requests still waiting for an answer, oldest first: those
// of one session, or of every session when sessionID is nil.
func (s *Store) OpenPermissions(ctx context.Context, sessionID *string) ([]OpenPermission, error) {
	return call(ctx, s, func() ([]OpenPermission, error) { return openPermissions(s.db, sessionID) })
}

// LastPullRequestNumber is the highest number among the pull requests recorded for a repo, in any
// session, whose URL starts with urlPrefix; 0 when there is none. This is how made-up pull
// requests are numbered in dry run.
func (s *Store) LastPullRequestNumber(ctx context.Context, repoID, urlPrefix string) (uint32, error) {
	return call(ctx, s, func() (uint32, error) { return lastPullRequestNumber(s.db, repoID, urlPrefix) })
}
