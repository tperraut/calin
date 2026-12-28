package agents

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"calin/internal/proto"
)

func TestClaudeEmptyParent(t *testing.T) {
	c := newClaude("/work", "x")
	for _, parent := range []any{nil, ""} {
		out := feed(c, obj{"type": "stream_event", "parent_tool_use_id": parent, "api_message_id": "m", "event": obj{"type": "content_block_start", "index": 1, "content_block": obj{"type": "text", "text": "first"}}})
		if len(out) != 2 {
			t.Errorf("overlapping parent %v: %v", parent, out)
		}
	}
	for i, parent := range []any{nil, ""} {
		out := feed(c, obj{"type": "assistant", "parent_tool_use_id": parent, "message": obj{"id": "m", "content": []obj{{"type": "text", "text": "final"}}}})
		if len(out) != 1 || out[0].(Event).Body.(*proto.EventItemCompleted).Item.ID != []string{"x-1", "x-2"}[i] {
			t.Errorf("parent %v: %v", parent, out)
		}
	}
}

func TestClaudeWorkingDirectory(t *testing.T) {
	for _, tc := range []struct{ dir, file, title string }{
		{"/work//a/", "b", "b"}, {"/work/./a", "b", "b"}, {"/work//a/", "/work/ab/b", "/work/ab/b"}, {"/work/a/../b", "c", "/work/b/c"}, {"/", "/x", "x"}, {"/work", "/work", "/work"},
	} {
		tool, _ := describe("Read", obj{"file_path": tc.file}, tc.dir)
		if tool.Title != tc.title {
			t.Errorf("%v: %v", tc, tool.Title)
		}
	}
}

func TestClaudeStreamBoundaries(t *testing.T) {
	c := newClaude("/work", "x")
	stream := func(id string, idx int, ev obj) []Output {
		ev["index"] = idx
		return feed(c, obj{"type": "stream_event", "api_message_id": id, "event": ev})
	}
	start := stream("a", 1, obj{"type": "content_block_start", "content_block": obj{"type": "text", "text": "hello"}})
	if len(start) != 2 {
		t.Fatal(start)
	}
	part := obj{"type": "content_block_delta", "delta": obj{"type": "text_delta", "text": "!"}}
	if out := stream("a", 2, part); len(out) != 0 {
		t.Fatal(out)
	}
	if out := stream("b", 1, part); len(out) != 1 || out[0].(Event).Body.(*proto.EventItemCompleted).Item.Content.(*proto.ContentText).Text != "hello" {
		t.Fatal(out)
	}
	if out := feed(c, obj{"type": "assistant", "is_api_error_message": true, "message": obj{"content": []obj{{"type": "text", "text": "Overloaded"}}}}); len(out) != 1 || out[0].(Event).Body.(*proto.EventError).Message != "Overloaded" {
		t.Fatal(out)
	}
	if out := feed(c, obj{"type": "user", "isReplay": true, "parent_tool_use_id": "child"}); len(out) != 0 {
		t.Fatal(out)
	}
}

