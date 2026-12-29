package store

import (
	"cmp"
	"io"
	"math"
	"os"
	"slices"
	"strings"

	"calin/internal/core"
	"calin/internal/proto"
)

const (
	recentRows = 60
	pageBlocks = 30
)

// itemKind says how the conversation shows an item; empty for an event that is not about one.
func itemKind(body proto.EventBody) string {
	var item *proto.Item
	if started, ok := body.(*proto.EventItemStarted); ok {
		item = &started.Item
	} else if completed, ok := body.(*proto.EventItemCompleted); ok {
		item = &completed.Item
	} else {
		return ""
	}
	switch content := item.Content.(type) {
	case *proto.ContentTool:
		if len(content.Locations) > 0 {
			return "located_tool"
		}
		return "tool"
	case *proto.ContentText:
		if strings.TrimSpace(content.Text) != "" {
			return "text"
		}
	case *proto.ContentReasoning:
	}
	return "hidden"
}

// conversationKeys names the row of the conversation the event belongs to, and the tool call it
// is about when that row needs it. Both are empty for none.
func conversationKeys(event *proto.Event) (key string, tool *string) {
	switch body := event.Body.(type) {
	case *proto.EventUserMessage:
		return "user:" + event.ID, nil
	case *proto.EventInputQueued:
		return "user:" + body.InputID, nil
	case *proto.EventInputHanded:
		return "user:" + body.InputID, nil
	case *proto.EventInputWithdrawn:
		return "user:" + body.InputID, nil
	case *proto.EventItemStarted:
		return itemKeys(&body.Item)
	case *proto.EventItemCompleted:
		return itemKeys(&body.Item)
	case *proto.EventItemDelta:
		return "item:" + body.ItemID, nil
	case *proto.EventQuestionAsked:
		return "question:" + body.Question.ID, nil
	case *proto.EventQuestionAnswered:
		return "question:" + body.QuestionID, nil
	case *proto.EventPermissionRequested:
		return "permission:" + body.Request.ID, body.Request.ItemID
	case *proto.EventPermissionResolved:
		return "permission:" + body.RequestID, nil
	case *proto.EventMessageSent:
		return messageKey(&body.Message), nil
	case *proto.EventMessageReceived:
		return messageKey(&body.Message), nil
	case *proto.EventError, *proto.EventRepoCommandsProposed, *proto.EventBuildFoldersFreed:
		return event.ID, nil
	case *proto.EventSessionStatus, *proto.EventAgentSpawned, *proto.EventAgentStatus,
		*proto.EventAgentSession, *proto.EventPlanUpdated, *proto.EventUsage,
		*proto.EventContextUsage, *proto.EventCompaction, *proto.EventIdleReturn,
		*proto.EventToolOutputMeasured, *proto.EventRepoAttached, *proto.EventFileChanged,
		*proto.EventPullRequestOpened, *proto.EventPullRequestUpdated, *proto.EventWorkLinked,
		*proto.EventWorkUnlinked, *proto.EventWorkflowStarted, *proto.EventWorkflowNode,
		*proto.EventWorkflowFinished, *proto.EventLimits, *proto.EventSessionArchived,
		*proto.EventSessionPinned, *proto.EventSessionRenamed, *proto.EventStepsSet,
		*proto.EventTodoChanged, *proto.EventModelChanged, *proto.EventEffortChanged,
		*proto.EventAutoResumeChanged, *proto.EventAdvisorChanged, *proto.EventAutoResumeArmed,
		*proto.EventIgnored, *proto.EventAttachmentsDeleted, *proto.EventWorktreeRemoved,
		*proto.EventWorktreeRestored, *proto.EventBranchDeleted:
	}
	return "", nil
}

func itemKeys(item *proto.Item) (key string, tool *string) {
	if content, ok := item.Content.(*proto.ContentTool); ok && content.ToolKind == proto.ToolKindTask {
		tool = &item.ID
	}
	return "item:" + item.ID, tool
}

func messageKey(message *proto.AgentMessage) string {
	if message.Kind == proto.MessageKindDispatch {
		return "dispatch:" + message.ID
	}
	return "message:" + message.ID
}

// position is where an event is in its session's log.
type position struct {
	seq    uint64
	offset int64
}

// conversationRow is one row of the conversation and the events that make it.
type conversationRow struct {
	events []position
	// pending is a call still running or a question still open.
	pending bool
	// context is kept however old the row is.
	context bool
	agent   *string
	task    bool
	isCall  bool
	hidden  bool
	// tool is the call a permission request is about.
	tool *string
}

func (c *conversationRow) start() uint64 { return c.events[0].seq }

