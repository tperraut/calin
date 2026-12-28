package store

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"calin/internal/core"
	"calin/internal/proto"
)

// Everything here runs while the caller holds its turn (see [Store]).

type logState struct {
	indexed
	// file is open while the session is being written to.
	file *os.File
	// live is there while somebody is subscribed.
	live *broadcast[*proto.Event]
	// upserted is when the session was last announced on the sessions feed.
	upserted time.Time
	// stale: events arrived since then, so an upsert is owed once the interval is over.
	stale bool
}

// appendLine writes a whole line at the end of the log, or nothing: half a line must not stay
// behind, the next event would be glued to it.
func (state *logState) appendLine(path string, line []byte) error {
	if state.file == nil {
		file, err := openForAppend(path)
		if err != nil {
			return err
		}
		state.file = file
	}
	if _, err := state.file.Write(line); err != nil {
		state.file.Truncate(state.logLen)
		return core.Storage(err)
	}
	return nil
}

func (state *logState) closeFile() {
	if state.file != nil {
		state.file.Close()
		state.file = nil
	}
}

// forget makes the next access catch up from the log. Subscribers are cut off so that they replay.
func (s *Store) forget(sessionID string) {
	state := s.logs[sessionID]
	state.closeFile()
	if state.live != nil {
		state.live.close()
	}
	delete(s.logs, sessionID)
}

func (s *Store) createSession(asked *NewSession) (*proto.Session, error) {
	id, now := s.ids.Next(), time.Now()
	session := &proto.Session{
		ID:             id,
		Title:          asked.Title,
		Prompt:         asked.Prompt,
		Status:         proto.SessionStatusQueued,
		Runner:         asked.Runner,
		SelectedModel:  asked.Model,
		Model:          asked.Model,
		Effort:         asked.Effort,
		AutoResume:     asked.AutoResume,
		Advisor:        asked.Advisor,
		Role:           asked.Role,
		PermissionMode: asked.PermissionMode,
		Workflow:       asked.Workflow,
		Issue:          asked.Issue,
		AutomationID:   asked.AutomationID,
		Usage:          &proto.SessionUsage{},
		RootSessionID:  id,
		CreatedAt:      now.UnixMilli(),
		UpdatedAt:      now.UnixMilli(),
	}
	if asked.Dispatch != nil {
		session.ParentSessionID = &asked.Dispatch.ParentSessionID
		session.RootSessionID = asked.Dispatch.RootSessionID
	}
	// Disk before index, like events: a rebuild must be able to find the session.
	if err := s.createSessionFiles(session, &asked.SessionSetup); err != nil {
		return nil, err
	}
	if err := insertSession(s.db, session); err != nil {
		return nil, err
	}
	// Queued, with nothing open: as the index reads it from now on.
	attention := proto.AttentionWorking
	session.Attention, session.ActiveTime = &attention, &proto.ActiveTime{}
	s.logs[id] = &logState{upserted: now}
	s.upserts.send(Feed{Session: session})
	return session, nil
}

func (s *Store) createSessionFiles(session *proto.Session, setup *SessionSetup) error {
	meta, err := encodeMeta(session, setup)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.home.SessionDir(session.ID), 0o777); err != nil {
		return core.Storage(err)
	}
	if err := os.WriteFile(s.home.MetaPath(session.ID), meta, 0o666); err != nil {
		return core.Storage(err)
	}
	log, err := os.Create(s.home.LogPath(session.ID))
	if err != nil {
		return core.Storage(err)
	}
	return core.Storage(log.Close())
}

