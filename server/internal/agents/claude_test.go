package agents

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"calin/internal/proto"
)

func feed(c *claude, m obj) []Output { return c.line(string(raw(m))).outputs }

func useTool(id, name string, input obj) obj {
	return obj{"type": "assistant", "message": obj{"content": []obj{{"type": "tool_use", "id": id, "name": name, "input": input}}}}
}

func TestABackgroundSubagentsRequestCanBeAnsweredAfterTheTurn(t *testing.T) {
	c := newClaude("/work", "claude-1")
	feed(c, useTool("lead", "Bash", obj{}))
	feed(c, useTool("sub", "Agent", obj{"prompt": "work", "run_in_background": true}))
	feed(c, toolResult("sub", "started"))
	ask := func(id, call, parent string) {
		request := obj{"subtype": "can_use_tool", "tool_name": "Bash", "input": obj{}}
		if call != "" {
			request["tool_use_id"] = call
		}
		feed(c, obj{"type": "control_request", "request_id": id, "parent_tool_use_id": parent, "request": request})
	}
	ask("of-the-lead", "lead", "")
	ask("of-the-subagent", "call", "sub")
	ask("of-no-call", "", "sub")
	feed(c, obj{"type": "result", "subtype": "success"})
	no := Decision{RequestID: "of-the-lead", Decision: proto.PermissionDecisionDeny}
	if c.decide(no) != nil {
		t.Fatal("the lead's turn is over: nothing waits for this answer")
	}
	for _, id := range []string{"of-the-subagent", "of-no-call"} {
		no.RequestID = id
		if c.decide(no) == nil {
			t.Fatal("the subagent still waits for an answer to", id)
		}
	}
}

func TestAMessageEchoedTwiceIsReadOnce(t *testing.T) {
	c := newClaude("/work", "claude-1")
	read := func(id string) int {
		echo := obj{"type": "user", "isReplay": true}
		if id != "" {
			echo["uuid"] = id
		}
		return len(feed(c, echo))
	}
	got := []int{read("a"), read("a"), read("b"), read("a"), read(""), read("")}
	if want := []int{1, 0, 1, 0, 1, 1}; !slices.Equal(got, want) {
		t.Fatal(got, want)
	}
}

func toolResult(id string, content any) obj {
	return obj{"type": "user", "message": obj{"content": []obj{{"type": "tool_result", "tool_use_id": id, "content": content}}}}
}

func TestClaudeControls(t *testing.T) {
	c := newClaude("/work", "x")
	if c.compact() != nil {
		t.Fatal("compact before init")
	}
	for _, line := range []string{"", " ", "garbage", "[]", "42", "null", `{"type":3}`, `{"type":"future"}`, `{"type":"stream_event"}`, `{"type":"control_request","request":{"subtype":"can_use_tool"}}`, `{"type":"assistant","message":{"content":[5,{"type":"tool_use"}]}}`, `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"unknown"}]}}`, `{"type":"rate_limit_event","rate_limit_info":{}}`, `{"type":"system","subtype":"compact_boundary","parent_tool_use_id":"child"}`, `{"type":"control_response","response":{"request_id":"calin-context-2","subtype":"error"}}`, `{"type":"control_response","response":{"request_id":"calin-context-1","subtype":"success","response":{"totalTokens":3}}}`} {
		if r := c.line(line); len(r.outputs)+len(r.writes) != 0 {
			t.Fatal(line, r)
		}
	}
	if len(c.finish()) > 0 {
		t.Fatal("malformed line opened item")
	}
	writes := c.open("hello")
	equalJSON(t, writes[0], string(raw(control("calin-context-1", "get_context_usage"))))
	equalUserMessage(t, "hello", string(raw(writes[1])))
	init := obj{"type": "system", "subtype": "init", "session_id": "x", "slash_commands": []string{"compact"}}
	if len(feed(c, init)) != 1 || len(feed(c, init)) != 0 {
		t.Fatal("duplicate announcement")
	}
	equalJSON(t, c.compact(), string(raw(claudeUser("/compact"))))
	init["model"] = "new"
	init["slash_commands"] = nil
	if v := feed(c, init)[0].(NativeSession); v.ID != "x" || *v.Model != "new" || c.canCompact() {
		t.Fatal("missing change")
	}
	init["session_id"] = "y"
	if v := feed(c, init); len(v) != 1 || v[0].(NativeSession).ID != "y" {
		t.Fatal(v)
	}
	delete(init, "session_id")
	if len(feed(c, init)) != 0 || len(feed(c, obj{"type": "system", "subtype": "status", "session_id": "s3"})) != 0 {
		t.Fatal("spurious announcement")
	}
	r := c.line(`{"type":"result","subtype":"success","new":true}`)
	if len(r.writes) != 1 || r.writes[0]["request_id"] != "calin-context-2" {
		t.Fatal(r)
	}
	if u := contextUsage(object(parse(`{"totalTokens":1,"maxTokens":2}`))); u.UsedTokens != 1 || u.MaxTokens != 2 || u.Estimated || len(u.Categories)+len(u.Details) != 0 {
		t.Fatal(u)
	}
}

