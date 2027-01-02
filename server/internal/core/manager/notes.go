package manager

import (
	"context"
	"slices"
	"strings"

	"calin/internal/core"
	"calin/internal/core/briefing"
	"calin/internal/proto"
)

// NoteOutcome is what became of a message an agent sent.
type NoteOutcome struct {
	State NoteState
	// Status is that of the session it went to, when it is Unread.
	Status proto.SessionStatus
}

type NoteState int

const (
	// NoteDelivered is a note the other agent gets as its next input.
	NoteDelivered NoteState = iota
	// NoteUnread is a note to a session that is over: recorded, and nobody will act on it.
	NoteUnread
	// NoteShown is a note for the user.
	NoteShown
)

// noteRoute is where a message goes.
type noteRoute struct {
	sessionID string
	agentID   *string
	// handed is what the other agent is given; empty for a note to the user, which arrives where the
	// user reads: in the sender's session.
	handed string
}

// AgentSendMessage sends a note, or a question, for the agent: to `parent` (the agent that
// dispatched its session), to `user` (a note only: questions to the user go through `ask_user`), or
// to another session of its team by id. Invalid for a blank text, Missing for a recipient that is
// not in the agent's team.
func (m *Manager) AgentSendMessage(ctx context.Context, agent core.AgentRef, to, text string, question bool) (NoteOutcome, error) {
	to, text = strings.TrimSpace(to), strings.TrimSpace(text)
	switch {
	case text == "":
		return NoteOutcome{}, invalid("the message must not be blank")
	case to == "":
		return NoteOutcome{}, invalid("the recipient must be `parent`, `user` or the id of a session of your team")
	case to == "user" && question:
		return NoteOutcome{}, invalid("a question to the user goes through ask_user, which waits for the answer")
	}
	kind := proto.MessageKindNote
	if question {
		kind = proto.MessageKindQuestion
	}
	return ask(ctx, m, agent.SessionID, func(d *driver) (NoteOutcome, error) { return d.note(agent.AgentID, to, kind, text) })
}

func (d *driver) note(agentID, to string, kind proto.MessageKind, text string) (NoteOutcome, error) {
	var none NoteOutcome
	route, err := d.noteRoute(to, kind, text)
	if err != nil {
		return none, err
	}
	message := proto.AgentMessage{
		ID:            d.m.ids.Next(),
		Kind:          kind,
		FromSessionID: d.id,
		FromAgentID:   &agentID,
		ToSessionID:   route.sessionID,
		ToAgentID:     route.agentID,
		Body:          text,
		TS:            nowMS(),
	}
	sent, err := d.append(byAgent(&agentID, &proto.EventMessageSent{Message: message}, d.toolCause("send_message")))
	if err != nil {
		return none, err
	}
	if to == "user" {
		_, err := d.append(byCalin(&proto.EventMessageReceived{Message: message}, &sent.ID))
		return NoteOutcome{State: NoteShown}, err
	}
	other, err := d.m.store.Session(d.ctx, route.sessionID)
	if err != nil {
		return none, err
	}
	if err := d.deliver(delivery{message: message, cause: sent.ID, text: route.handed}); err != nil {
		return none, err
	}
	covered, err := d.m.isBelowArchived(d.ctx, &other.Session)
	if err != nil {
		return none, err
	}
	if covered || isOver(&other.Session) {
		return NoteOutcome{State: NoteUnread, Status: other.Session.Status}, nil
	}
	return NoteOutcome{State: NoteDelivered}, nil
}

func (d *driver) noteRoute(to string, kind proto.MessageKind, text string) (noteRoute, error) {
	switch to {
	case "user":
		return noteRoute{sessionID: d.id}, nil
	case "parent":
	default:
		return d.teamRoute(to, kind, text)
	}
	dispatch := d.setup.Dispatch
	if dispatch == nil {
		return noteRoute{}, missing("this session was not dispatched by another session, so it has no parent. Use `user` to leave a note for the user.")
	}
	handed := briefing.NoteFromChild(d.title, d.id, text)
	if kind == proto.MessageKindQuestion {
		handed = briefing.QuestionFrom(d.title, d.id, text)
	}
	return noteRoute{dispatch.ParentSessionID, &dispatch.AgentID, handed}, nil
}

