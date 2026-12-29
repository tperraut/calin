package agents

import (
	"reflect"
	"slices"
	"testing"

	"calin/internal/proto"
)

func TestCodexTurnBoundaries(t *testing.T) {
	c := newCodex(StartParams{}, "codex-1")
	notify(c, "turn/started", obj{"turn": obj{"id": "u"}})
	if len(c.interrupt()) != 0 {
		t.Fatal("interrupted without a thread")
	}
	c = openCodex(t, StartParams{})
	if len(c.interrupt()) != 0 {
		t.Fatal("no turn yet")
	}
	endTurn(c, "t", "interrupted")
	if r := c.line(`{"id":3,"result":{"turn":{"id":"a"}}}`); len(r.writes) != 0 {
		t.Fatal(r)
	}
	notify(c, "error", obj{"turnId": "a", "error": obj{"message": "stale"}})
	notify(c, "turn/started", obj{"turn": obj{"id": "b"}})
	if out := endTurn(c, "t", "failed").outputs; !reflect.DeepEqual(out, []Output{failed("the turn failed"), TurnEnded{}}) {
		t.Fatal(out)
	}
	if len(c.interrupt()) != 0 {
		t.Fatal("ended turn still interruptible")
	}
	c.compact()
	if r := c.line(`{"id":4,"error":{"code":-32000,"message":"busy"}}`); !c.canCompact() || !reflect.DeepEqual(r.outputs, []Output{failed("busy"), TurnEnded{}}) {
		t.Fatal(r)
	}
	c = openCodex(t, StartParams{})
	notify(c, "turn/started", obj{"turn": obj{"id": "u"}})
	notify(c, "error", obj{"turnId": "u", "willRetry": true, "error": obj{"codexErrorInfo": "serverOverloaded"}})
	ask := request(c, "t", "x", 1)
	if out := endTurn(c, "t", "interrupted").outputs; !slices.Equal(out, []Output{TurnEnded{}}) || c.decide(Decision{RequestID: ask.Request.ID}) != nil {
		t.Fatal(out)
	}
}

func TestCodexSpent(t *testing.T) {
	for _, tc := range []struct {
		cause   string
		windows obj
		want    []Output
	}{
		{"usageLimitExceeded", obj{"primary": obj{"windowDurationMins": 300, "usedPercent": 100, "resetsAt": 1800000000}}, []Output{LimitReached{Window: new("five_hour"), ResetsAt: new(int64(1800000000000))}}},
		{"usageLimitExceeded", nil, []Output{LimitReached{}}},
		{"rateLimitExceeded", nil, nil},
	} {
		c := openCodex(t, StartParams{})
		notify(c, "turn/started", obj{"turn": obj{"id": "u"}})
		notify(c, "account/rateLimits/updated", obj{"rateLimits": tc.windows})
		cause := obj{"message": "You've hit your usage limit.", "codexErrorInfo": tc.cause}
		if r := notify(c, "error", obj{"turnId": "u", "error": cause, "willRetry": true}); !slices.Equal(r.outputs, []Output{RetryOther}) {
			t.Fatal(r)
		}
		notify(c, "error", obj{"turnId": "u", "error": cause})
		want := append([]Output{failed(cause.str("message"))}, tc.want...)
		if out := endTurn(c, "t", "failed").outputs; !reflect.DeepEqual(out, append(want, TurnEnded{})) {
			t.Fatal(out)
		}
	}
}

func TestCodexTerminalOverload(t *testing.T) {
	err := obj{"message": "busy", "codexErrorInfo": "serverOverloaded"}
	for _, where := range []string{"error", "completion", "both"} {
		c := openCodex(t, StartParams{})
		notify(c, "turn/started", obj{"turn": obj{"id": "u"}})
		if where != "completion" {
			if r := notify(c, "error", obj{"turnId": "u", "error": err}); len(r.outputs) != 0 {
				t.Fatal(r)
			}
		}
		turn := obj{"id": "u", "status": "failed"}
		if where != "error" {
			turn["error"] = err
		}
		if out := notify(c, "turn/completed", obj{"turn": turn}).outputs; !reflect.DeepEqual(out, []Output{failed("busy"), OverloadFailed, TurnEnded{}}) {
			t.Fatal(where, out)
		}
	}
}

