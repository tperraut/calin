package agents

import (
	"slices"
	"testing"

	"calin/internal/proto"
)

func notify(c *codex, method string, p obj) reply {
	return c.line(string(raw(obj{"method": method, "params": p})))
}

func spawnChild(c *codex) {
	notify(c, "item/completed", obj{"threadId": "t", "item": obj{"type": "subAgentActivity", "id": "call", "kind": "started", "agentPath": "/root/child", "agentThreadId": "child"}})
}

func childTurn(c *codex) reply {
	return notify(c, "turn/started", obj{"threadId": "child", "turn": obj{"id": "c1"}})
}

func withChild(t *testing.T) *codex {
	t.Helper()
	c := openCodex(t, StartParams{})
	spawnChild(c)
	if start := childTurn(c).outputs[0].(SubagentStart); start.Key != "c1" || start.Description != "child" {
		t.Fatal(start)
	}
	return c
}

func endTurn(c *codex, thread, status string) reply {
	return notify(c, "turn/completed", obj{"threadId": thread, "turn": obj{"status": status}})
}

func codexCommand(c *codex, thread, id string) obj {
	p := obj{"threadId": thread, "item": obj{"type": "commandExecution", "id": id, "command": "touch x", "processId": nil, "status": "inProgress"}}
	notify(c, "item/started", p)
	return p
}

func request(c *codex, thread, id string, rpc int) PermissionAsk {
	params := obj{"threadId": thread, "itemId": id, "command": "touch x"}
	m := obj{"id": rpc, "method": "item/commandExecution/requestApproval", "params": params}
	return c.line(string(raw(m))).outputs[0].(PermissionAsk)
}

func TestCodexEarlyTurn(t *testing.T) {
	c := openCodex(t, StartParams{})
	if r := childTurn(c); len(r.outputs) != 0 {
		t.Fatal(r)
	}
	call := obj{"type": "collabAgentToolCall", "id": "call", "tool": "spawnAgent", "prompt": "Look around\nmore", "receiverThreadIds": []string{"child"}}
	out := notify(c, "item/completed", obj{"threadId": "t", "item": call}).outputs
	start := out[2].(SubagentStart)
	if len(out) != 3 || start.Key != "c1" || start.Description != "Look around" || start.Role != "subagent" || *start.ItemID != "codex-1-call" {
		t.Fatal(out)
	}
}

func unload(c *codex, thread, method string) reply {
	return notify(c, method, obj{"threadId": thread, "status": obj{"type": "notLoaded"}})
}

func TestCodexThreadGone(t *testing.T) {
	for _, method := range []string{"thread/closed", "thread/status/changed"} {
		c := withChild(t)
		r := unload(c, "child", method)
		if !slices.Equal(r.outputs, []Output{SubagentEnded{Key: "c1"}}) || len(c.finish()) != 0 {
			t.Fatal(r)
		}

		c = withChild(t)
		codexCommand(c, "t", "a")
		endTurn(c, "t", "completed")
		codexCommand(c, "child", "b")
		request(c, "child", "b", 7)
		r = unload(c, "t", method)
		checkDecline(t, c, r, true)
		checkExit(t, r.outputs[1:])
		if out := c.finish(); len(out) != 0 {
			t.Fatal(out)
		}
	}
}

func TestCodexLateCompletion(t *testing.T) {
	c := withChild(t)
	p := codexCommand(c, "child", "b")
	endTurn(c, "child", "completed")
	gone := unload(c, "child", "thread/closed")
	if !slices.Equal(gone.outputs, []Output{SubagentEnded{Key: "codex-1-b"}}) {
		t.Fatal(gone)
	}
	p.child("item")["status"] = "completed"
	if r := notify(c, "item/completed", p); len(r.outputs) > 0 {
		t.Fatal(r)
	}

	c = openCodex(t, StartParams{})
	codexCommand(c, "t", "a")
	gone = unload(c, "t", "thread/closed")
	if len(gone.outputs) != 1 || gone.outputs[0].(Event).Body.(*proto.EventItemCompleted).Item.Status != proto.ItemStatusFailed {
		t.Fatal(gone)
	}
	if r := endTurn(c, "t", "interrupted"); !slices.Equal(r.outputs, []Output{TurnEnded{}}) {
		t.Fatal(r)
	}
}

func checkExit(t *testing.T, out []Output) {
	t.Helper()
	if len(out) != 3 || out[0] != (SubagentEnded{Key: "codex-1-a"}) || out[2] != (SubagentEnded{Key: "c1"}) {
		t.Fatal(out)
	}
	e := out[1].(SubagentEvent)
	if e.Key != "c1" || e.Body.(*proto.EventItemCompleted).Item.Status != proto.ItemStatusFailed {
		t.Fatal(e)
	}
}