// teamRoute is where a message to a session of the same team goes: a child, a sibling or the root.
// It is refused, with the team's sessions, for any other.
func (d *driver) teamRoute(id string, kind proto.MessageKind, text string) (noteRoute, error) {
	sessions, err := d.m.store.Sessions(d.ctx)
	if err != nil {
		return noteRoute{}, err
	}
	team := teammates(sessions, d.rootSessionID, d.id)
	target := sessionByID(team, id)
	if target == nil {
		return noteRoute{}, missing("%s is not `parent`, `user` or the id of a session of your team. %s", id, membersOf(team))
	}
	setup, err := d.m.store.Setup(d.ctx, id)
	if err != nil {
		return noteRoute{}, err
	}
	route := noteRoute{sessionID: id}
	if setup.Dispatch != nil {
		route.agentID = &setup.Dispatch.LeadAgentID
	} else {
		// The root: its lead, as on record.
		detail, err := d.m.store.Session(d.ctx, id)
		if err != nil {
			return noteRoute{}, err
		}
		if lead := leadOf(detail.Agents); lead != nil {
			route.agentID = &lead.id
		}
	}
	switch {
	case kind == proto.MessageKindQuestion:
		route.handed = briefing.QuestionFrom(d.title, d.id, text)
	case samePtr(target.ParentSessionID, &d.id):
		route.handed = briefing.NoteFromParent(d.title, text)
	default:
		route.handed = briefing.NoteFromTeam(d.title, d.id, text)
	}
	return route, nil
}

// membersOf names the sessions of a team, oldest first.
func membersOf(team []proto.Session) string {
	if len(team) == 0 {
		return "Your team has no other session."
	}
	var members []string
	for _, session := range slices.Backward(team) {
		members = append(members, session.ID+" (\""+session.Title+"\")")
	}
	return "The other sessions of your team: " + strings.Join(members, ", ") + "."
}

// delivery is a message on its way to another session.
type delivery struct {
	message proto.AgentMessage
	// cause is the event that sent it, in the other session's log.
	cause string
	// text is what the agent there is handed.
	text string
	// ended is how the child behind a report ended.
	ended *childEnd
}

// deliver posts a message to the session it is for. Nobody waits for it to arrive.
func (d *driver) deliver(one delivery) error {
	m, rootID := d.m, d.rootSessionID
	arrived := m.messages.begin(rootID)
	return m.post(one.message.ToSessionID, command{
		run: func(d *driver) bool {
			defer m.background.start(func(ctx context.Context) {
				arrived()
				m.finishDelivered(ctx, rootID)
			})
			return d.goesOn(d.receive(&one), "could not deliver a message")
		},
		drop: arrived,
	})
}

// receive records a message from another session, then hands it to the agent as its next input, at
// once when it is idle. A session that is over records it and starts nothing.
func (d *driver) receive(one *delivery) error {
	received, err := d.append(byCalin(&proto.EventMessageReceived{Message: one.message}, &one.cause))
	if err != nil {
		return err
	}
	if err := d.readBelowArchived(); err != nil {
		return err
	}
	if d.archived || d.belowArchived || isCutShort(d.status) {
		// Nothing starts for it; the agent gets it if the user goes on.
		d.inbox.notes = append(d.inbox.notes, one.text)
		return nil
	}
	// The report of a child a workflow node dispatched is that node's result: the lead agent gets no
	// turn for it.
	if one.ended != nil && d.workflow.awaits(one.message.FromSessionID) {
		d.childEnded(one.message.FromSessionID, one.message.Body, *one.ended)
		return nil
	}
	return d.handOn(newInput(one.text, received.ID))
}
