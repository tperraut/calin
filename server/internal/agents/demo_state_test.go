package agents

import (
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/proto"
)

func reportFrom(title string) UserMessage {
	return UserMessage(`[Calin] Report from child session "` + title + `" (review)`)
}

func checkReport(t *testing.T, h *Handle, title, summary string) {
	t.Helper()
	send(t, h, reportFrom(title))
	if got := contents(collectTurn(t, h, proto.PermissionDecisionAllow)); got != `Got the report from "`+title+`".`+summary {
		t.Fatal(got)
	}
}

func TestDemoInterruptedReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, err := MockRunner{}.Start(t.Context(), StartParams{Prompt: string(reportFrom("A"))})
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		take[NativeSession](t, h)
		take[InputTaken](t, h)
		start := time.Now()
		take[Event](t, h)
		if time.Since(start) != 40*time.Millisecond {
			t.Fatal("default delay")
		}
		send(t, h, Interrupt{})
		collectTurn(t, h, proto.PermissionDecisionAllow)
		checkReport(t, h, "B", "")
		checkReport(t, h, "C", "\n"+`Summary: All 2 parts are done: "B" and "C". Each child's change is in its own session.`)
	})
}

func TestDemoInterruptedDispatch(t *testing.T) {
	h := mock(t, StartParams{Prompt: string(reportFrom("A")), ToolEndpoint: new("http://127.0.0.1:1/tools"), PermissionMode: proto.PermissionModeAsk})
	collectTurn(t, h, proto.PermissionDecisionAllow)
	send(t, h, UserMessage("work demo: orchestrate"))
	for {
		if _, ok := next(t, h).(PermissionAsk); ok {
			break
		}
	}
	send(t, h, Interrupt{})
	collectTurn(t, h, proto.PermissionDecisionDeny)
	checkReport(t, h, "B", "\n"+`Summary: All 2 parts are done: "A" and "B". Each child's change is in its own session.`)
}

func TestDemoSubject(t *testing.T) {
	for prompt, want := range map[string]demo{
		"ademo:demo:ask": {kind: "ask", subject: "ademo:"},
		"plan demo: steps demo: question demo: orchestrate":                                     {kind: "orchestrate", subject: "plan", steps: true, extra: "question"},
		"[Calin] The user answered:   Postgres ":                                                {kind: "answer", subject: "Postgres"},
		`[Calin] Question from "Two parts: part B" (session 01X) demo: ask`:                     {kind: "question", subject: "Two parts: part B"},
		"[Calin] Brief from the session that dispatched you demo: busy\n\nWork.\n\ndemo: child": {kind: "child", subject: "Work."},
	} {
		if got := demoScript(prompt); got != want {
			t.Errorf("%q: %#v", prompt, got)
		}
	}
	h := mock(t, StartParams{Prompt: "Fix कलि! demo: orchestrate", ToolEndpoint: new("http://127.0.0.1:1/tools"), PermissionMode: proto.PermissionModeAsk})
	for {
		if ask, ok := next(t, h).(PermissionAsk); ok {
			if ask.Request.Title != "Dispatch Fix कलि: part A" {
				t.Errorf("title: %s", ask.Request.Title)
			}
			break
		}
	}
}

func TestDemoLongTurns(t *testing.T) {
	for _, name := range []string{"busy", "ponder"} {
		synctest.Test(t, func(t *testing.T) {
			h := mock(t, StartParams{Prompt: "demo: " + name})
			take[InputTaken](t, h)
			if name == "busy" {
				for range 3 {
					take[Event](t, h)
				}
			}
			started := take[Event](t, h).Body.(*proto.EventItemStarted).Item
			if started.Status != proto.ItemStatusRunning {
				t.Fatal(started)
			}
			if name == "ponder" {
				if text := take[Event](t, h).Body.(*proto.EventItemDelta).Delta.(*proto.DeltaText).Text; text != "Thinking it over before touching anything…" {
					t.Fatal(text)
				}
			}
			select {
			case o := <-h.Outputs:
				t.Fatal("turn ended early", o)
			case <-time.After(599 * time.Second):
			}
			send(t, h, Interrupt{})
			end := take[Event](t, h).Body.(*proto.EventItemCompleted).Item
			if end.ID != started.ID || end.Status != CutStatus(started.Content) {
				t.Fatal(end)
			}
			if name == "ponder" && end.Content.(*proto.ContentText).Text != "Thinking it over before touching anything…" {
				t.Fatal(end)
			}
			take[TurnEnded](t, h)
		})
	}
}
