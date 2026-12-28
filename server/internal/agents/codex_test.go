package agents

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"calin/internal/proto"
)

func openCodex(t *testing.T, p StartParams) *codex {
	t.Helper()
	c := newCodex(p, "codex-1")
	c.open("first")
	r := c.line(`{"id":1,"result":{}}`)
	if len(r.writes) != 2 || r.writes[1]["method"] != "thread/start" {
		t.Fatal(r)
	}
	r = c.line(`{"id":2,"result":{"thread":{"id":"t"},"model":"m"}}`)
	if n := r.outputs[0].(NativeSession); n.ID != "t" || *n.Model != "m" {
		t.Fatal(n)
	}
	return c
}

func TestCodexOpening(t *testing.T) {
	for _, tc := range []struct {
		mode                  proto.PermissionMode
		policy, sandbox, turn string
	}{
		{proto.PermissionModeAsk, "untrusted", "read-only", "readOnly"},
		{proto.PermissionModeAcceptEdits, "untrusted", "workspace-write", "workspaceWrite"},
		{proto.PermissionModeAutonomous, "never", "danger-full-access", "dangerFullAccess"},
	} {
		c := newCodex(StartParams{PermissionMode: tc.mode, Cwd: "/work", AddDirs: []string{"/lib"}, SystemPrompt: new("brief"), ToolEndpoint: new("http://x/secret"), Effort: new(proto.EffortMedium)}, "p")
		if strings.Contains(fmt.Sprintf("%#v", c), "secret") {
			t.Fatal("secret shown")
		}
		c.open("first")
		if c.compact() != nil || len(c.userMessage("newer")) != 0 || len(c.interrupt()) != 0 {
			t.Fatal("early writes")
		}
		r := c.line(`{"id":1,"result":{}}`)
		p := object(parse(string(raw(r.writes[1])))).child("params")
		if p["sandbox"] != tc.sandbox || p["approvalPolicy"] != tc.policy || p["developerInstructions"] != "brief" || p.child("config").child("mcp_servers.calin")["url"] != "http://x/secret" {
			t.Fatal("wrong thread")
		}
		r = c.line(`{"id":2,"result":{"thread":{"id":"t"}}}`)
		for _, m := range []obj{r.writes[0], c.userMessage("newer")[0]} {
			p := object(parse(string(raw(m)))).child("params")
			if p["effort"] != "medium" || turnText(p) != "newer" || p.child("sandboxPolicy")["type"] != tc.turn {
				t.Fatal(p)
			}
			policy := p.child("sandboxPolicy")
			if tc.mode == proto.PermissionModeAcceptEdits {
				equalJSON(t, policy["writableRoots"], `["/work","/lib"]`)
			} else if policy.has("writableRoots") {
				t.Fatal(policy)
			}
		}
		r = c.line(`{"id":3,"result":{"turn":{"id":"u"}}}`)
		equalJSON(t, r.writes[0], `{"id":5,"method":"turn/interrupt","params":{"threadId":"t","turnId":"u"}}`)
	}
	for _, effort := range []*proto.Effort{nil, new(proto.EffortXhigh)} {
		p := openCodex(t, StartParams{Effort: effort}).userMessage("again")[0].child("params")
		if p.has("effort") != (effort != nil) || effort != nil && p["effort"] != "xhigh" {
			t.Fatal(p)
		}
	}
}