func TestClaudeFailedTree(t *testing.T) {
	c := newClaude("/work", "claude-7")
	all := feed(c, useTool("a1", "Agent", obj{}))
	nested := useTool("a2", "Task", obj{})
	nested["parent_tool_use_id"] = "a1"
	all = append(all, feed(c, nested)...)
	call := useTool("b1", "Bash", obj{})
	call["parent_tool_use_id"] = "a2"
	all = append(all, feed(c, call)...)
	all = append(all, feed(c, obj{"type": "stream_event", "parent_tool_use_id": "a2", "event": obj{"type": "content_block_start", "content_block": obj{"type": "text", "text": "hello"}}})...)
	failure := obj{"type": "user", "message": obj{"content": []obj{{"type": "tool_result", "tool_use_id": "a1", "is_error": true}}}}
	out := feed(c, failure)
	if len(out) != 7 || out[2] != (SubagentEnded{Key: "a2"}) || out[4] != (SubagentEnded{Key: "a1"}) {
		t.Fatal(out)
	}
	for _, tc := range []struct {
		idx       int
		owner, id string
		status    proto.ItemStatus
	}{
		{0, "a2", "claude-7-1", proto.ItemStatusCompleted}, {1, "a2", "b1", proto.ItemStatusFailed}, {3, "a1", "a2", proto.ItemStatusFailed}, {5, "", "a1", proto.ItemStatusFailed},
	} {
		var body proto.EventBody
		if tc.owner == "" {
			body = out[tc.idx].(Event).Body
		} else {
			e := out[tc.idx].(SubagentEvent)
			if e.Key != tc.owner {
				t.Fatal(e)
			}
			body = e.Body
		}
		item := body.(*proto.EventItemCompleted).Item
		if item.ID != tc.id || item.Status != tc.status {
			t.Fatal(item)
		}
	}
	all = append(all, out...)
	if len(feed(c, toolResult("b1", "late"))) != 0 {
		t.Fatal("late child result")
	}
	all = append(all, feed(c, obj{"type": "result"})...)
	if checkLifetimes(t, all, true) != 1 || len(c.finish()) > 0 {
		t.Fatal("unclosed tree")
	}
	c = newClaude("/work", "x")
	feed(c, useTool("a1", "Agent", obj{}))
	if out := feed(c, failure); len(out) != 3 || out[0] != (SubagentEnded{Key: "a1"}) || out[1].(Event).Body.(*proto.EventItemCompleted).Item.Status != proto.ItemStatusFailed {
		t.Fatal(out)
	}
}

func TestClaudeAsyncNotifications(t *testing.T) {
	c := newClaude("/work", "x")
	shell := obj{"type": "system", "subtype": "task_started", "tool_use_id": "cmd", "is_backgrounded": true, "task_type": "local_bash"}
	if len(feed(c, shell)) != 1 || len(feed(c, shell)) != 0 {
		t.Fatal("duplicate command")
	}
	feed(c, useTool("a", "Agent", obj{}))
	done := obj{"type": "system", "subtype": "task_notification", "tool_use_id": "a", "status": "completed"}
	if out := feed(c, done); len(out) != 0 {
		t.Fatal(out)
	}
	ask := obj{"type": "control_request", "request_id": "r", "request": obj{"subtype": "can_use_tool", "tool_name": "Bash", "parent_tool_use_id": "a", "tool_use_id": "b"}}
	if a := feed(c, ask)[1].(PermissionAsk); a.Subagent == nil || *a.Subagent != "a" {
		t.Fatal(a)
	}
	result := toolResult("a", "started")
	result["tool_use_result"] = obj{"isAsync": true}
	if out := feed(c, result); len(out) != 2 {
		t.Fatal(out)
	}
	if out := feed(c, obj{"type": "result"}); len(out) != 2 {
		t.Fatal(out)
	}
	if out := feed(c, done); len(out) != 2 || out[1] != (SubagentEnded{Key: "a", OK: true}) {
		t.Fatal(out)
	}
	if out := c.finish(); !slices.Equal(out, []Output{SubagentEnded{Key: "cmd"}}) {
		t.Fatal(out)
	}
}

