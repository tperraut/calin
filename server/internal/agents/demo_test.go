package agents

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/proto"
)

func TestDemoDirectives(t *testing.T) {
	for prompt, want := range map[string]string{
		"adEMO: ask": "", "DEMO : ASK now": "ask", "demo:ask-later": "", "demo: typo demo: question demo: orchestrate": "orchestrate", "demo: note": "child", "demo: question": "child",
		"[Calin] Brief from the session that dispatched you demo: busy\n\ndemo: steps": "steps",
		"[Calin] The user answered: demo: gh":                                          "answer",
		"[Calin] Report from child session \"demo: steps\" (x)":                        "report",
		"[Calin] Note from child session \"a\" (x)":                                    "child_note",
		"[Calin] Question from \"a\" (x)":                                              "question",
		"You take over this session from another agent demo: limit":                    "",
	} {
		if s := demoScript(prompt); s.kind != want {
			t.Fatal(prompt, s)
		}
	}
}

func TestDemoInterrupt(t *testing.T) {
	for _, name := range []string{"busy", "ponder", "overload"} {
		h := mock(t, StartParams{Prompt: "demo: " + name})
		for {
			o := next(t, h)
			if r, ok := o.(Retry); ok && r == Overloaded {
				if take[Retry](t, h) != Overloaded {
					t.Fatal("overload")
				}
				break
			}
			if e, ok := o.(Event); ok {
				if v, ok := e.Body.(*proto.EventItemStarted); ok && name == "busy" && v.Item.ID == "mock-0-2" && v.Item.Content.(*proto.ContentTool).Title == "sleep 600" {
					break
				}
				if _, ok := e.Body.(*proto.EventItemDelta); ok && name == "ponder" {
					break
				}
			}
		}
		send(t, h, Interrupt{})
		rest := collectTurn(t, h, proto.PermissionDecisionAllow)
		if name == "busy" && rest[0].(Event).Body.(*proto.EventItemCompleted).Item.Status != proto.ItemStatusFailed {
			t.Fatal(rest)
		}
		send(t, h, UserMessage("work"))
		if !strings.Contains(contents(collectTurn(t, h, proto.PermissionDecisionAllow)), "Done.") {
			t.Fatal("no next turn")
		}
	}
}

func TestDemoBackground(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := mock(t, StartParams{Prompt: "demo: background"})
		start := time.Now()
		out := collectTurn(t, h, proto.PermissionDecisionAllow)
		end := take[SubagentEnded](t, h)
		began := out[5].(SubagentStart)
		if !end.OK || time.Since(start) != 5*time.Second || end.Key != began.Key || began.Role != "shell" {
			t.Fatal(end)
		}
	})
}

func TestDemoLimit(t *testing.T) {
	h := mock(t, StartParams{Prompt: "demo: limit"})
	out := collectTurn(t, h, proto.PermissionDecisionAllow)
	hit := out[len(out)-2].(LimitReached)
	w := out[len(out)-4].(Limits)[0]
	if *hit.Window != "five_hour" || !w.Refused || w.Used != 1 || *w.ResetsAt != *hit.ResetsAt {
		t.Fatal(hit, w)
	}
	send(t, h, UserMessage("demo: limit"))
	nextTurn := collectTurn(t, h, proto.PermissionDecisionAllow)
	for _, o := range nextTurn {
		if _, ok := o.(LimitReached); ok {
			t.Fatal(o)
		}
	}
	if !strings.Contains(contents(nextTurn), "Done.") {
		t.Fatal("second limit")
	}
}

func TestDemoWithoutTools(t *testing.T) {
	for _, url := range []*string{nil, new("https://127.0.0.1:1234/mcp"), new("http://192.0.2.1:1234/mcp")} {
		for _, name := range []string{"orchestrate", "child", "ask", "note"} {
			dir := t.TempDir()
			out := collectTurn(t, mock(t, StartParams{Cwd: dir, Prompt: "demo: " + name, ToolEndpoint: url}), proto.PermissionDecisionAllow)
			if _, err := os.Stat(dir + "/" + notes); !os.IsNotExist(err) || len(completedItems(out)) != 1 || !strings.HasPrefix(contents(out), "Calin's tool endpoint is unavailable (") {
				t.Fatal(out, err)
			}
		}
	}
	for _, tc := range []struct{ prompt, want string }{
		{"demo: ask", "none was given"}, {"demo: impact Hello", "## Impact report"}, {"demo: gh", "Name a GitHub"},
		{"demo: overload", "The model resumed the work."}, {"[Calin] The user answered: yes", "You answered: yes. I'll go on with that."},
	} {
		out := collectTurn(t, mock(t, StartParams{Prompt: tc.prompt, Model: new("mock-2")}), proto.PermissionDecisionAllow)
		if !strings.Contains(contents(out), tc.want) {
			t.Fatal(contents(out))
		}
	}
}