func TestCodexErrorsAndCompaction(t *testing.T) {
	resume := newCodex(StartParams{Resume: new("gone")}, "p")
	resume.open("go")
	if r := resume.line(`{"id":1,"result":{}}`); r.writes[1]["method"] != "thread/resume" {
		t.Fatal(r)
	}
	if r := resume.line(`{"id":2,"error":{"code":-32600,"message":"no rollout"}}`); r.fatal == nil || *r.fatal != "no rollout" || !reflect.DeepEqual(r.outputs, []Output{failed("no rollout")}) {
		t.Fatal(r)
	}
	start := newCodex(StartParams{}, "p")
	start.open("go")
	if r := start.line(`{"id":1,"error":{}}`); r.fatal == nil || *r.fatal != "the request failed" {
		t.Fatal(r)
	}
	for _, response := range []string{`{"id":2,"result":{}}`, `{"id":2,"error":{"message":"bad thread"}}`} {
		c := newCodex(StartParams{}, "p")
		c.open("work")
		c.line(`{"id":1,"result":{}}`)
		if r := c.line(response); r.fatal == nil || len(r.outputs) != 1 || strings.Contains(response, "result") && *r.fatal != "codex started no thread" {
			t.Fatal(r)
		}
	}
	c := newCodex(StartParams{ToolEndpoint: new("http://x/secret")}, "p")
	c.open("work")
	if r := c.line(`{"id":1,"error":{"message":"bad http://x/secret"}}`); r.fatal == nil || *r.fatal != "bad <calin tool endpoint>" {
		t.Fatal("not redacted")
	}
	c = openCodex(t, StartParams{})
	r := c.line(`{"id":3,"error":{"message":"busy"}}`)
	if r.fatal != nil || len(r.outputs) != 2 || r.outputs[0].(Event).Body.(*proto.EventError).Message != "busy" || r.outputs[1] != (TurnEnded{}) {
		t.Fatal(r)
	}
	equalJSON(t, c.compact(), `{"id":4,"method":"thread/compact/start","params":{"threadId":"t"}}`)
	r = c.line(`{"id":4,"error":{"code":-32601}}`)
	again := c.userMessage("again")[0]
	if c.canCompact() || c.compact() != nil || r.fatal != nil || len(r.outputs) != 2 || r.outputs[1] != (TurnEnded{}) || again["method"] != "turn/start" || again.child("params").child("sandboxPolicy")["type"] != "readOnly" {
		t.Fatal(r)
	}
	for _, line := range []string{`{"method":"item/started","params":{"item":{"type":"contextCompaction"}}}`, `{"method":"item/completed","params":{"threadId":"other","item":{"type":"contextCompaction"}}}`, "?", `{"id":43,"result":{}}`} {
		if r := c.line(line); len(r.outputs)+len(r.writes) > 0 {
			t.Fatal(r)
		}
	}
	r = c.line(`{"method":"item/completed","params":{"threadId":"t","item":{"type":"contextCompaction"}}}`)
	if r.outputs[0].(Event).Body.(*proto.EventCompaction).Action != proto.CompactionActionObserved {
		t.Fatal(r)
	}
}

func TestCodexPermissions(t *testing.T) {
	c := openCodex(t, StartParams{PermissionMode: proto.PermissionModeAcceptEdits, Cwd: "/work"})
	r := c.line(`{"id":7,"method":"item/permissions/requestApproval","params":{"threadId":"t","itemId":"i1","reason":"fetch","permissions":{"network":{"enabled":true},"fileSystem":null}}}`)
	if len(r.outputs) != 1 || r.outputs[0].(PermissionAsk).Request.Title != "fetch" {
		t.Fatal(r)
	}
	allowOnce := Decision{RequestID: "codex-1-request-7", Decision: proto.PermissionDecisionAllow}
	equalJSON(t, c.decide(allowOnce), `{"id":7,"result":{"permissions":{"network":{"enabled":true},"fileSystem":null},"scope":"turn"}}`)
	if c.decide(allowOnce) != nil {
		t.Fatal("duplicate response")
	}
	for _, tc := range []struct {
		method      string
		kind        AccessKind
		allow, deny string
	}{
		{"item/permissions/requestApproval", Escalation, `{"permissions":{"network":true},"scope":"turn"}`, `{"permissions":{},"scope":"turn"}`},
		{"mcpServer/elicitation/request", Orchestrator, `{"action":"accept","content":{},"_meta":null}`, `{"action":"decline","content":null,"_meta":null}`},
	} {
		for _, allow := range []bool{false, true} {
			r := c.line(fmt.Sprintf(`{"id":"a","method":"%s","params":{"permissions":{"network":true},"serverName":"calin","reason":"Grant network","message":"Run dispatch?"}}`, tc.method))
			ask := r.outputs[0].(PermissionAsk)
			if tc.kind == Escalation && ask.Request.Title != "Grant network" || tc.kind == Orchestrator && ask.Request.Title != "Run dispatch?" {
				t.Fatal(ask)
			}
			if ask.Access.Kind != tc.kind || ask.Request.ID != "codex-1-request-a" {
				t.Fatal(ask)
			}
			d := Decision{RequestID: ask.Request.ID, Decision: proto.PermissionDecisionDeny}
			want := tc.deny
			if allow {
				d.Decision = proto.PermissionDecisionAllowSession
				want = tc.allow
			}
			if tc.kind == Escalation {
				d.Grants = []DirGrant{{"/extra", true}, {"/read", false}}
			}
			equalJSON(t, c.decide(d), `{"id":"a","result":`+want+`}`)
			if c.decide(d) != nil {
				t.Fatal("duplicate response")
			}
		}
	}
	p := c.userMessage("next")[0].child("params")
	equalJSON(t, p.child("sandboxPolicy")["writableRoots"], `["/work","/extra"]`)
	equalJSON(t, c.line(`{"id":123,"method":"weird"}`).writes[0], `{"id":123,"error":{"code":-32601,"message":"calin does not handle weird"}}`)
}

