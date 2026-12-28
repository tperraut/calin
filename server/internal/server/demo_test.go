package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"calin/internal/proto"
)

const orchestrate = "Ship the health check demo: orchestrate"

var parts = []string{"Ship the health check: part A", "Ship the health check: part B"}

func (m *managed) startAs(prompt string, mode proto.PermissionMode) string {
	m.t.Helper()
	detail, err := m.manager.CreateSession(m.t.Context(), proto.CreateSessionRequest{Prompt: prompt, PermissionMode: &mode})
	check(m.t, err)
	return detail.Session.ID
}

// completed are the items of that kind the session finished, in order.
func completed[C proto.ItemContent](events []*proto.Event) (contents []C, ends []proto.ItemStatus) {
	for _, e := range events {
		if done, ok := e.Body.(*proto.EventItemCompleted); ok {
			if content, ok := done.Item.Content.(C); ok {
				contents, ends = append(contents, content), append(ends, done.Item.Status)
			}
		}
	}
	return contents, ends
}

func textsOf(events []*proto.Event) []string {
	var texts []string
	contents, _ := completed[*proto.ContentText](events)
	for _, content := range contents {
		texts = append(texts, content.Text)
	}
	return texts
}

func toolCalls(events []*proto.Event) []string {
	var calls []string
	contents, ends := completed[*proto.ContentTool](events)
	for i, content := range contents {
		calls = append(calls, content.Name+" "+string(ends[i]))
	}
	return calls
}

func says(start string) func(*proto.Event) bool {
	return func(e *proto.Event) bool {
		texts := textsOf([]*proto.Event{e})
		return len(texts) == 1 && strings.HasPrefix(texts[0], start)
	}
}

func received(events []*proto.Event, kind proto.MessageKind) []proto.AgentMessage {
	var messages []proto.AgentMessage
	for _, e := range events {
		if got, ok := e.Body.(*proto.EventMessageReceived); ok && got.Message.Kind == kind {
			messages = append(messages, got.Message)
		}
	}
	return messages
}

func waited(events []*proto.Event) bool {
	return slices.ContainsFunc(events, func(e *proto.Event) bool {
		changed, ok := e.Body.(*proto.EventSessionStatus)
		return ok && changed.Status == proto.SessionStatusWaiting
	})
}

func (m *managed) children(parent string) []proto.Session {
	m.t.Helper()
	sessions, err := m.manager.List(m.t.Context())
	check(m.t, err)
	children := slices.DeleteFunc(sessions, func(s proto.Session) bool { return s.ParentSessionID == nil || *s.ParentSessionID != parent })
	slices.SortFunc(children, func(a, b proto.Session) int { return strings.Compare(a.Title, b.Title) })
	return children
}

func (m *managed) graph(id string) *proto.Graph {
	m.t.Helper()
	graph, err := m.manager.Graph(m.t.Context(), id, nil)
	check(m.t, err)
	return graph
}

func nodeOf(t *testing.T, graph *proto.Graph, session string) proto.GraphNode {
	t.Helper()
	at := slices.IndexFunc(graph.Nodes, func(node proto.GraphNode) bool {
		return node.Kind == proto.NodeKindAgent && node.SessionID != nil && *node.SessionID == session
	})
	if at < 0 {
		t.Fatalf("no agent of %s in %+v", session, graph.Nodes)
	}
	return graph.Nodes[at]
}

// finishedTree checks what every orchestrated tree ends as, whatever the permission mode, and gives
// the lead's log.
func (m *managed) finishedTree(lead string) []*proto.Event {
	t := m.t
	t.Helper()
	events := m.until(lead, 0, says("Summary: "))
	m.reaches(lead, proto.SessionStatusReview)
	children := m.children(lead)
	equal(t, len(children), 2)
	for i, child := range children {
		equal(t, child.Title, parts[i])
		equal(t, child.RootSessionID, lead)
		m.reaches(child.ID, proto.SessionStatusReview)
		same(t, toolCalls(m.log(child.ID)), []string{"Edit completed", "mcp__calin__report completed"})
		wantIn(t, fileText(t, m.manager.Store().Home().WorkDir(child.ID), "calin-mock-notes.md"), "Part ")
	}
	equal(t, len(received(events, proto.MessageKindReport)), 2)
	texts := textsOf(events)
	equal(t, len(texts), 4)
	wantStart(t, texts[0], "I'll split \"Ship the health check\"")
	acknowledged := slices.Sorted(slices.Values(texts[1:3]))
	same(t, acknowledged, []string{"Got the report from \"" + parts[0] + "\".", "Got the report from \"" + parts[1] + "\"."})
	wantStart(t, texts[3], "Summary: All 2 parts are done: ")
	same(t, toolCalls(events), []string{"mcp__calin__dispatch completed", "mcp__calin__dispatch completed", "mcp__calin__send_message completed"})

	graph := m.graph(lead)
	equal(t, graph.Nodes[0].Kind, proto.NodeKindUser)
	top := nodeOf(t, graph, lead)
	equal(t, *top.ParentID, "user")
	var between []string
	for _, edge := range graph.Edges {
		if edge.Kind == proto.EdgeKindDispatched || edge.Kind == proto.EdgeKindReport {
			between = append(between, fmt.Sprint(edge.Kind, edge.From, edge.To))
		}
	}
	var want []string
	for _, child := range children {
		node := nodeOf(t, graph, child.ID)
		equal(t, *node.ParentID, top.ID)
		want = append(want, fmt.Sprint(proto.EdgeKindDispatched, top.ID, node.ID), fmt.Sprint(proto.EdgeKindReport, node.ID, top.ID))
	}
	slices.Sort(between)
	slices.Sort(want)
	same(t, between, want)
	agents := slices.DeleteFunc(slices.Clone(graph.Nodes), func(node proto.GraphNode) bool { return node.Kind != proto.NodeKindAgent })
	equal(t, len(agents), 3)
	return events
}