func (c *conversationRow) record(kind string, at position, event *row) {
	if len(c.events) == 0 {
		c.agent = event.optionalText(5)
	}
	switch kind {
	case "item_started", "item_completed":
		c.pending = kind == "item_started"
		if !c.pending && len(c.events) > 1 {
			c.events = c.events[:1]
		}
		c.task = c.task || !event.isNull(4)
		item := event.text(6)
		c.isCall = item == "tool" || item == "located_tool"
		c.hidden = item == "hidden"
		c.context = c.task || item == "located_tool"
	case "permission_requested":
		c.tool, c.pending = event.optionalText(4), true
	case "error":
		c.context = true
	case "input_queued", "question_asked":
		c.pending = true
	case "input_handed", "permission_resolved", "question_answered":
		c.pending = false
	}
	c.events = append(c.events, at)
}

type conversationRows map[string]*conversationRow

func (rows conversationRows) record(key, kind string, at position, event *row) {
	c := rows[key]
	switch kind {
	case "input_withdrawn":
		delete(rows, key)
		return
	case "input_queued", "input_handed", "item_delta":
		if c == nil {
			return
		}
	}
	if c == nil {
		c = new(conversationRow)
		rows[key] = c
	}
	c.record(kind, at, event)
}

// selection is the part of a conversation a client shows first, and where its events are.
type selection struct {
	snapshot  proto.ConversationSnapshot
	positions []position
}

func countTraffic(snapshot *proto.ConversationSnapshot, kind string) {
	switch kind {
	case "user_message":
		snapshot.Prompts++
	case "question_asked":
		snapshot.Questions++
	}
}

func fullConversation(headSeq uint64, events []*proto.Event) *proto.ConversationSnapshot {
	snapshot := &proto.ConversationSnapshot{HeadSeq: headSeq, RecentFrom: 1, Events: make([]proto.Event, len(events))}
	for i, event := range events {
		countTraffic(snapshot, eventKind(event.Body))
		snapshot.Events[i] = *event
	}
	return snapshot
}

func selectConversation(db *database, sessionID string, headSeq uint64) (*selection, error) {
	session := text(sessionID)
	resets := make(map[uint64]bool)
	err := db.query("SELECT seq FROM usage WHERE session_id = ?1 AND counter_reset", func(r *row) bool {
		resets[r.unsigned(0)] = true
		return true
	}, session)
	if err != nil {
		return nil, err
	}
	// What the latest of its kind replaces, for one agent.
	type reading struct {
		kind  string
		agent value
	}
	found := &selection{snapshot: proto.ConversationSnapshot{HeadSeq: headSeq}}
	rows, latest := make(conversationRows), make(map[reading]position)
	err = db.query(`SELECT seq, log_offset, kind, conversation_key, tool_item_id, agent_id, item_kind 
         FROM events WHERE session_id = ?1 
           AND kind NOT IN ('limits', 'tool_output_measured', 'ignored', 'compaction', 'idle_return') 
         ORDER BY seq`, func(event *row) bool {
		at := position{event.unsigned(0), event.integer(1)}
		kind := event.text(2)
		countTraffic(&found.snapshot, kind)
		if !event.isNull(3) {
			rows.record(event.text(3), kind, at, event)
			return true
		}
		switch kind {
		case "context_usage", "agent_status", "usage":
			key := reading{kind, optionalText(event.optionalText(5))}
			if kind == "usage" && (key.agent == nil || resets[at.seq]) {
				if before, ok := latest[key]; ok {
					found.positions = append(found.positions, before)
					delete(latest, key)
				}
				found.positions = append(found.positions, at)
			} else {
				latest[key] = at
			}
		case "plan_updated":
			latest[reading{kind: kind}] = at
		default:
			found.positions = append(found.positions, at)
		}
		return true
	}, session)
	if err != nil {
		return nil, err
	}
	for _, at := range latest {
		found.positions = append(found.positions, at)
	}
	groups, err := subagentStarts(db, session, rows)
	if err != nil {
		return nil, err
	}
	found.snapshot.RecentFrom = found.addRecent(rows, groups)
	found.snapshot.HasOlder = found.snapshot.RecentFrom > 1
	slices.SortFunc(found.positions, func(a, b position) int { return cmp.Compare(a.seq, b.seq) })
	return found, nil
}