func TestDemoGitHub(t *testing.T) {
	for _, kind := range []string{"pull", "issues"} {
		url := "https://github.com/x/y/" + kind + "/4"
		out := collectTurn(t, mock(t, StartParams{Prompt: "demo: gh " + url}), proto.PermissionDecisionAllow)
		found := false
		for _, o := range out {
			if e, ok := o.(Event); ok {
				if v, ok := e.Body.(*proto.EventItemCompleted); ok {
					if tool, ok := v.Item.Content.(*proto.ContentTool); ok {
						command := map[string]string{"pull": "gh pr create", "issues": "gh issue create"}[kind]
						found = v.Item.Status == proto.ItemStatusCompleted && tool.ToolKind == proto.ToolKindExecute && strings.HasPrefix(tool.Title, "gh ") && strings.HasPrefix(object(parse(string(tool.Input))).str("command"), command) && strings.HasSuffix(*tool.Output, url+"\n")
					}
				}
			}
		}
		if !found {
			t.Fatal(out)
		}
	}
}

func TestEndpoint(t *testing.T) {
	for _, url := range []string{"http://127.0.0.1:4680/api/secret", "http://localhost:1/x", "http://LOCALHOST:65535/"} {
		e, err := parseEndpoint(url)
		if err != "" || strings.Contains(fmt.Sprintf("%#v", e), "secret") {
			t.Fatal("endpoint")
		}
	}
	for _, url := range []string{"https://127.0.0.1:4680/api", "http://127.0.0.1/api", "http://127.0.0.1:4680", "http://127.0.0.1:0/x", "http://127.0.0.1:+80/x", "http://127.0.0.1:99999/x", "http://127.0.0.2:80/x", "http://10.0.0.1:80/x", "http://[::1]:80/x", "http://example.com:80/x", "http://localhost.example.com:80/x", "http://user@127.0.0.1:80/x", "http://127.0.0.1:80@example.com:80/x", "ftp://127.0.0.1:21/x", "127.0.0.1:80/x", ""} {
		if _, err := parseEndpoint(url); err == "" {
			t.Fatal(url)
		}
	}
}