func TestDemoOrchestrate(t *testing.T) {
	s := serve(t, managedOptions{})
	lead := s.start(orchestrate)
	events := s.finishedTree(lead)
	// The lead never waited on the user: it rested in review between the dispatch and the reports.
	equal(t, waited(events), false)
	notes := received(events, proto.MessageKindNote)
	equal(t, len(notes), 1)
	wantStart(t, notes[0].Body, "Both parts are under way")

	// Asked of a child, the team is the same.
	for _, asked := range []string{lead, s.children(lead)[0].ID} {
		team, err := s.manager.Team(t.Context(), asked)
		check(t, err)
		equal(t, len(team), 3)
		equal(t, team[0].SessionID, lead)
		equal(t, *team[0].Role, "planner")
		equal(t, team[0].Runner, "mock")
		equal(t, team[0].State, proto.AttentionReview)
		equal(t, team[0].AgentID != nil, true)
		// Two briefs out, two reports in, and its note to the user.
		equal(t, team[0].MessageCount, 5)
		for _, member := range team[1:] {
			equal(t, member.Role == nil, true)
			equal(t, member.State, proto.AttentionReview)
			equal(t, member.MessageCount, 2)
			wantIn(t, member.Name, ": part ")
		}
	}
}

func isWaiting(e *proto.Event) bool {
	changed, ok := e.Body.(*proto.EventSessionStatus)
	return ok && changed.Status == proto.SessionStatusWaiting
}

func TestDemoInAskMode(t *testing.T) {
	s := serve(t, managedOptions{})
	lead := s.startAs(orchestrate, proto.PermissionModeAsk)
	// Each child asks the user about its edit, outside any repo: the only thing anyone is asked.
	for range 2 {
		var child string
		eventually(t, "no child waits for its edit", func() bool {
			children := s.children(lead)
			at := slices.IndexFunc(children, func(c proto.Session) bool { return c.Status == proto.SessionStatusWaiting })
			if at >= 0 {
				child = children[at].ID
			}
			return at >= 0
		})
		var edit *proto.PermissionRequest
		s.until(child, 0, func(e *proto.Event) bool {
			if asked, ok := e.Body.(*proto.EventPermissionRequested); ok && asked.Request.ToolName == "Edit" {
				edit = &asked.Request
			}
			return isWaiting(e)
		})
		// The root's row says its team waits on the user, whatever the lead does.
		equal(t, *s.get(lead).Session.Attention, proto.AttentionPermission)
		check(t, s.manager.ResolvePermission(t.Context(), child, edit.ID, proto.PermissionDecisionAllow, nil))
		s.reaches(child, proto.SessionStatusReview)
	}
	equal(t, waited(s.finishedTree(lead)), false)

	// Every call to Calin's tools asked, and the policy allowed it at once.
	ids := []string{lead}
	for _, child := range s.children(lead) {
		ids = append(ids, child.ID)
	}
	for _, id := range ids {
		var asked, allowed []string
		for _, e := range s.log(id) {
			if wanted, ok := e.Body.(*proto.EventPermissionRequested); ok && strings.HasPrefix(wanted.Request.ToolName, "mcp__calin__") {
				asked = append(asked, wanted.Request.ID)
			}
			if resolved, ok := e.Body.(*proto.EventPermissionResolved); ok &&
				resolved.Decision == proto.PermissionDecisionAllow && resolved.By == proto.DecisionSourcePolicy {
				allowed = append(allowed, resolved.RequestID)
			}
		}
		equal(t, len(asked) > 0, true)
		same(t, allowed, asked)
	}
}