// subagentStarts gives the event each subagent's work starts at: the call that delegated to it,
// or its own first one when that came earlier.
func subagentStarts(db *database, session value, rows conversationRows) (map[string]uint64, error) {
	type spawn struct {
		id    string
		under *string
		seq   uint64
		cause *string
	}
	spawns, err := queryAll(db, `SELECT a.id, a.parent_agent_id, a.spawned_seq, cause.conversation_key 
         FROM agents a 
         JOIN events spawn ON spawn.session_id = a.session_id AND spawn.seq = a.spawned_seq 
         LEFT JOIN events cause ON cause.session_id = a.session_id AND cause.id = spawn.parent_id 
         WHERE a.session_id = ?1 AND a.kind = 'subagent' ORDER BY a.spawned_seq`, func(r *row) spawn {
		return spawn{r.text(0), r.optionalText(1), r.unsigned(2), r.optionalText(3)}
	}, session)
	if err != nil || len(spawns) == 0 {
		return nil, err
	}
	var tasks []*conversationRow
	for _, row := range rows {
		if row.task {
			tasks = append(tasks, row)
		}
	}
	groups, taken := make(map[string]uint64), make(map[uint64]bool)
	for _, spawn := range spawns {
		start := uint64(math.MaxUint64)
		if spawn.cause != nil && rows[*spawn.cause] != nil && rows[*spawn.cause].task {
			start = rows[*spawn.cause].start()
		} else {
			latest := uint64(0)
			for _, task := range tasks {
				running := task.pending || task.events[len(task.events)-1].seq > spawn.seq
				if running && sameAgent(task.agent, spawn.under) && !taken[task.start()] &&
					task.start() < spawn.seq && task.start() > latest {
					latest = task.start()
					start = latest
				}
			}
		}
		taken[start] = true
		groups[spawn.id] = start
	}
	for _, row := range rows {
		if row.agent == nil {
			continue
		}
		if start, ok := groups[*row.agent]; ok {
			groups[*row.agent] = min(start, row.start())
		}
	}
	return groups, nil
}

func sameAgent(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// addRecent adds the events of the newest rows, and of the older ones a client needs, and returns
// the sequence number the recent part starts at.
func (s *selection) addRecent(rows conversationRows, groups map[string]uint64) (recentFrom uint64) {
	for key, row := range rows {
		if row.tool == nil {
			continue
		}
		if call := rows["item:"+*row.tool]; call != nil {
			call.events = append(call.events, row.events...)
			call.pending = call.pending || row.pending
			delete(rows, key)
		}
	}
	type keyed struct {
		key string
		*conversationRow
	}
	newestFirst := make([]keyed, 0, len(rows))
	for key, row := range rows {
		newestFirst = append(newestFirst, keyed{key, row})
	}
	slices.SortFunc(newestFirst, func(a, b keyed) int { return cmp.Compare(b.start(), a.start()) })
	groupStart := uint64(math.MaxUint64)
	blocks, inCalls := 0, false
	recentFrom = 1
	for i, row := range newestFirst {
		var group uint64
		grouped := false
		if row.agent != nil {
			group, grouped = groups[*row.agent]
		}
		visible := !row.hidden && !grouped
		keep := i < recentRows || blocks < pageBlocks || inCalls && (!visible || row.isCall) ||
			row.start() >= groupStart
		if keep {
			if grouped {
				groupStart = min(groupStart, group)
			}
			if visible {
				if !inCalls || !row.isCall {
					blocks++
				}
				inCalls = row.isCall
			}
		} else if recentFrom == 1 {
			recentFrom = row.start() + 1
			inCalls = false
		}
		if keep || row.pending || row.context || strings.HasPrefix(row.key, "dispatch:") {
			s.positions = append(s.positions, row.events...)
		}
	}
	return recentFrom
}

// read fetches the selected events from the log.
func (s *selection) read(path, sessionID string, ids RepoIDs) (*proto.ConversationSnapshot, error) {
	snapshot := &s.snapshot
	if len(s.positions) == 0 {
		return snapshot, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, core.Storage(err)
	}
	defer file.Close()
	lines := newLineReader(file)
	offset := int64(0)
	snapshot.Events = make([]proto.Event, len(s.positions))
	for i, at := range s.positions {
		if skipped := at.offset - offset; skipped <= int64(lines.buffered.Buffered()) {
			lines.buffered.Discard(int(skipped))
		} else {
			if _, err := file.Seek(at.offset, io.SeekStart); err != nil {
				return nil, core.Storage(err)
			}
			lines.buffered.Reset(file)
		}
		line, _, err := lines.next()
		if err != nil && err != io.EOF {
			return nil, err
		}
		event, err := ids.parseLine(line, sessionID, at.seq)
		if err != nil {
			return nil, err
		}
		snapshot.Events[i] = *event
		offset = at.offset + int64(len(line)) + 1
	}
	return snapshot, nil
}