func demoEndpoint(t *testing.T, fail bool) (string, <-chan string) {
	t.Helper()
	calls := make(chan string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/mcp" || r.Header.Get("Accept") != "application/json, text/event-stream" || r.Header.Get("Content-Type") != "application/json" || r.Host != r.Context().Value(http.LocalAddrContextKey).(net.Addr).String() {
			t.Error("wrong request")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		calls <- string(body)
		switch m := object(parse(string(body))); {
		case fail && unsigned(m["id"]) == 1:
			io.WriteString(w, `{"result":{"content":[{"text":"too many children"}],"isError":true}}`)
		case fail && m.child("params")["name"] == "send_message":
			io.WriteString(w, `{"error":{"message":"unknown tool: send_message"}}`)
		default:
			io.WriteString(w, `{"result":{"content":[{"text":"sent"}]}}`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/mcp", calls
}

func TestDemoTools(t *testing.T) {
	for _, tc := range []struct{ prompt, names, contains string }{
		{"demo: orchestrate demo: steps demo: note", "set_steps dispatch dispatch send_message set_steps", "demo: note"},
		{"demo: orchestrate", "dispatch dispatch send_message", "mock-2"},
		{"demo: child", "report", "Added a line"},
		{"demo: note", "send_message report", "Half way"},
		{"demo: question", "send_message report", "Should the new line"},
		{"demo: ask", "ask_user", "The careful way"},
		{"demo: checklist", "set_steps", "Check exported rows"},
		{"demo: steps", "set_steps set_steps set_steps", "Implement"},
	} {
		t.Run(tc.prompt, func(t *testing.T) {
			url, calls := demoEndpoint(t, false)
			dir := t.TempDir()
			h := mock(t, StartParams{Cwd: dir, Prompt: "work " + tc.prompt, ToolEndpoint: &url, PermissionMode: proto.PermissionModeAutonomous})
			out := collectTurn(t, h, proto.PermissionDecisionAllow)
			checkLifetimes(t, out, false)
			var tools []*proto.ContentTool
			plans := 0
			for _, o := range out {
				if o == (InputTaken{}) || o == (TurnEnded{}) {
					continue
				}
				body := o.(Event).Body
				if _, ok := body.(*proto.EventPlanUpdated); ok {
					plans++
				}
				if v, ok := body.(*proto.EventItemCompleted); ok {
					if v.Item.Status != proto.ItemStatusCompleted {
						t.Fatal(v)
					}
					if tool, ok := v.Item.Content.(*proto.ContentTool); ok && tool.ToolKind != proto.ToolKindEdit {
						if tool.ToolKind != proto.ToolKindOther || tool.Output == nil || *tool.Output != "sent" {
							t.Fatal(tool)
						}
						tools = append(tools, tool)
					}
				}
			}
			if len(tools) != len(calls) {
				t.Fatal(tools, len(calls))
			}
			var names, requests []string
			for len(calls) > 0 {
				body := <-calls
				m := object(parse(body))
				tool := tools[len(names)]
				if unsigned(m["id"]) != uint64(len(names)+1) || m["method"] != "tools/call" || m["jsonrpc"] != "2.0" || tool.Name != "mcp__calin__"+m.child("params").str("name") {
					t.Fatal(body)
				}
				equalJSON(t, tool.Input, string(raw(m.child("params")["arguments"])))
				names = append(names, m.child("params").str("name"))
				requests = append(requests, body)
			}
			if strings.Join(names, " ") != tc.names || !strings.Contains(strings.Join(requests, ""), tc.contains) {
				t.Fatal(requests, contents(out))
			}
			if strings.Contains(tc.names, "report") {
				items := completedItems(out)
				if len(items) != len(tools)+1 || items[0].Content.(*proto.ContentTool).ToolKind != proto.ToolKindEdit || tools[len(tools)-1].Title != "Report to the parent" {
					t.Fatal(items)
				}
				equalJSON(t, tools[len(tools)-1].Input, `{"summary":"Added a line to calin-mock-notes.md; nothing is committed. The brief was: work"}`)
				if tc.prompt == "demo: note" {
					equalJSON(t, tools[0].Input, `{"to":"parent","text":"Half way: the notes file has its new line. The report follows."}`)
				}
				if b, _ := os.ReadFile(dir + "/" + notes); string(b) != "- turn 1: work\n" {
					t.Fatal(string(b))
				}
			}
			if strings.Contains(tc.names, "dispatch") {
				if _, err := os.Stat(dir + "/" + notes); !os.IsNotExist(err) || contents(out) != `I'll split "work" in two and hand each part to a child session.` {
					t.Fatal(contents(out), err)
				}
				who := "child"
				if strings.Contains(tc.prompt, "steps") {
					if plans != 1 {
						t.Fatal(plans)
					}
					who = "note"
					tools = tools[1:4]
				}
				if tools[0].Title != "Dispatch work: part A" || tools[1].Title != "Dispatch work: part B" || tools[2].Title != "Note to the user" {
					t.Fatal(tools)
				}
				equalJSON(t, tools[0].Input, `{"title":"work: part A","brief":"Part A of \"work\": add a line to the notes file, then report back.\n\ndemo: child"}`)
				equalJSON(t, tools[1].Input, `{"title":"work: part B","brief":"Part B of \"work\": add a line to the notes file, then report back.\n\ndemo: `+who+`","model":"mock-2"}`)
				equalJSON(t, tools[2].Input, `{"to":"user","text":"Both parts are under way: \"work: part A\" and \"work: part B\". Their reports will come back here."}`)
				checkReport(t, h, "part A", "")
				checkReport(t, h, "part B", "\n"+`Summary: All 2 parts are done: "part A" and "part B". Each child's change is in its own session.`)
			}
			switch tc.prompt {
			case "demo: ask":
				if tools[0].Title != "Ask the user" || contents(out) != "Before I go on, I need a decision from you." {
					t.Fatal(contents(out))
				}
				equalJSON(t, tools[0].Input, `{"question":"Which way should I go for \"work\"?","options":["The simple way","The thorough way","The careful way: read every module the change touches first, write the tests that describe what must stay true, then make the change in small steps"]}`)
				send(t, h, UserMessage("[Calin] The user answered: The thorough way"))
				if got := contents(collectTurn(t, h, proto.PermissionDecisionAllow)); got != "You answered: The thorough way. I'll go on with that." {
					t.Fatal(got)
				}
			case "demo: checklist":
				equalJSON(t, tools[0].Input, `{"steps":[{"title":"Verify export","state":"needs_user","todos":[{"id":"build","kind":"agent","text":"Build preview","done":true},{"id":"open","kind":"manual","text":"Open preview","blocking":true},{"id":"rows","kind":"manual","text":"Check exported rows","blocking":true}]}]}`)
			}
			if len(calls) != 0 {
				t.Fatal("unexpected follow-up call")
			}
		})
	}
}

func TestDemoFailures(t *testing.T) {
	if toolTimeout != time.Minute {
		t.Fatal(toolTimeout)
	}
	for _, mode := range []string{"deny", "fail", "stop"} {
		started := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			if mode == "stop" {
				started <- struct{}{}
				<-r.Context().Done()
				return
			}
			io.WriteString(w, `{"error":{"message":"oops"}}`)
		}))
		defer srv.Close()
		h := mock(t, StartParams{Prompt: "demo: ask", ToolEndpoint: new(srv.URL + "/mcp"), PermissionMode: proto.PermissionModeAsk})
		for {
			o := next(t, h)
			if a, ok := o.(PermissionAsk); ok {
				if a.Access.Kind != Orchestrator {
					t.Fatal(a)
				}
				d := proto.PermissionDecisionAllow
				if mode == "deny" {
					d = proto.PermissionDecisionDeny
				}
				send(t, h, Decision{RequestID: a.Request.ID, Decision: d})
				if mode == "stop" {
					<-started
					send(t, h, Stop{})
				}
				break
			}
		}
		v := take[Event](t, h).Body.(*proto.EventItemCompleted)
		if (mode == "deny" && v.Item.Status != proto.ItemStatusDeclined) || (mode != "deny" && v.Item.Status != proto.ItemStatusFailed) {
			t.Fatal(v)
		}
		if mode == "stop" {
			exitOK(t, h)
		} else {
			take[TurnEnded](t, h)
		}
	}
}