func TestCodexForeignItems(t *testing.T) {
	c := openCodex(t, StartParams{})
	if out := endTurn(c, "child", "completed").outputs; len(out) != 0 {
		t.Fatal(out)
	}
	if out := endTurn(c, "t", "failed").outputs; !reflect.DeepEqual(out, []Output{failed("the turn failed"), TurnEnded{}}) {
		t.Fatal(out)
	}
	for _, method := range []string{"item/started", "item/completed"} {
		if r := notify(c, method, obj{"threadId": "child", "item": obj{"id": "i", "type": "agentMessage", "text": "foreign"}}); len(r.outputs) != 0 {
			t.Fatal(r)
		}
	}
	childTurn(c)
	endTurn(c, "child", "completed")
	spawnChild(c)
	if len(c.finish()) > 0 {
		t.Fatal("started a completed turn")
	}
	c = withChild(t)
	p := codexCommand(c, "child", "owned")
	p["threadId"] = "t"
	if out := notify(c, "item/completed", p).outputs; len(out) != 1 || out[0].(SubagentEvent).Key != "c1" {
		t.Fatal(out)
	}
	notify(c, "item/completed", obj{"threadId": "child", "item": obj{"type": "subAgentActivity", "id": "sub", "kind": "started", "agentThreadId": "grandchild"}})
	notify(c, "turn/started", obj{"threadId": "grandchild", "turn": obj{"id": "g1"}})
	if out := c.finish(); !slices.Equal(out, []Output{SubagentEnded{Key: "g1"}, SubagentEnded{Key: "c1"}}) {
		t.Fatal(out)
	}
}

func TestCodexInterruptedBackground(t *testing.T) {
	c := openCodex(t, StartParams{})
	codexCommand(c, "t", "a")
	ask := request(c, "t", "a", 1)
	c.decide(Decision{RequestID: ask.Request.ID, Decision: proto.PermissionDecisionAllow})
	request(c, "t", "a", 2)
	notify(c, "thread/tokenUsage/updated", obj{"threadId": "t", "tokenUsage": obj{}})
	out := notify(c, "item/started", obj{"threadId": "t", "item": obj{"type": "reasoning", "id": "r"}}).outputs
	if len(out) != 2 || out[0].(SubagentStart).Key != "codex-1-a" {
		t.Fatal(out)
	}
	out = endTurn(c, "t", "interrupted").outputs
	if out[0].(Event).Body.(*proto.EventItemCompleted).Item.Status != proto.ItemStatusCompleted {
		t.Fatal(out)
	}
}

func TestCodexToolOutputs(t *testing.T) {
	for _, tc := range []struct {
		item   obj
		kind   proto.ToolKind
		title  string
		output *string
	}{
		{obj{"type": "mcpToolCall", "server": "calin", "tool": "list_repos", "arguments": obj{}, "result": obj{"content": []obj{{"type": "text", "text": "Calin knows 0 repos."}}}}, proto.ToolKindOther, "list_repos", new("Calin knows 0 repos.")},
		{obj{"type": "mcpToolCall", "tool": "read", "error": obj{"message": "no such repo"}}, proto.ToolKindOther, "read", new("no such repo")},
		{obj{"type": "mcpToolCall", "tool": "list", "result": obj{"structured": 1}}, proto.ToolKindOther, "list", new(`{"structured":1}`)},
		{obj{"type": "webSearch", "query": "calin"}, proto.ToolKindFetch, "calin", nil},
		{obj{"type": "fileChange", "changes": []any{}}, proto.ToolKindEdit, "", nil},
	} {
		c := openCodex(t, StartParams{Cwd: "/work"})
		tc.item["id"] = "i"
		out := notify(c, "item/completed", obj{"threadId": "t", "item": tc.item}).outputs
		tool := out[1].(Event).Body.(*proto.EventItemCompleted).Item.Content.(*proto.ContentTool)
		if tc.title == "list_repos" && (tool.Name != "mcp__calin__list_repos" || string(tool.Input) != "{}" || len(tool.Locations) != 0) {
			t.Fatal(tool)
		}
		if tool.ToolKind != tc.kind || tool.Title != tc.title || !same(tool.Output, tc.output) {
			t.Fatal(tool)
		}
	}
}