func (s *Store) append(sessionID string, draft EventDraft) (*proto.Event, error) {
	state, err := s.load(sessionID)
	if err != nil {
		return nil, err
	}
	if err := s.writable(sessionID); err != nil {
		return nil, err
	}
	event := &proto.Event{
		ID:        s.ids.Next(),
		SessionID: sessionID,
		Seq:       state.headSeq + 1,
		TS:        time.Now().UnixMilli(),
		AgentID:   draft.AgentID,
		ParentID:  draft.ParentID,
		Body:      draft.Body,
	}
	line, err := proto.Marshal(event)
	if err != nil {
		return nil, core.EncodingFailure(err)
	}
	line = append(line, '\n')

	// Log first. The file is unbuffered: a written line is with the kernel and survives a crash of
	// this process.
	if err := state.appendLine(s.home.LogPath(sessionID), line); err != nil {
		s.forget(sessionID)
		return nil, err
	}

	// Only now may the index and the subscribers learn of the event.
	end := state.logLen + int64(len(line))
	err = s.db.transaction(func() error { return indexEvent(s.db, event, state.logLen, end) })
	if err != nil {
		// The log has the event and the index does not.
		s.forget(sessionID)
		return nil, err
	}
	state.indexed = indexed{event.Seq, end}
	if state.live != nil && !state.live.send(event) {
		state.live = nil
	}
	s.upsertAfter(sessionID, state, event.Body)
	return event, nil
}

// upsertAfter announces the session at once when a list shows what the event changed, and else at
// most once per interval.
func (s *Store) upsertAfter(sessionID string, state *logState, body proto.EventBody) {
	now := time.Now()
	due := state.upserted.Add(upsertInterval)
	if status, ok := body.(*proto.EventSessionStatus); ok && isClosed(status.Status) {
		// Nothing more is expected; do not hold a descriptor per finished session.
		state.closeFile()
	}
	if shownInLists(body) || !due.After(now) {
		s.upsert(sessionID, now)
		return
	}
	state.stale = true
	s.setTimer(due)
}

func isClosed(status proto.SessionStatus) bool {
	return status == proto.SessionStatusDone || status == proto.SessionStatusFailed ||
		status == proto.SessionStatusCancelled
}

func shownInLists(body proto.EventBody) bool {
	switch body.(type) {
	case *proto.EventSessionStatus, *proto.EventRepoAttached, *proto.EventAgentSpawned,
		*proto.EventAgentStatus, *proto.EventAgentSession, *proto.EventModelChanged,
		*proto.EventStepsSet, *proto.EventTodoChanged, *proto.EventWorkLinked,
		*proto.EventWorkUnlinked, *proto.EventSessionArchived, *proto.EventSessionPinned,
		*proto.EventSessionRenamed:
		return true
	case *proto.EventUserMessage, *proto.EventInputQueued, *proto.EventInputHanded,
		*proto.EventInputWithdrawn, *proto.EventItemStarted, *proto.EventItemDelta,
		*proto.EventItemCompleted, *proto.EventPlanUpdated, *proto.EventUsage,
		*proto.EventContextUsage, *proto.EventCompaction, *proto.EventIdleReturn,
		*proto.EventToolOutputMeasured, *proto.EventPermissionRequested,
		*proto.EventPermissionResolved, *proto.EventFileChanged, *proto.EventPullRequestOpened,
		*proto.EventPullRequestUpdated, *proto.EventMessageSent, *proto.EventMessageReceived,
		*proto.EventQuestionAsked, *proto.EventQuestionAnswered, *proto.EventWorkflowStarted,
		*proto.EventWorkflowNode, *proto.EventWorkflowFinished, *proto.EventLimits,
		*proto.EventEffortChanged, *proto.EventAutoResumeChanged, *proto.EventAdvisorChanged,
		*proto.EventAutoResumeArmed, *proto.EventIgnored, *proto.EventAttachmentsDeleted,
		*proto.EventWorktreeRemoved, *proto.EventWorktreeRestored, *proto.EventBranchDeleted,
		*proto.EventBuildFoldersFreed, *proto.EventRepoCommandsProposed, *proto.EventError:
	}
	return false
}

func (s *Store) upsert(sessionID string, now time.Time) {
	if state := s.logs[sessionID]; state != nil {
		state.upserted, state.stale = now, false
	}
	session, err := readSession(s.db, sessionID)
	if err != nil || session == nil {
		return
	}
	s.upserts.send(Feed{Session: session})
	if session.ParentSessionID == nil {
		return
	}
	// A root's attention covers its children: it may have changed too.
	if root, err := readSession(s.db, session.RootSessionID); err == nil && root != nil {
		s.upserts.send(Feed{Session: root})
	}
}

