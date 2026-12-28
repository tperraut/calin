package agents

import (
	"fmt"
	"io"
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
		if !end.OK || time.Since(start) != 5*time.Second || end.Key != out[5].(SubagentStart).Key {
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
	if !strings.Contains(contents(collectTurn(t, h, proto.PermissionDecisionAllow)), "Done.") {
		t.Fatal("second limit")
	}
}

func TestDemoWithoutTools(t *testing.T) {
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
						found = strings.HasPrefix(tool.Title, "gh ") && strings.HasSuffix(*tool.Output, url+"\n")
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
			calls := make(chan string, 10)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/mcp" || r.Header.Get("Accept") != "application/json, text/event-stream" {
					t.Error("wrong request")
				}
				b, _ := io.ReadAll(r.Body)
				calls <- string(b)
				io.WriteString(w, `{"result":{"content":[{"text":"sent"}]}}`)
			}))
			defer srv.Close()
			dir := t.TempDir()
			h := mock(t, StartParams{Cwd: dir, Prompt: "work " + tc.prompt, ToolEndpoint: new(srv.URL + "/mcp"), PermissionMode: proto.PermissionModeAutonomous})
			out := collectTurn(t, h, proto.PermissionDecisionAllow)
			var names, requests []string
			for len(calls) > 0 {
				body := <-calls
				m := object(parse(body))
				if unsigned(m["id"]) != uint64(len(names)+1) || m["method"] != "tools/call" {
					t.Fatal(body)
				}
				names = append(names, m.child("params").str("name"))
				requests = append(requests, body)
			}
			if strings.Join(names, " ") != tc.names || !strings.Contains(strings.Join(requests, ""), tc.contains) {
				t.Fatal(requests, contents(out))
			}
			if strings.Contains(tc.names, "report") {
				if b, _ := os.ReadFile(dir + "/" + notes); string(b) != "- turn 1: work\n" {
					t.Fatal(string(b))
				}
			}
			if strings.Contains(tc.names, "dispatch") {
				for _, part := range []string{"A", "B"} {
					send(t, h, UserMessage("[Calin] Report from child session \"part "+part+"\" (id)"))
					out = collectTurn(t, h, proto.PermissionDecisionAllow)
				}
				if !strings.Contains(contents(out), "All 2 parts are done") {
					t.Fatal(contents(out))
				}
			}
		})
	}
}

func TestDemoFailures(t *testing.T) {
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
func TestDemoDeterministic(t *testing.T) {
	p := StartParams{Prompt: "demo: impact summary"}
	run := func() []Output { return collectTurn(t, mock(t, p), proto.PermissionDecisionAllow) }
	if !reflect.DeepEqual(run(), run()) {
		t.Fatal("different scripts")
	}
}