func TestDemoPartialDispatch(t *testing.T) {
	for _, mode := range []proto.PermissionMode{proto.PermissionModeAsk, proto.PermissionModeAutonomous} {
		t.Run(string(mode), func(t *testing.T) {
			url, requests := demoEndpoint(t, mode == proto.PermissionModeAutonomous)
			h := mock(t, StartParams{Prompt: string(reportFrom("old")), ToolEndpoint: &url, PermissionMode: mode})
			collectTurn(t, h, proto.PermissionDecisionAllow)
			send(t, h, UserMessage("work demo: orchestrate"))
			var asks []string
			out := collectDeciding(t, h, func(ask PermissionAsk) Decision {
				if ask.Access.Kind != Orchestrator {
					t.Fatal(ask)
				}
				asks = append(asks, ask.Request.ToolName+" "+ask.Request.Title)
				d := Decision{RequestID: ask.Request.ID, Decision: proto.PermissionDecisionAllow}
				if len(asks) == 1 {
					d.Decision = proto.PermissionDecisionDeny
					d.Message = new("not that one")
				}
				return d
			})
			checkLifetimes(t, out, false)
			checkReport(t, h, "work: part B", "\n"+`Summary: All 1 parts are done: "work: part B". Each child's change is in its own session.`)
			var calls []string
			for len(requests) > 0 {
				m := object(parse(<-requests))
				if unsigned(m["id"]) != uint64(len(calls)+1) {
					t.Fatal(m)
				}
				calls = append(calls, m.child("params").str("name"))
			}
			items := completedItems(out)
			if len(items) != 4 || items[2].Status != proto.ItemStatusCompleted {
				t.Fatal(items)
			}
			status := []proto.ItemStatus{proto.ItemStatusFailed, proto.ItemStatusCompleted, proto.ItemStatusFailed}
			replies := []string{"too many children", "sent", "unknown tool: send_message"}
			wantCalls := "dispatch dispatch send_message"
			if mode == proto.PermissionModeAsk {
				if strings.Join(asks, "|") != "mcp__calin__dispatch Dispatch work: part A|mcp__calin__dispatch Dispatch work: part B|mcp__calin__send_message Note to the user" {
					t.Fatal(asks)
				}
				status[0], status[2] = proto.ItemStatusDeclined, proto.ItemStatusCompleted
				replies[0], replies[2] = "not that one", "sent"
				wantCalls = "dispatch send_message"
			}
			if strings.Join(calls, " ") != wantCalls {
				t.Fatal(calls)
			}
			for i, item := range items[1:] {
				tool := item.Content.(*proto.ContentTool)
				if item.Status != status[i] || tool.ToolKind != proto.ToolKindOther || tool.Output == nil || *tool.Output != replies[i] {
					t.Fatal(item, tool)
				}
			}
		})
	}
}

func TestDemoDeterministic(t *testing.T) {
	p := StartParams{Prompt: "demo: impact summary"}
	run := func() []Output { return collectTurn(t, mock(t, p), proto.PermissionDecisionAllow) }
	if !reflect.DeepEqual(run(), run()) {
		t.Fatal("different scripts")
	}
	url, calls := demoEndpoint(t, false)
	p = StartParams{Prompt: "Go demo: orchestrate", ToolEndpoint: &url, PermissionMode: proto.PermissionModeAutonomous}
	if !reflect.DeepEqual(run(), run()) || len(calls) != 6 {
		t.Fatal("different orchestrations")
	}
	for _, first := range []string{<-calls, <-calls, <-calls} {
		if first != <-calls {
			t.Fatal("different calls")
		}
	}
}