func TestDemoAsk(t *testing.T) {
	s := serve(t, managedOptions{})
	id := s.start("Which database? demo: ask")
	var question proto.Question
	s.until(id, 0, func(e *proto.Event) bool {
		if asked, ok := e.Body.(*proto.EventQuestionAsked); ok {
			question = asked.Question
		}
		return isWaiting(e)
	})
	equal(t, question.Text, "Which way should I go for \"Which database?\"?")
	same(t, question.Options[:2], []string{"The simple way", "The thorough way"})
	// The third is a long sentence, as a real agent writes one.
	wantStart(t, question.Options[2], "The careful way: ")
	equal(t, len(question.Options[2]) > 120, true)
	check(t, s.manager.AnswerQuestion(t.Context(), id, question.ID, "The simple way", nil))
	events := s.until(id, 0, says("You answered:"))
	texts := textsOf(events)
	equal(t, texts[len(texts)-1], "You answered: The simple way. I'll go on with that.")
	same(t, toolCalls(events), []string{"mcp__calin__ask_user completed"})
	s.reaches(id, proto.SessionStatusReview)
}

func TestDemoNote(t *testing.T) {
	const body = "Half way: the notes file has its new line. The report follows."
	s := serve(t, managedOptions{})
	lead := s.start(orchestrate + " demo: note")
	events := s.until(lead, 0, says("Summary: "))
	child := s.children(lead)[1]
	equal(t, child.Title, parts[1])
	notes := slices.DeleteFunc(received(events, proto.MessageKindNote), func(m proto.AgentMessage) bool { return m.FromSessionID != child.ID })
	equal(t, len(notes), 1)
	equal(t, notes[0].Body, body)
	equal(t, slices.Contains(textsOf(events), "Noted the update from \""+parts[1]+"\"."), true)
	equal(t, slices.ContainsFunc(s.graph(lead).Edges, func(edge proto.GraphEdge) bool {
		return edge.Kind == proto.EdgeKindMessage && edge.Label != nil && *edge.Label == body
	}), true)
	s.reaches(lead, proto.SessionStatusReview)
}

func TestDemoQuestion(t *testing.T) {
	s := serve(t, managedOptions{})
	lead := s.start(orchestrate + " demo: question")
	events := s.until(lead, 0, says("Got the question from"))
	child := s.children(lead)[1].ID
	questions := received(events, proto.MessageKindQuestion)
	equal(t, len(questions), 1)
	equal(t, questions[0].FromSessionID, child)
	equal(t, questions[0].Body, "Should the new line go at the top of the notes file or the bottom?")
	graph := s.graph(lead)
	equal(t, slices.ContainsFunc(graph.Edges, func(edge proto.GraphEdge) bool { return edge.Kind == proto.EdgeKindQuestion }), true)
	// Its brief and its question at least; its edit and its tool calls.
	node := nodeOf(t, graph, child)
	equal(t, *node.MessageCount >= 2 && *node.ToolCallCount >= 2, true)
	s.reaches(lead, proto.SessionStatusReview)
}

func TestDemoOverload(t *testing.T) {
	s := serve(t, managedOptions{})
	id := s.start("Check the queue demo: overload")
	s.reviewed(id)
	s.reaches(id, proto.SessionStatusReview)
	equal(t, *s.get(id).Session.Model, "mock-2")
	events := s.log(id)
	var threads []string
	for _, e := range events {
		if begun, ok := e.Body.(*proto.EventAgentSession); ok {
			threads = append(threads, begun.NativeSessionID)
		}
	}
	equal(t, len(threads), 2)
	equal(t, threads[0], threads[1])
	equal(t, slices.Contains(textsOf(events), "The model resumed the work."), true)

	// Later children avoid the busy model.
	lead := s.start("Split the work demo: orchestrate")
	s.until(lead, 0, says("Summary: "))
	children := s.children(lead)
	equal(t, len(children), 2)
	for _, child := range children {
		equal(t, *child.Model, "mock-2")
	}
}

func TestDemoSteps(t *testing.T) {
	s := serve(t, managedOptions{})
	id := s.start("Export invoices demo: steps")
	s.reviewed(id)
	steps := s.get(id).Steps
	var states []string
	for _, step := range steps {
		states = append(states, step.Title+" "+string(step.State))
	}
	same(t, states, []string{"Plan done", "Implement done", "Test running"})
	equal(t, steps[0].SpentMS != nil, true)
	equal(t, steps[2].SpentMS == nil, true)
}