func (s *Store) setTimer(due time.Time) {
	if !s.timerSet {
		s.timer.Reset(time.Until(due))
		s.timerSet = true
	}
}

// flushUpserts sends the upserts that are owed and due, and sets the timer again for the others.
// The timer calls it.
func (s *Store) flushUpserts() {
	s.turn <- struct{}{}
	defer s.release()
	if s.closed {
		return
	}
	s.timerSet = false
	now := time.Now()
	var dueNow []string
	var next time.Time
	for id, state := range s.logs {
		if !state.stale {
			continue
		}
		if due := state.upserted.Add(upsertInterval); !due.After(now) {
			dueNow = append(dueNow, id)
		} else if next.IsZero() || due.Before(next) {
			next = due
		}
	}
	for _, id := range dueNow {
		s.upsert(id, now)
	}
	if !next.IsZero() {
		s.setTimer(next)
	}
}

// cut is the point where a subscription switches from the log to live delivery. Bytes start to
// end of the log are the backlog; live receives exactly the events after headSeq.
type cut struct {
	headSeq    uint64
	start, end int64
	live       *Live[*proto.Event]
}

func (s *Store) cut(sessionID string, afterSeq uint64) (*cut, error) {
	state, err := s.load(sessionID)
	if err != nil {
		return nil, err
	}
	at := &cut{headSeq: state.headSeq}
	if afterSeq < state.headSeq {
		start, found, err := logOffset(s.db, sessionID, afterSeq+1)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, core.CorruptLog(sessionID, fmt.Sprintf("event %d is not indexed", afterSeq+1))
		}
		at.start, at.end = start, state.logLen
	}
	if state.live == nil {
		state.live = newBroadcast[*proto.Event](liveBuffer)
	}
	at.live = state.live.subscribe()
	return at, nil
}

func readDetail(db *database, sessionID string) (*proto.SessionDetail, error) {
	session, err := readSession(db, sessionID)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, core.SessionNotFound(sessionID)
	}
	detail := &proto.SessionDetail{Session: *session}
	if detail.Agents, err = readAgents(db, sessionID); err != nil {
		return nil, err
	}
	if detail.Repos, err = sessionRepos(db, sessionID); err != nil {
		return nil, err
	}
	if detail.PullRequests, err = pullRequests(db, sessionID); err != nil {
		return nil, err
	}
	if detail.Links, err = readLinks(db, LinkFilter{SessionID: &sessionID}); err != nil {
		return nil, err
	}
	if detail.Steps, err = readSteps(db, sessionID); err != nil {
		return nil, err
	}
	return detail, nil
}

// setup reads the parts of the creation request that only session.json holds. A session whose file
// is gone or unreadable has none of them.
func (s *Store) setup(sessionID string) (*SessionSetup, error) {
	// The id may come straight from a client: ask the index before the disk.
	at, err := indexedUpTo(s.db, sessionID)
	if err != nil {
		return nil, err
	}
	if at == nil {
		return nil, core.SessionNotFound(sessionID)
	}
	data, err := os.ReadFile(s.home.MetaPath(sessionID))
	if err != nil {
		return &SessionSetup{}, nil
	}
	_, setup, err := decodeMeta(data)
	if err != nil {
		return &SessionSetup{}, nil
	}
	ids := s.imports[sessionID]
	ids.Attachments(setup.Repos)
	setup.Branches = ids.byRepo(setup.Branches)
	if setup.Dispatch != nil {
		setup.Dispatch.StartPoints = ids.byRepo(setup.Dispatch.StartPoints)
	}
	return setup, nil
}