func TestClaudeStream(t *testing.T) {
	ids := map[string]bool{}
	for _, end := range []string{"content_block_stop", "message_stop", "message_start", "finish", "assistant"} {
		c := newClaude("/work", end)
		stream := func(kind string, field obj) []Output {
			field["type"] = kind
			field["index"] = 0
			return feed(c, obj{"type": "stream_event", "api_message_id": "m", "event": field})
		}
		for _, prose := range []string{"thinking", "text"} {
			start := stream("content_block_start", obj{"content_block": obj{"type": prose}})
			if (len(start) == 0) != (prose == "thinking") {
				t.Fatal(start)
			}
			out := append(start, stream("content_block_delta", obj{"delta": obj{"type": prose + "_delta", prose: "hi"}})...)
			switch end {
			case "finish":
				out = append(out, c.finish()...)
			case "assistant":
				out = append(out, feed(c, obj{"type": "assistant", "message": obj{"id": "m", "content": []obj{{"type": prose, prose: "hi"}}}})...)
			default:
				out = append(out, stream(end, obj{})...)
			}
			item := out[0].(Event).Body.(*proto.EventItemStarted).Item
			e := out[2].(Event).Body.(*proto.EventItemCompleted).Item
			if ids[item.ID] || len(out) != 3 || e.ID != item.ID || out[1].(Event).Body.(*proto.EventItemDelta).ItemID != item.ID {
				t.Fatal(out)
			}
			if e.Status != proto.ItemStatusCompleted || prose == "thinking" && e.Content.(*proto.ContentReasoning).Text != "hi" || prose == "text" && e.Content.(*proto.ContentText).Text != "hi" {
				t.Fatal(e)
			}
			ids[item.ID] = true
		}
		if len(stream("content_block_start", obj{"content_block": obj{"type": "thinking"}}))+len(c.finish()) != 0 {
			t.Fatal("empty reasoning")
		}
	}
}