func TestCodexItems(t *testing.T) {
	c := openCodex(t, StartParams{Cwd: "/work"})
	for _, tc := range []struct {
		item, name string
		kind       proto.ToolKind
	}{
		{`{"id":"a","type":"webSearch","query":"q"}`, "web_search", proto.ToolKindFetch},
		{`{"id":"b","type":"collabAgentToolCall","tool":"spawnAgent","prompt":"p"}`, "spawn_agent", proto.ToolKindTask},
		{`{"id":"c","type":"mcpToolCall","server":"x","tool":"y","arguments":{},"result":{"content":[{"text":"ok"}]}}`, "mcp__x__y", proto.ToolKindOther},
		{`{"id":"d","type":"fileChange","changes":[{"path":"file","kind":{"type":"delete"}}]}`, "apply_patch", proto.ToolKindDelete},
	} {
		r := c.line(`{"method":"item/completed","params":{"item":` + tc.item + "}}")
		tool := r.outputs[1].(Event).Body.(*proto.EventItemCompleted).Item.Content.(*proto.ContentTool)
		if tool.Name != tc.name || tool.ToolKind != tc.kind || tc.name == "mcp__x__y" && (*tool.Output != "ok" || tool.Title != "y" || string(tool.Input) != "{}" || len(tool.Locations) != 0) {
			t.Fatal(tool)
		}
		if tc.kind == proto.ToolKindDelete && !slices.Equal(tool.Locations, []string{"/work/file"}) {
			t.Fatal(tool)
		}
	}
	c.line(`{"method":"item/started","params":{"item":{"id":"r","type":"reasoning"}}}`)
	if r := notify(c, "item/reasoning/summaryTextDelta", obj{"itemId": "r", "delta": "a"}); r.outputs[0].(Event).Body.(*proto.EventItemDelta).Delta.(*proto.DeltaReasoning).Text != "a" {
		t.Fatal(r)
	}
	r := c.line(`{"method":"item/reasoning/summaryPartAdded","params":{"itemId":"r","summaryIndex":1}}`)
	if r.outputs[0].(Event).Body.(*proto.EventItemDelta).Delta.(*proto.DeltaReasoning).Text != "\n\n" {
		t.Fatal(r)
	}
	notify(c, "item/started", obj{"item": obj{"type": "commandExecution", "id": "cmd", "command": "ls"}})
	if items := completedItems(c.finish()); len(items) != 2 || items[0].Status != proto.ItemStatusCompleted || items[1].Status != proto.ItemStatusFailed {
		t.Fatal("open item")
	}
	plan := c.line(`{"method":"turn/plan/updated","params":{"plan":[{"step":"a","status":"inProgress"},{"step":"b","status":"completed"},{}]}}`)
	if entries := plan.outputs[0].(Event).Body.(*proto.EventPlanUpdated).Entries; len(entries) != 2 || entries[0].Content != "a" || entries[0].Status != proto.PlanStatusInProgress || entries[1].Status != proto.PlanStatusCompleted {
		t.Fatal(entries)
	}
	usage := c.line(`{"method":"thread/tokenUsage/updated","params":{"threadId":"t","tokenUsage":{"total":{"inputTokens":120,"cachedInputTokens":90,"outputTokens":12}}}}`).outputs[0].(Event).Body.(*proto.EventUsage)
	if usage.TokensIn != 120 || usage.TokensOut != 12 || *usage.CacheRead != 90 || usage.CacheWrite != nil {
		t.Fatal(usage)
	}
}