// load makes sure the session's state is in memory and its index is level with its log.
func (s *Store) load(sessionID string) (*logState, error) {
	if state := s.logs[sessionID]; state != nil {
		return state, nil
	}
	// The id may come straight from a client: nothing touches the file system until the index
	// confirms the session exists.
	at, err := indexedUpTo(s.db, sessionID)
	if err != nil {
		return nil, err
	}
	if at == nil {
		return nil, core.SessionNotFound(sessionID)
	}
	size, err := logSize(s.home.LogPath(sessionID))
	if err != nil {
		return nil, err
	}
	if size < at.logLen {
		// The index describes events the log no longer has. The log wins.
		if err := resetSession(s.db, sessionID); err != nil {
			return nil, err
		}
		*at = indexed{}
	}
	if size > at.logLen {
		if err := s.replay(sessionID, at); err != nil {
			return nil, err
		}
	}
	state := &logState{indexed: *at}
	s.logs[sessionID] = state
	return state, nil
}

// replay indexes the log lines that follow at, and moves it to where the index stands after.
func (s *Store) replay(sessionID string, at *indexed) error {
	path := s.home.LogPath(sessionID)
	file, err := os.Open(path)
	if err != nil {
		return core.Storage(err)
	}
	defer file.Close()
	if _, err := file.Seek(at.logLen, io.SeekStart); err != nil {
		return core.Storage(err)
	}
	lines := newLineReader(file)
	var corrupt error
	err = s.db.transaction(func() (err error) {
		corrupt, err = s.indexLines(lines, path, sessionID, at)
		return err
	})
	if err != nil {
		return err
	}
	// What precedes a corrupt line is still good and stays indexed.
	return corrupt
}

// indexLines indexes the lines left, until the end, a torn last line or a corrupt one, which it
// returns.
func (s *Store) indexLines(lines *lineReader, path, sessionID string, at *indexed) (corrupt, err error) {
	for {
		line, whole, err := lines.next()
		if err == io.EOF {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !whole {
			// A crash interrupted the last write. Nobody saw that event, and the next append must
			// start on a line boundary.
			if _, imported := s.imports[sessionID]; imported {
				return nil, nil
			}
			return nil, core.Storage(os.Truncate(path, at.logLen))
		}
		event, corrupt := s.imports[sessionID].parseLine(line, sessionID, at.headSeq+1)
		if corrupt != nil {
			return corrupt, nil
		}
		end := at.logLen + int64(len(line)) + 1
		if err := indexEvent(s.db, event, at.logLen, end); err != nil {
			return nil, err
		}
		*at = indexed{event.Seq, end}
	}
}

// catchUp runs at startup: it drops index rows whose session is gone from disk, indexes sessions
// the index has never seen (all of them when calin.db was deleted) and catches up on events logged
// but not indexed before a crash.
func (s *Store) catchUp(importing bool) error {
	known, err := sessionIDs(s.db)
	if err != nil {
		return err
	}
	for _, id := range known {
		if !isDir(s.home.SessionDir(id)) {
			if err := deleteSession(s.db, id); err != nil {
				return err
			}
		}
	}
	entries, err := os.ReadDir(s.home.SessionsDir())
	if err != nil {
		return core.Storage(err)
	}
	for _, entry := range entries {
		id := entry.Name()
		if !core.IsULID(id) || !isDir(s.home.SessionDir(id)) {
			continue
		}
		// One unreadable session must not keep the others from loading.
		if err := s.readImport(id); err != nil {
			return err
		}
		if _, imported := s.imports[id]; importing && !imported {
			continue
		}
		if err := s.catchUpSession(id); err != nil {
			if importing {
				return err
			}
			if _, imported := s.imports[id]; imported {
				slog.Warn("could not index imported session", "session", id)
				continue
			}
			slog.Warn("could not index the session from its log", "session", id, "err", err)
		}
	}
	return nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (s *Store) catchUpSession(sessionID string) error {
	at, err := indexedUpTo(s.db, sessionID)
	if err != nil {
		return err
	}
	if at == nil {
		session, err := s.readMeta(sessionID)
		if session == nil || err != nil {
			return err
		}
		if session.Issue != nil {
			session.Issue.RepoID = s.imports[sessionID].Resolve(session.Issue.RepoID)
		}
		if err := insertSession(s.db, session); err != nil {
			return err
		}
	}
	_, err = s.load(sessionID)
	return err
}