func TestClaudeTools(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input obj
		title string
		kind  proto.ToolKind
		path  string
	}{
		{"Read", obj{"file_path": "a/../b"}, "b", proto.ToolKindRead, "/work/b"},
		{"NotebookEdit", obj{"notebook_path": " ", "file_path": "/tmp/path"}, "/tmp/path", proto.ToolKindEdit, "/tmp/path"},
		{"Write", obj{"file_path": "file"}, "file", proto.ToolKindEdit, "/work/file"},
		{"MultiEdit", obj{"file_path": "../x/y.rs"}, "/x/y.rs", proto.ToolKindEdit, "/x/y.rs"},
		{"NotebookEdit", obj{"notebook_path": "/other/n.ipynb"}, "/other/n.ipynb", proto.ToolKindEdit, "/other/n.ipynb"},
		{"Bash", obj{"command": " "}, "Bash", proto.ToolKindExecute, ""},
		{"Read", nil, "Read", proto.ToolKindRead, ""},
		{"mcp__calin__attach_repo", nil, "mcp__calin__attach_repo", proto.ToolKindOther, ""},
		{"mcp__other__attach_repo", nil, "mcp__other__attach_repo", proto.ToolKindOther, ""},
		{"Grep", obj{"pattern": "needle"}, "needle", proto.ToolKindSearch, "/work"},
		{"Glob", obj{"pattern": "*", "path": "src"}, "*", proto.ToolKindSearch, "/work/src"},
		{"Bash", obj{"command": " " + strings.Repeat("ü", 201) + "\nsecond"}, strings.Repeat("ü", 200) + "…", proto.ToolKindExecute, ""},
		{"WebFetch", obj{"url": "url"}, "url", proto.ToolKindFetch, ""},
		{"WebSearch", obj{"query": "foo"}, "foo", proto.ToolKindFetch, ""},
		{"Task", obj{"description": " ", "subagent_type": "role"}, "role", proto.ToolKindTask, ""},
		{"unknown", nil, "unknown", proto.ToolKindOther, ""},
		{"Edit", nil, "Edit", proto.ToolKindEdit, ""},
	} {
		tool, access := describe(tc.name, tc.input, "/work")
		if tool.Title != tc.title || tool.ToolKind != tc.kind {
			t.Fatal(tool)
		}
		if tc.path != "" && (access.Kind != Files || !slices.Equal(access.Paths, []string{tc.path}) || access.Write != (tc.kind == proto.ToolKindEdit)) {
			t.Fatal(access)
		}
		if (len(tool.Locations) > 0) != (tc.path != "" && tc.kind != proto.ToolKindSearch) {
			t.Fatal(tool)
		}
		if tc.path == "" {
			kind := Other
			if tc.name == "mcp__calin__attach_repo" {
				kind = Orchestrator
			}
			if access.Kind != kind {
				t.Fatal(access)
			}
		}
		out := feed(newClaude("/work", "x"), obj{"type": "control_request", "request_id": "r", "request": obj{"subtype": "can_use_tool", "tool_name": tc.name, "input": tc.input}})
		if ask := out[0].(PermissionAsk); ask.Request.ToolName != tc.name || !reflect.DeepEqual(ask.Access, access) {
			t.Fatal(ask)
		}
	}
}

func TestClaudePermissions(t *testing.T) {
	c := newClaude("/work", "c")
	allow := Decision{RequestID: "r1", Decision: proto.PermissionDecisionAllow, Message: new("ignored")}
	if c.decide(allow) != nil {
		t.Fatal("unknown request")
	}
	feed(c, obj{"type": "control_request", "request_id": "r1", "request": obj{"subtype": "can_use_tool", "tool_name": "Write", "input": obj{"file_path": "/work/a", "content": "x"}}})
	equalJSON(t, c.decide(allow), `{"type":"control_response","response":{"subtype":"success","request_id":"r1","response":{"behavior":"allow","updatedInput":{"file_path":"/work/a","content":"x"}}}}`)
	if c.decide(allow) != nil {
		t.Fatal("duplicate response")
	}
	ask := obj{"type": "control_request", "request_id": "r", "request": obj{"subtype": "can_use_tool", "tool_name": "Write", "tool_use_id": "id", "input": obj{"file_path": "a"}}}
	out := feed(c, ask)
	if len(out) != 2 || out[1].(PermissionAsk).Request.Title != "a" || len(feed(c, useTool("id", "Write", nil))) != 0 {
		t.Fatal(out)
	}
	feed(c, obj{"type": "control_cancel_request", "request_id": "r"})
	deny := Decision{RequestID: "r", Decision: proto.PermissionDecisionDeny, Message: new(" ")}
	if c.decide(deny) != nil {
		t.Fatal("canceled")
	}
	feed(c, ask)
	if c.decide(deny).child("response").child("response")["message"] != "The user denied this request." || c.decide(deny) != nil {
		t.Fatal("wrong denial")
	}
	if feed(c, toolResult("id", "no"))[0].(Event).Body.(*proto.EventItemCompleted).Item.Status != proto.ItemStatusDeclined {
		t.Fatal("not declined")
	}
	ask["request"] = obj{"subtype": "can_use_tool", "tool_name": "Bash", "tool_use_id": "b"}
	feed(c, ask)
	end := feed(c, obj{"type": "result"})
	if end[0].(Event).Body.(*proto.EventItemCompleted).Item.Status != proto.ItemStatusFailed || c.decide(deny) != nil || len(end) != 3 || end[2] != (TurnEnded{}) || len(c.finish()) != 0 {
		t.Fatal(end)
	}
}

