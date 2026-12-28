package manager

import (
	"net"
	"testing"

	"calin/internal/proto"
)

// The mock agent's demo directives under the real manager. The server serves the tool endpoint;
// here nothing answers on it, which shows what the manager does with the calls themselves.

// nobodyListening is a loopback URL where nothing listens.
func nobodyListening(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	defer listener.Close()
	return "http://" + listener.Addr().String() + "/api/v1/mcp"
}

type toolCall struct {
	Name   string
	Status proto.ItemStatus
}

func demoOutcome(events []*proto.Event) (texts []string, calls []toolCall) {
	for _, completed := range bodiesOf[*proto.EventItemCompleted](events) {
		if text, ok := completed.Item.Content.(*proto.ContentText); ok {
			texts = append(texts, text.Text)
		}
		if tool, ok := completed.Item.Content.(*proto.ContentTool); ok {
			calls = append(calls, toolCall{tool.Name, completed.Item.Status})
		}
	}
	return texts, calls
}

func TestWithoutAToolEndpointADirectiveSaysSoAndTheSessionRestsInReview(t *testing.T) {
	f := start(t, t.TempDir(), options{dryRun: true})
	for _, prompt := range []string{"Ship it demo: orchestrate", "Which one? demo: ask"} {
		id := f.session(prompt, "")
		events := f.until(id, 0, proto.SessionStatusReview)
		texts, calls := demoOutcome(events)
		equal(t, len(texts), 1)
		startsWith(t, texts[0], "Calin's tool endpoint is unavailable (none was given)")
		equal(t, len(calls), 0)
		equal(t, anyLabel(events, func(label string) bool { return label == "session_status:failed" }), false)
	}
}

func TestInAskModeThePolicyAllowsCalinsOwnToolsAndAFailedCallDoesNotEndTheTurn(t *testing.T) {
	f := start(t, t.TempDir(), options{dryRun: true})
	f.m.SetToolEndpoint(nobodyListening(t))
	id := f.create(requestIn(proto.PermissionModeAsk, "Ship it demo: orchestrate", "")).Session.ID
	events := f.until(id, 0, proto.SessionStatusReview)
	var names []string
	var allowed []*proto.EventPermissionResolved
	for _, asked := range bodiesOf[*proto.EventPermissionRequested](events) {
		names = append(names, asked.Request.ToolName)
		allowed = append(allowed, &proto.EventPermissionResolved{
			RequestID: asked.Request.ID, Decision: proto.PermissionDecisionAllow, By: proto.DecisionSourcePolicy,
		})
	}
	equal(t, names, []string{"mcp__calin__dispatch", "mcp__calin__dispatch", "mcp__calin__send_message"})
	equal(t, bodiesOf[*proto.EventPermissionResolved](events), allowed)
	// Nobody to wait for, and nothing answered on the endpoint: each call failed and the turn went on
	// to its end.
	equal(t, anyLabel(events, func(label string) bool { return label == "session_status:waiting" }), false)
	_, calls := demoOutcome(events)
	failed := proto.ItemStatusFailed
	equal(t, calls, []toolCall{{names[0], failed}, {names[1], failed}, {names[2], failed}})
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, len(sessions), 1)
}