func TestClaudeRateLimits(t *testing.T) {
	c := newClaude("/work", "x")
	for _, tc := range []struct {
		info obj
		want proto.LimitWindow
	}{
		{obj{"rateLimitType": "seven_day", "status": "allowed", "utilization": 0.4, "resetsAt": 1764000000123}, proto.LimitWindow{Name: "seven_day", Used: .4, ResetsAt: new(int64(1764000000123))}},
		{obj{"rateLimitType": "five_hour", "status": "allowed", "utilization": 7.5, "resetsAt": "soon"}, proto.LimitWindow{Name: "five_hour", Used: 1}},
		{obj{"unifiedWindows": obj{}, "rateLimitType": "five_hour", "utilization": -1}, proto.LimitWindow{Name: "five_hour"}},
		{obj{"rateLimitType": "five_hour", "utilization": .75, "resetsAt": 1e15}, proto.LimitWindow{Name: "five_hour", Used: .75}},
	} {
		got := feed(c, obj{"type": "rate_limit_event", "rate_limit_info": tc.info})
		if !reflect.DeepEqual(got, []Output{Limits{tc.want}}) {
			t.Fatal(got)
		}
	}
	for _, invalid := range []any{nil, "full", obj{"status": "allowed"}} {
		if got := feed(c, obj{"type": "rate_limit_event", "rate_limit_info": invalid}); len(got) != 0 {
			t.Fatal(got)
		}
	}
	got := c.line(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","unifiedWindows":{"five_hour":{"status":"rejected","utilization":1,"resetsAt":1764000000},"opus_weekly":{"status":"allowed_warning","utilization":0.82},"seven_day":{"status":"rejected"},"mystery":{"status":"allowed"},"":{"status":"rejected"},"odd":"x"}}}`).outputs
	want := Limits{{Name: "five_hour", Used: 1, Refused: true, ResetsAt: new(int64(1764000000000))}, {Name: "opus_weekly", Used: .82}, {Name: "seven_day", Used: 1, Refused: true}}
	if !reflect.DeepEqual(got, []Output{want}) {
		t.Fatal(got)
	}
	for _, v := range []float64{1.5, .4} {
		u := feed(c, obj{"type": "result", "total_cost_usd": v})[0].(Event).Body.(*proto.EventUsage)
		if u.CostUSD != 1.5 {
			t.Fatal(u)
		}
	}
}

func TestClaudeFinalInput(t *testing.T) {
	c := newClaude("/work", "x")
	input := obj{"file_path": "src/main.rs", "old_string": "a", "new_string": "b"}
	var out []Output
	for _, m := range []obj{
		{"type": "stream_event", "event": obj{"type": "content_block_start", "index": 0, "content_block": obj{"type": "tool_use", "id": "t", "name": "Edit", "input": obj{}}}},
		{"type": "stream_event", "event": obj{"type": "content_block_delta", "index": 0, "delta": obj{"type": "input_json_delta", "partial_json": `{"file_pa`}}},
		useTool("t", "Edit", input),
		{"type": "stream_event", "event": obj{"type": "content_block_stop", "index": 0}},
		useTool("t", "Edit", input),
	} {
		out = append(out, feed(c, m)...)
	}
	want := started("t", &proto.ContentTool{Name: "Edit", Title: "src/main.rs", ToolKind: proto.ToolKindEdit, Input: raw(input), Locations: []string{"/work/src/main.rs"}})
	if !reflect.DeepEqual(out, []Output{want}) {
		t.Fatal(out)
	}
}

func TestClaudeUnstreamed(t *testing.T) {
	for _, prefix := range []string{"x", "y"} {
		c := newClaude("/work", prefix)
		for turn := range 2 {
			out := c.line(`{"type":"assistant","parent_tool_use_id":"t9","message":{"id":"a","content":[{"type":"text","text":"From the subagent"}]}}`).outputs
			out = append(out, c.line(`{"type":"assistant","message":{"id":"b","content":[{"type":"thinking","thinking":""},{"type":"thinking","thinking":"Considering."},{"type":"text","text":"Done."}]}}`).outputs...)
			out = append(out, feed(c, obj{"type": "result"})...)
			checkLifetimes(t, out, true)
			items := completedItems(out)
			if len(items) != 3 || items[0].Content.(*proto.ContentText).Text != "From the subagent" || items[1].Content.(*proto.ContentReasoning).Text != "Considering." || items[2].Content.(*proto.ContentText).Text != "Done." {
				t.Fatal(items)
			}
			for j, item := range items {
				if item.ID != fmt.Sprintf("%s-%d", prefix, 3*turn+j+1) {
					t.Fatal(item)
				}
			}
		}
	}
}