func TestClaudeSubagents(t *testing.T) {
	for _, end := range []string{"finish", "turn", "failure", "background"} {
		c := newClaude("/work", "prefix")
		start := feed(c, useTool("a", "Agent", obj{"prompt": "work", "run_in_background": end == "background"}))
		if start[1].(SubagentStart).Description != "work" {
			t.Fatal(start)
		}
		sub := useTool("b", "Task", obj{"subagent_type": "helper"})
		sub["parent_tool_use_id"] = "a"
		if nested := feed(c, sub)[1].(SubagentStart); *nested.Parent != "a" || nested.Role != "helper" {
			t.Fatal(nested)
		}
		todo := useTool("t", "TodoWrite", obj{"todos": []obj{{"content": "a"}, {"content": "b", "status": "in_progress"}, {"content": "c", "status": "completed"}}})
		todo["parent_tool_use_id"] = "b"
		plan := feed(c, todo)[1].(SubagentEvent)
		if e := plan.Body.(*proto.EventPlanUpdated).Entries; plan.Key != "b" || len(e) != 3 || e[0].Status != proto.PlanStatusPending || e[1].Status != proto.PlanStatusInProgress || e[2].Status != proto.PlanStatusCompleted {
			t.Fatal(e)
		}
		if v := feed(c, toolResult("t", "done"))[1].(SubagentEvent); v.Key != "b" || v.Body.(*proto.EventToolOutputMeasured).ItemID != "t" {
			t.Fatal(v)
		}
		req := obj{"type": "control_request", "request_id": "r", "parent_tool_use_id": "b", "request": obj{"subtype": "can_use_tool", "tool_name": "Bash", "tool_use_id": "x"}}
		if ask := feed(c, req)[1].(PermissionAsk); *ask.Subagent != "b" {
			t.Fatal(ask)
		}
		var out []Output
		switch end {
		case "finish":
			out = c.finish()
		case "turn":
			out = feed(c, obj{"type": "result"})
		case "failure":
			m := toolResult("a", "failed")
			m["message"] = obj{"content": []obj{{"type": "tool_result", "tool_use_id": "a", "is_error": true}}}
			out = feed(c, m)
		case "background":
			feed(c, toolResult("a", "ok"))
			if turn := feed(c, obj{"type": "result"}); len(turn) != 2 {
				t.Fatal(turn)
			}
			out = feed(c, obj{"type": "system", "subtype": "task_notification", "tool_use_id": "a", "status": "completed"})
		}
		if out[0].(SubagentEvent).Body.(*proto.EventItemCompleted).Item.Status != proto.ItemStatusFailed || out[1] != (SubagentEnded{Key: "b"}) || out[3] != (SubagentEnded{Key: "a", OK: end == "background"}) || c.decide(Decision{RequestID: "r"}) != nil {
			t.Fatal(out)
		}
	}
}

func TestClaudeTasks(t *testing.T) {
	var tasks taskList
	if !tasks.apply("TaskCreate", obj{"subject": "a"}, nil, "Task #7 created") || tasks.apply("TaskCreate", obj{"subject": "b"}, nil, "Task #7 created") {
		t.Fatal(tasks)
	}
	if !tasks.setStatuses([]any{obj{"id": "7", "status": "in_progress"}}) || tasks.setStatuses([]any{obj{"id": "7", "status": "in_progress"}}) {
		t.Fatal(tasks)
	}
	if !tasks.apply("TaskUpdate", obj{"taskId": "7", "subject": "new", "status": "completed"}, nil, "") || tasks[0].entry.Content != "new" || tasks[0].entry.Status != proto.PlanStatusCompleted {
		t.Fatal(tasks)
	}
	if tasks.apply("TaskUpdate", obj{"taskId": "7", "status": "deleted"}, obj{"success": false}, "") || !tasks.apply("TaskUpdate", obj{"taskId": "7", "status": "deleted"}, nil, "") || len(tasks) != 0 {
		t.Fatal(tasks)
	}
}

