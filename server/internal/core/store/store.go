// Package store keeps an SQLite index at `<home>/calin.db` and one append-only NDJSON log per
// session. See the invariants in AGENTS.md: append-only, log first, exact replay.
package store

import (
	"context"
	"iter"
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
	home    core.Home
	imports map[string]RepoIDs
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

// Followed is a Subscription whose Backlog is still in the log. An error ends the Backlog.
type Followed struct {
	Backlog iter.Seq2[*proto.Event, error]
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
	return openStore(home, nil)
}

func Import(home core.Home, copyFiles func(invalidate func(string) error) error) error {
	s, err := openStore(home, copyFiles)
	if err != nil {
		return err
	}
	return s.Close()
}

func openStore(home core.Home, copyFiles func(invalidate func(string) error) error) (*Store, error) {
	if err := os.MkdirAll(home.SessionsDir(), 0o777); err != nil {
		return nil, core.Storage(err)
	}
	lock, err := lockHome(home, copyFiles != nil)
	if err != nil {
		return nil, err
	}
	db, err := openIndex(home.DBPath())
	if err != nil {
		lock.Close()
		return nil, err
	}
	if copyFiles != nil {
		invalidate := func(id string) error { return db.transaction(func() error { return deleteSession(db, id) }) }
		if err := copyFiles(invalidate); err != nil {
			db.close()
			lock.Close()
			return nil, err
		}
	}
	s := &Store{
		home:    home,
		imports: make(map[string]RepoIDs),
		turn:    make(chan struct{}, 1),
		lock:    lock,
		db:      db,
		logs:    make(map[string]*logState),
		upserts: newBroadcast[Feed](upsertBuffer),
	}
	s.timer = time.AfterFunc(time.Hour, s.flushUpserts)
	s.timer.Stop()
	if err := s.catchUp(copyFiles != nil); err != nil {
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
	followed, err := s.Follow(ctx, sessionID, afterSeq)
	if err != nil {
		return nil, err
	}
	subscription := &Subscription{HeadSeq: followed.HeadSeq, Live: followed.Live}
	for event, err := range followed.Backlog {
		if err != nil {
			followed.Live.Close()
			return nil, err
		}
		subscription.Backlog = append(subscription.Backlog, event)
	}
	return subscription, nil
}

// Follow is Subscribe for a long session: Backlog reads each event when it is asked for.
func (s *Store) Follow(ctx context.Context, sessionID string, afterSeq uint64) (*Followed, error) {
	cut, err := call(ctx, s, func() (*cut, error) { return s.cut(sessionID, afterSeq) })
	if err != nil {
		return nil, err
	}
	// Appends may land meanwhile: the cut fixed the byte range, so it is read without a turn.
	return &Followed{HeadSeq: cut.headSeq, Live: cut.live,
		Backlog: s.imports[sessionID].readRange(s.home.LogPath(sessionID), sessionID, afterSeq+1, cut.start, cut.end)}, nil
}

// Conversation is the session's events as a client needs them to show the conversation: every one
// when full, or else the recent part and what older rows it depends on.
func (s *Store) Conversation(ctx context.Context, sessionID string, full bool) (*proto.ConversationSnapshot, error) {
	if full {
		replay, err := s.Subscribe(ctx, sessionID, 0)
		if err != nil {
			return nil, err
		}
		replay.Live.Close()
		return fullConversation(replay.HeadSeq, replay.Backlog), nil
	}
	found, err := call(ctx, s, func() (*selection, error) {
		state, err := s.load(sessionID)
		if err != nil {
			return nil, err
		}
		return selectConversation(s.db, sessionID, state.headSeq)
	})
	if err != nil {
		return nil, err
	}
	// The selection says where each event is, so the log is read without a turn.
	return found.read(s.home.LogPath(sessionID), sessionID, s.imports[sessionID])
}

// FoldLog gives apply the session's events in order, up to the one numbered through. It fails with
// a [core.Corrupt] error when the log ends before.
func (s *Store) FoldLog(sessionID string, through uint64, apply func(*proto.Event)) error {
	return s.imports[sessionID].foldLog(s.home.LogPath(sessionID), sessionID, through, apply)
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

// ImportedWorktree is the worktree an imported session has of a repo, and the branch it holds there
// (Go server spec, section 4).
type ImportedWorktree struct{ RepoID, Path, Branch string }

// ImportedWorktrees lists them, whether or not they are still on disk.
func (s *Store) ImportedWorktrees(ctx context.Context) ([]ImportedWorktree, error) {
	return call(ctx, s, func() ([]ImportedWorktree, error) { return importedWorktrees(s.db) })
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

// QuestionAnswered says whether a question was answered; found is false when the session never
// asked one with this id.
func (s *Store) QuestionAnswered(ctx context.Context, sessionID, questionID string) (answered, found bool, err error) {
	answered, err = call(ctx, s, func() (answered bool, err error) {
		answered, found, err = questionAnswered(s.db, sessionID, questionID)
		return answered, err
	})
	return answered, found, err
}

// OpenQuestions lists the questions still waiting for an answer, oldest first: those of one
// session, or of every session when sessionID is nil.
func (s *Store) OpenQuestions(ctx context.Context, sessionID *string) ([]OpenQuestion, error) {
	return call(ctx, s, func() ([]OpenQuestion, error) { return openQuestions(s.db, sessionID) })
}

// OpenCompactions gives the compaction each session still waits for, by session id.
func (s *Store) OpenCompactions(ctx context.Context) (map[string]OpenCompaction, error) {
	return call(ctx, s, func() (map[string]OpenCompaction, error) { return openCompactions(s.db) })
}

// AllowedTools lists the tools the user allowed for the whole session, by name.
func (s *Store) AllowedTools(ctx context.Context, sessionID string) ([]string, error) {
	return call(ctx, s, func() ([]string, error) { return allowedTools(s.db, sessionID) })
}

// Graph is the graph of the whole tree the session belongs to: as it was at a moment (Unix
// milliseconds, clamped to the tree's time range), or as it is now when at is nil.
func (s *Store) Graph(ctx context.Context, sessionID string, at *int64) (*proto.Graph, error) {
	return call(ctx, s, func() (*proto.Graph, error) { return readGraph(s.db, sessionID, at) })
}

// Timeline is the timeline of the whole tree the session belongs to.
func (s *Store) Timeline(ctx context.Context, sessionID string) (*proto.Timeline, error) {
	return call(ctx, s, func() (*proto.Timeline, error) { return readTimeline(s.db, sessionID) })
}

// Team lists every session of the tree the session belongs to, each with its lead: the root
// first, then by creation.
func (s *Store) Team(ctx context.Context, sessionID string, cost TeamCost) ([]proto.TeamMember, error) {
	return call(ctx, s, func() ([]proto.TeamMember, error) { return readTeam(s.db, sessionID, cost) })
}

// WorkflowRun is the session's workflow run as its `workflow_*` events left it, with what the
// session tree has cost; nil for a session without a run.
func (s *Store) WorkflowRun(ctx context.Context, sessionID string) (*proto.WorkflowRun, error) {
	return call(ctx, s, func() (*proto.WorkflowRun, error) { return readWorkflowRun(s.db, sessionID) })
}

// TreeUsage is what every agent of the tree the session belongs to has used so far, from the
// agents' own totals: cost, and tokens in plus out.
func (s *Store) TreeUsage(ctx context.Context, sessionID string) (proto.SessionUsage, error) {
	return call(ctx, s, func() (proto.SessionUsage, error) { return treeUsage(s.db, sessionID) })
}

// ReportedTokens are the totals an agent last reported; zero before its first report.
func (s *Store) ReportedTokens(ctx context.Context, sessionID, agentID string) (TokenTotals, error) {
	return call(ctx, s, func() (TokenTotals, error) { return reportedTokens(s.db, sessionID, agentID) })
}

// SetModelPrices replaces the prices of each provider the catalog has usable ones for. It fails
// without OpenAI's, which the cost estimates need, so that the caller asks again soon.
func (s *Store) SetModelPrices(ctx context.Context, catalog []byte) error {
	prices, err := parsePrices(catalog)
	if err != nil {
		return err
	}
	_, err = call(ctx, s, func() (none struct{}, err error) { return none, replacePrices(s.db, prices) })
	if err == nil && prices[codexRunner] == nil {
		err = &core.Error{Kind: core.Invalid, Message: "no usable OpenAI prices in catalog"}
	}
	return err
}

// OutputPrices are the prices of a million output tokens, in dollars.
func (s *Store) OutputPrices(ctx context.Context) (map[RunnerModel]float64, error) {
	return call(ctx, s, func() (map[RunnerModel]float64, error) { return outputPrices(s.db) })
}

// Usage adds up what agents spent in a range, with a breakdown and a series.
func (s *Store) Usage(ctx context.Context, query *UsageQuery) (*proto.Usage, error) {
	return call(ctx, s, func() (*proto.Usage, error) { return readUsage(s.db, query) })
}

// SessionUsage is what one root session's agents spent in the range, by role.
func (s *Store) SessionUsage(ctx context.Context, query *UsageQuery, rootID string) (*proto.UsageSession, error) {
	return call(ctx, s, func() (*proto.UsageSession, error) { return readSessionUsage(s.db, query, rootID) })
}

// Links lists the links between sessions and GitHub issues and pull requests that the filter
// admits, oldest first.
func (s *Store) Links(ctx context.Context, filter LinkFilter) ([]proto.WorkLink, error) {
	return call(ctx, s, func() ([]proto.WorkLink, error) { return readLinks(s.db, filter) })
}

// RecordedPullRequests lists every pull request any session recorded for the repo, newest first.
func (s *Store) RecordedPullRequests(ctx context.Context, repoID string) ([]RecordedPullRequest, error) {
	return call(ctx, s, func() ([]RecordedPullRequest, error) { return recordedPullRequests(s.db, repoID) })
}

// SessionsOnBranch lists the sessions whose worktree of the repo is on the branch.
func (s *Store) SessionsOnBranch(ctx context.Context, repoID, branch string) ([]string, error) {
	return call(ctx, s, func() ([]string, error) { return sessionsOnBranch(s.db, repoID, branch) })
}

// LastPullRequestNumber is the highest number among the pull requests recorded for a repo, in any
// session, whose URL starts with urlPrefix; 0 when there is none. This is how made-up pull
// requests are numbered in dry run.
func (s *Store) LastPullRequestNumber(ctx context.Context, repoID, urlPrefix string) (uint32, error) {
	return call(ctx, s, func() (uint32, error) { return lastPullRequestNumber(s.db, repoID, urlPrefix) })
}