func TestCodexRetries(t *testing.T) {
	c := openCodex(t, StartParams{})
	c.line(`{"method":"turn/started","params":{"turn":{"id":"u"}}}`)
	const capacity = "Selected model is at capacity. Please try a different model."
	disconnect := obj{"responseStreamDisconnected": obj{}}
	for _, tc := range []struct {
		info    any
		details string
		want    Retry
	}{
		{"serverOverloaded", capacity, Overloaded}, {disconnect, capacity, Overloaded}, {disconnect, "connection reset", RetryOther}, {"other", capacity, RetryOther}, {disconnect, "Selected model is at capacity.", RetryOther},
		{"other", "server is currently overloaded", Overloaded}, {obj{"httpConnectionFailed": obj{}}, "model is overloaded", Overloaded}, {"other", "noise, url: server overloaded", RetryOther},
		{disconnect, "Previous model is at capacity. Connection reset.", RetryOther}, {"rateLimitExceeded", "The model is overloaded.", RetryOther}, {disconnect, "The model is overloaded.", Overloaded},
	} {
		p := obj{"turnId": "wrong", "willRetry": true, "error": obj{"codexErrorInfo": tc.info, "additionalDetails": tc.details}}
		if len(c.notification("error", p).outputs) != 0 {
			t.Fatal("wrong turn")
		}
		p["turnId"] = "u"
		p["threadId"] = "other"
		if out := c.notification("error", p).outputs; len(out) != 0 {
			t.Fatal(out)
		}
		p["threadId"] = "t"
		if o := c.notification("error", p).outputs; len(o) != 1 || o[0] != tc.want {
			t.Fatal(o)
		}
	}
	if out := c.notification("turn/completed", obj{"turn": obj{"status": "completed"}}).outputs; !slices.Equal(out, []Output{RetryFinished, TurnEnded{}}) {
		t.Fatal(out)
	}
	for _, cause := range []string{"serverOverloaded", "usageLimitExceeded"} {
		c.line(`{"method":"turn/started","params":{"turn":{"id":"u"}}}`)
		c.line(`{"method":"account/rateLimits/updated","params":{"rateLimits":{"primary":{"usedPercent":110,"windowDurationMins":300,"resetsAt":120},"secondary":{"usedPercent":100,"windowDurationMins":10080,"resetsAt":180}}}}`)
		err := obj{"codexErrorInfo": cause, "message": "failure"}
		if out := c.notification("error", obj{"turnId": "u", "error": err}).outputs; len(out) > 0 {
			t.Fatal(out)
		}
		out := c.notification("turn/completed", obj{"turn": obj{"status": "failed", "error": err}}).outputs
		if len(out) != 3 || out[0].(Event).Body.(*proto.EventError).Message != "failure" || out[2] != (TurnEnded{}) {
			t.Fatal(out)
		}
		if cause == "usageLimitExceeded" {
			hit := out[1].(LimitReached)
			if *hit.Window != "seven_day" || *hit.ResetsAt != 180000 {
				t.Fatal(hit)
			}
		} else if out[1] != OverloadFailed {
			t.Fatal(out)
		}
	}
}