func TestCodexBackgroundExit(t *testing.T) {
	c := withChild(t)
	codexCommand(c, "t", "a")
	codexCommand(c, "child", "b")
	endTurn(c, "t", "completed")
	if r := notify(c, "thread/status/changed", obj{"threadId": "t", "status": obj{"type": "idle"}}); len(r.outputs) != 0 {
		t.Fatal(r)
	}
	checkExit(t, c.finish())
}

func TestCodexConcurrentCommands(t *testing.T) {
	c := openCodex(t, StartParams{})
	codexCommand(c, "t", "a")
	usage := obj{"threadId": "t", "tokenUsage": obj{"total": obj{}, "last": obj{}}}
	first := notify(c, "thread/tokenUsage/updated", usage)
	codexCommand(c, "t", "b")
	if len(first.outputs) != 1 || len(c.commands) != 0 {
		t.Fatal(first, c.commands)
	}
	second := notify(c, "thread/tokenUsage/updated", usage)
	if len(second.outputs) != 2 || second.outputs[0].(SubagentStart).Key != "codex-1-a" {
		t.Fatal(second)
	}
}

func checkDecline(t *testing.T, c *codex, r reply, void bool) {
	t.Helper()
	equalJSON(t, r.writes, `[{"id":7,"result":{"decision":"decline"}}]`)
	if void && r.outputs[0] != PermissionVoid("codex-1-request-7") {
		t.Fatal(r)
	}
	if c.decide(Decision{RequestID: "codex-1-request-7", Decision: proto.PermissionDecisionAllow}) != nil {
		t.Fatal("late decision taken")
	}
}

func TestCodexDeclinesAtTurnEnd(t *testing.T) {
	c := withChild(t)
	if ask := request(c, "child", "i", 7); *ask.Subagent != "c1" {
		t.Fatal(ask)
	}
	request(c, "t", "i", 8)
	r := endTurn(c, "t", "completed")
	checkDecline(t, c, r, false)
	if !slices.Equal(r.outputs, []Output{TurnEnded{}}) {
		t.Fatal(r)
	}
}

func TestCodexPermissionVoid(t *testing.T) {
	for _, when := range []string{"early", "interrupted", "closed"} {
		c := openCodex(t, StartParams{})
		if when != "early" {
			spawnChild(c)
		}
		childTurn(c)
		codexCommand(c, "child", "i")
		request(c, "child", "i", 7)
		if when == "early" {
			spawnChild(c)
		}
		var r reply
		if when == "closed" {
			r = unload(c, "child", "thread/closed")
		} else {
			r = endTurn(c, "child", "interrupted")
		}
		checkDecline(t, c, r, true)
		if later := endTurn(c, "t", "completed"); len(later.writes) != 0 {
			t.Fatal(later)
		}
	}
}

func TestCodexCommandApproval(t *testing.T) {
	for _, thread := range []string{"t", "child"} {
		for _, tc := range []struct {
			answer proto.PermissionDecision
			status string
			left   bool
		}{
			{"", "interrupted", false}, {"", "completed", false}, {proto.PermissionDecisionDeny, "interrupted", false}, {proto.PermissionDecisionAllow, "interrupted", true},
		} {
			c := withChild(t)
			codexCommand(c, thread, "i")
			request(c, thread, "i", 7)
			if tc.answer != "" {
				c.decide(Decision{RequestID: "codex-1-request-7", Decision: tc.answer})
			}
			out := endTurn(c, thread, tc.status).outputs
			shells := 0
			var body proto.EventBody
			for _, o := range out {
				if _, ok := o.(SubagentStart); ok {
					shells++
				}
				if e, ok := o.(Event); ok && thread == "t" {
					body = e.Body
				}
				if e, ok := o.(SubagentEvent); ok && thread == "child" {
					body = e.Body
				}
			}
			item := body.(*proto.EventItemCompleted).Item
			if (shells == 1) != tc.left || shells > 1 || item.Status != proto.ItemStatusFailed || item.Content.(*proto.ContentTool).Title != "touch x" {
				t.Fatal(thread, tc, out)
			}
		}
	}
}

func TestCodexDeclinesOnlyClosedThreadInIDOrder(t *testing.T) {
	c := withChild(t)
	request(c, "child", "i", 7)
	request(c, "other", "j", 1)
	request(c, "child", "k", 10)
	r := unload(c, "child", "thread/closed")
	equalJSON(t, r.writes, `[{"id":10,"result":{"decision":"decline"}},{"id":7,"result":{"decision":"decline"}}]`)
	if !slices.Equal(r.outputs, []Output{PermissionVoid("codex-1-request-10"), PermissionVoid("codex-1-request-7"), SubagentEnded{Key: "c1"}}) {
		t.Fatal(r.outputs)
	}
	equalJSON(t, c.decide(Decision{RequestID: "codex-1-request-1", Decision: proto.PermissionDecisionAllow}), `{"id":1,"result":{"decision":"accept"}}`)
}