func TestClaudeOutput(t *testing.T) {
	blocks := []any{"a", obj{"type": "image"}, obj{"type": "text", "text": "é"}, obj{"type": "other"}}
	shown, model := resultText(blocks)
	if shown != "a\n[image]\né" || len(model) != 3 {
		t.Fatal(shown, model)
	}
	if shown, model = resultText(nil); shown != "" || model != "" {
		t.Fatal(shown)
	}
	long := strings.Repeat("a", 65535) + "€"
	if result := capped(long); result != long[:65535]+"\n[output truncated: first 65535 of 65538 bytes]" || capped(long[:65535]+"b") != long[:65535]+"b" {
		t.Fatal("bad cap")
	}
	c := newClaude("/work", "c")
	for i := range 66 {
		id := fmt.Sprint(i)
		path := "/x"
		if i == 0 {
			path = "/old"
		} else if i == 1 {
			path = "/evicted"
		} else if i == 2 {
			path = "/first"
		}
		m := toolResult(id, "saved")
		m["tool_use_result"] = obj{"persistedOutputPath": path, "persistedOutputSize": 123}
		feed(c, useTool(id, "Bash", obj{}))
		out := feed(c, m)
		v := out[1].(Event).Body.(*proto.EventToolOutputMeasured)
		if out[0].(Event).Body.(*proto.EventItemCompleted).Item.ID != id || v.Tool != "Bash" || v.ReadsBack != nil || v.ItemID != id || v.ModelBytes != 5 || v.Bound.Kind != proto.OutputBoundKindSaved || v.Bound.Full != 123 || v.Bound.Unit != proto.SizeUnitBytes {
			t.Fatal(v)
		}
	}
	for _, tc := range []struct {
		path string
		ok   bool
		want *string
	}{{"/old", true, nil}, {"/evicted", true, nil}, {"/first", true, new("2")}, {"/x", true, new("65")}, {"x", true, nil}, {"/x", false, nil}} {
		id := fmt.Sprint(tc.path, tc.ok)
		feed(c, useTool(id, "Read", obj{"file_path": tc.path}))
		result := obj{"type": "user", "message": obj{"content": []obj{{"type": "tool_result", "tool_use_id": id, "is_error": !tc.ok, "content": blocks}}}}
		v := feed(c, result)[1].(Event).Body.(*proto.EventToolOutputMeasured)
		if !same(v.ReadsBack, tc.want) || v.ModelBytes != 3 || v.Tool != "Read" || v.Bound != nil {
			t.Fatal(v)
		}
	}
	bound, path := outputBound("mcp__test", "Error: result (12,000 characters) exceeds maximum allowed tokens. Output has been saved to /file.\nmore", nil)
	if path != "/file" || bound.Full != 12000 || bound.Unit != proto.SizeUnitChars {
		t.Fatal(bound, path)
	}
	bound, _ = outputBound("Read", "File content (23,456 tokens) exceeds maximum allowed tokens", nil)
	if bound.Kind != proto.OutputBoundKindRefused || bound.Full != 23456 || bound.Unit != proto.SizeUnitTokens {
		t.Fatal(bound)
	}
	if b, _ := outputBound("Read", "File content (many tokens) exceeds maximum allowed tokens", nil); b != nil {
		t.Fatal(b)
	}
	for _, text := range []string{"File content (12", "Error: result (", "Error: result (12 characters) but nothing was saved"} {
		for _, tool := range []string{"Read", "mcp__a__b"} {
			if b, _ := outputBound(tool, text, nil); b != nil {
				t.Fatal(text, b)
			}
		}
	}
	for _, result := range []obj{{"persistedOutputPath": "", "persistedOutputSize": 9}, {"persistedOutputPath": "/p", "persistedOutputSize": "9"}, {"persistedOutputPath": "/p"}} {
		if b, _ := outputBound("Bash", "x", object(parse(string(raw(result))))); b != nil {
			t.Fatal(result, b)
		}
	}
}

func TestClaudeUsage(t *testing.T) {
	c := newClaude("/work", "c")
	for i := range 2 {
		u := feed(c, obj{"type": "result", "usage": obj{"input_tokens": 2, "output_tokens": 5, "cache_read_input_tokens": 3, "cache_creation_input_tokens": 1}})[0].(Event).Body.(*proto.EventUsage)
		if u.TokensIn != uint64((i+1)*6) || u.TokensOut != uint64((i+1)*5) || *u.CacheRead != uint64((i+1)*3) || *u.CacheWrite != uint64(i+1) {
			t.Fatal(u)
		}
	}
	both := c.line(`{"type":"result","total_cost_usd":1,"usage":{"input_tokens":1000,"output_tokens":1000},"modelUsage":{"big":{"inputTokens":200,"cacheReadInputTokens":50,"cacheCreationInputTokens":50,"outputTokens":40},"small":{"inputTokens":100,"outputTokens":10}}}`).outputs[0].(Event).Body.(*proto.EventUsage)
	if both.TokensIn != 400 || both.TokensOut != 50 || both.CostUSD != 1 {
		t.Fatal(both)
	}
	c = newClaude("/work", "c")
	for _, n := range []int{50, 20} {
		u := feed(c, obj{"type": "result", "modelUsage": obj{"a": obj{"inputTokens": n, "outputTokens": n}}})[0].(Event).Body.(*proto.EventUsage)
		if u.TokensIn != 50 || u.TokensOut != 50 || u.CacheRead != nil {
			t.Fatal(u)
		}
	}
	for _, tc := range []struct {
		text string
		hit  *LimitReached
	}{
		{"usage limit reached|1764000000", &LimitReached{ResetsAt: new(int64(1764000000000))}}, {"hit your weekly limit", &LimitReached{Window: new("seven_day")}}, {"hit your 5-hour limit", &LimitReached{Window: new("five_hour")}}, {"hit your limit", &LimitReached{}}, {"hit your head on the limit", nil}, {"rate limited", nil},
	} {
		if !reflect.DeepEqual(limitText(tc.text), tc.hit) {
			t.Fatal(tc.text)
		}
		out := feed(c, obj{"type": "result", "is_error": true, "result": tc.text})
		if out[len(out)-1] != (TurnEnded{}) || tc.hit != nil && !reflect.DeepEqual(out[2], *tc.hit) || tc.hit == nil && len(out) != 3 {
			t.Fatal(out)
		}
	}
	v := feed(c, obj{"type": "rate_limit_event", "rate_limit_info": obj{"rateLimitType": "unknown", "status": "rejected", "resetsAt": 1764000000}})[0].(Limits)[0]
	if !v.Refused || v.Used != 1 || v.Name != "unknown" {
		t.Fatal(v)
	}
	hit := feed(c, obj{"type": "result", "is_error": true})[2].(LimitReached)
	if *hit.Window != "unknown" || *hit.ResetsAt != 1764000000000 {
		t.Fatal(hit)
	}
	if out := feed(c, obj{"type": "result", "is_error": true}); len(out) != 3 {
		t.Fatal(out)
	}
}

func TestClaudeErrors(t *testing.T) {
	c := newClaude("/work", "c")
	for _, tc := range []struct {
		m   obj
		msg string
	}{
		{obj{"subtype": "error_max_turns"}, "The agent reached its turn limit."}, {obj{"subtype": "error_max_budget_usd"}, "The agent reached its budget."}, {obj{"subtype": "unknown"}, "The turn ended with an error (unknown)."}, {obj{"errors": []string{"a", "b"}}, "a\nb"}, {obj{"result": strings.Repeat("e", 2000)}, strings.Repeat("e", 500) + "…"},
	} {
		tc.m["type"] = "result"
		tc.m["is_error"] = true
		if msg := feed(c, tc.m)[1].(Event).Body.(*proto.EventError).Message; msg != tc.msg {
			t.Fatal(msg)
		}
	}
	for range 2 {
		if len(feed(c, obj{"type": "assistant", "error": "x", "message": obj{"content": []obj{{"type": "text", "text": "Overloaded"}}}})) != 1 || len(feed(c, obj{"type": "result", "is_error": true, "result": "Overloaded"})) != 2 {
			t.Fatal("duplicate error")
		}
	}
}
func TestClaudeOwnedStream(t *testing.T) {
	c := newClaude("/work", "c")
	feed(c, useTool("child", "Agent", obj{}))
	out := c.line(`{"type":"stream_event","parent_tool_use_id":"child","event":{"type":"content_block_start","index":1,"content_block":{"type":"text","text":"chunk"}}}`).outputs
	out = append(out, c.line(`{"type":"stream_event","parent_tool_use_id":"child","event":{"type":"content_block_stop","index":1}}`).outputs...)
	if len(out) != 3 {
		t.Fatal(out)
	}
	for _, o := range out {
		if o.(SubagentEvent).Key != "child" {
			t.Fatal(o)
		}
	}
	feed(c, toolResult("child", "done"))
	if len(c.finish()) != 0 {
		t.Fatal("open items")
	}
}
