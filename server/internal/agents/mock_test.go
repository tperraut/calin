package agents

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/proto"
)

func mock(t *testing.T, p StartParams) *Handle {
	t.Helper()
	r := MockRunner{Delay: new(time.Duration), LimitReset: new(time.Second)}
	h, err := r.Start(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	n := take[NativeSession](t, h)
	if p.Resume != nil && *p.Resume != n.ID || p.Resume == nil && n.ID != "mock-"+p.AgentID || n.Model == nil || p.Model == nil && *n.Model != "mock-1" {
		t.Fatal(n)
	}
	return h
}

func collectTurn(t *testing.T, h *Handle, decision proto.PermissionDecision) []Output {
	t.Helper()
	return collectDeciding(t, h, func(ask PermissionAsk) Decision {
		return Decision{RequestID: ask.Request.ID, Decision: decision, Message: new("denied")}
	})
}

func collectDeciding(t *testing.T, h *Handle, decide func(PermissionAsk) Decision) []Output {
	t.Helper()
	var out []Output
	for {
		o := next(t, h)
		out = append(out, o)
		if ask, ok := o.(PermissionAsk); ok {
			send(t, h, decide(ask))
		}
		if _, ok := o.(TurnEnded); ok {
			return out
		}
	}
}

func contents(out []Output) string {
	var text []string
	for _, o := range out {
		if event, ok := o.(Event); ok {
			if e, ok := event.Body.(*proto.EventItemCompleted); ok {
				if s, ok := e.Item.Content.(*proto.ContentText); ok {
					text = append(text, s.Text)
				}
			}
		}
	}
	return strings.Join(text, "\n")
}

func TestMockScript(t *testing.T) {
	synctest.Test(t, checkMockScript)
}

func checkMockScript(t *testing.T) {
	for _, mode := range []proto.PermissionMode{proto.PermissionModeAsk, proto.PermissionModeAcceptEdits, proto.PermissionModeAutonomous} {
		p := StartParams{Prompt: "demo: unknown", AgentID: "lead", StartSeq: 2, PermissionMode: mode}
		h := mock(t, p)
		first := collectTurn(t, h, proto.PermissionDecisionAllow)
		second := collectTurn(t, mock(t, p), proto.PermissionDecisionAllow)
		if !reflect.DeepEqual(first, second) {
			t.Fatal("not deterministic")
		}
		send(t, h, UserMessage("again"))
		more := collectTurn(t, h, proto.PermissionDecisionAllow)
		ids := map[string]bool{}
		for i, turn := range [][]Output{first, more} {
			var asks []string
			var sub string
			plans, items, usage, limits, ctx := 0, 0, false, false, false
			reports := 0
			for _, o := range turn {
				if e, ok := o.(Event); ok {
					if v, ok := e.Body.(*proto.EventItemStarted); ok {
						items++
						if ids[v.Item.ID] || !strings.HasPrefix(v.Item.ID, "mock-2-") {
							t.Fatal(v.Item)
						}
						ids[v.Item.ID] = true
						if tool, ok := v.Item.Content.(*proto.ContentTool); ok && (tool.Output != nil || len(tool.Locations) > 0) {
							t.Fatal(tool)
						}
					}
					if v, ok := e.Body.(*proto.EventUsage); ok {
						usage = v.TokensIn == 1200*uint64(i+1) && v.TokensOut == 350*uint64(i+1) && v.CostUSD == .0125*float64(i+1)
					}
					if v, ok := e.Body.(*proto.EventPlanUpdated); ok {
						plans++
						if len(v.Entries) != 3 {
							t.Fatal(v)
						}
					}
					if v, ok := e.Body.(*proto.EventContextUsage); ok {
						var count, used uint64
						for _, cat := range v.Categories {
							count += cat.Tokens
							if cat.Kind == proto.ContextKindUsed {
								used += cat.Tokens
							}
						}
						ctx = !v.Estimated && len(v.Categories) >= 4 && len(v.Details) > 0 && used == v.UsedTokens && count == v.MaxTokens && v.UsedTokens == 12300+4000*uint64(i+1)
					}
				}
				if a, ok := o.(PermissionAsk); ok {
					asks = append(asks, a.Request.ToolName)
				}
				if s, ok := o.(SubagentStart); ok {
					if s.Role != "explorer" || s.Key != *s.ItemID {
						t.Fatal(s)
					}
					sub = s.Key
				}
				if e, ok := o.(SubagentEvent); ok && e.Key != sub {
					t.Fatal("wrong owner")
				}
				if e, ok := o.(SubagentEnded); ok {
					if !e.OK || e.Key != sub {
						t.Fatal(e)
					}
					sub = ""
				}
				if w, ok := o.(Limits); ok {
					reports++
					limits = len(w) == 1 && w[0].Name == "five_hour" && w[0].Used == float64(12+2*i)/100 && !w[0].Refused
					now := time.Now()
					if !limits || w[0].ResetsAt == nil || *w[0].ResetsAt <= now.UnixMilli() || *w[0].ResetsAt > now.Add(5*time.Hour).UnixMilli() {
						t.Fatal(w)
					}
				}
			}
			count := map[proto.PermissionMode]int{proto.PermissionModeAsk: 2, proto.PermissionModeAcceptEdits: 1, proto.PermissionModeAutonomous: 0}[mode]
			if !slices.Equal(asks, []string{"Bash", "Edit"}[:count]) || plans != 4 || items != 6 || !usage || !limits || reports != 1 || !ctx || sub != "" {
				t.Fatal(asks, items, plans, usage, limits, ctx, sub)
			}
		}
		send(t, h, Stop{})
		exitOK(t, h)
	}
}

func TestMockEdit(t *testing.T) {
	for _, tc := range []struct {
		decision proto.PermissionDecision
		fail     bool
		status   proto.ItemStatus
	}{{proto.PermissionDecisionAllow, false, proto.ItemStatusCompleted}, {proto.PermissionDecisionDeny, false, proto.ItemStatusDeclined}, {proto.PermissionDecisionAllow, true, proto.ItemStatusFailed}} {
		dir := t.TempDir()
		path := filepath.Join(dir, "calin-mock-notes.md")
		if tc.fail {
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
		}
		h := mock(t, StartParams{Prompt: "work", Cwd: dir, PermissionMode: proto.PermissionModeAsk, Resume: new("resume")})
		out := collectTurn(t, h, tc.decision)
		var locations [][]string
		items := completedItems(out)
		for _, item := range items {
			if tool, ok := item.Content.(*proto.ContentTool); ok {
				locations = append(locations, tool.Locations)
			}
		}
		if !reflect.DeepEqual(locations, [][]string{nil, {path}, nil, {path}}) || len(items) != 8 {
			t.Fatal(locations)
		}
		found := false
		for _, o := range out {
			if a, ok := o.(PermissionAsk); ok && a.Request.ToolName == "Edit" {
				if !a.Access.Write || a.Access.Paths[0] != path {
					t.Fatal(a)
				}
			}
			if e, ok := o.(Event); ok {
				if v, ok := e.Body.(*proto.EventItemCompleted); ok {
					if tool, ok := v.Item.Content.(*proto.ContentTool); ok && tool.Name == "Edit" {
						found = true
						if v.Item.Status != tc.status || tool.Locations[0] != path || tool.Output == nil {
							t.Fatal(v.Item)
						}
					}
				}
			}
		}
		if !found || !strings.Contains(contents(out), "Done.") {
			t.Fatal(contents(out))
		}
		if tc.status == proto.ItemStatusCompleted {
			if b, err := os.ReadFile(path); err != nil || string(b) != "- turn 1: work\n" {
				t.Fatal(string(b), err)
			}
			send(t, h, UserMessage("again"))
			collectTurn(t, h, proto.PermissionDecisionAllow)
		}
		b, err := os.ReadFile(path)
		if tc.status == proto.ItemStatusCompleted && string(b) != "- turn 1: work\n- turn 2: again\n" || tc.status == proto.ItemStatusDeclined && !os.IsNotExist(err) {
			t.Fatal(string(b), err)
		}
	}
}

func TestMockQueue(t *testing.T) {
	h := mock(t, StartParams{Prompt: "work", PermissionMode: proto.PermissionModeAsk})
	take[InputTaken](t, h)
	for {
		o := next(t, h)
		if a, ok := o.(PermissionAsk); ok {
			send(t, h, Decision{RequestID: "wrong", Decision: proto.PermissionDecisionDeny})
			send(t, h, UserMessage("extra"))
			send(t, h, Decision{RequestID: a.Request.ID, Decision: proto.PermissionDecisionAllow})
			break
		}
	}
	rest := collectTurn(t, h, proto.PermissionDecisionAllow)
	var marks []string
	for _, o := range rest {
		if _, ok := o.(InputTaken); ok {
			marks = append(marks, "taken")
		}
		if e, ok := o.(Event); ok {
			if v, ok := e.Body.(*proto.EventItemCompleted); ok {
				switch c := v.Item.Content.(type) {
				case *proto.ContentTool:
					marks = append(marks, c.Name)
				case *proto.ContentText:
					marks = append(marks, "text")
				case *proto.ContentReasoning:
					marks = append(marks, "reasoning")
				}
			}
		}
	}
	if strings.Join(marks, " ") != "Bash taken text Agent Edit text" {
		t.Fatal(marks)
	}
	for _, item := range completedItems(rest) {
		if item.Status == proto.ItemStatusDeclined {
			t.Fatal(item)
		}
	}
	if !strings.Contains(contents(rest), `Noted: "extra". I'll take it into account.`) {
		t.Fatal(contents(rest))
	}
	send(t, h, UserMessage("later"))
	out := collectTurn(t, h, proto.PermissionDecisionAllow)
	if !strings.Contains(contents(out), `You asked: "later"`) {
		t.Fatal(contents(out))
	}
	send(t, h, Stop{})
	exitOK(t, h)
}

func TestMockCuts(t *testing.T) {
	for _, input := range []Input{Interrupt{}, Stop{}} {
		for _, inside := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				r := MockRunner{Delay: new(time.Hour)}
				h, err := r.Start(t.Context(), StartParams{Prompt: "work", PermissionMode: proto.PermissionModeAutonomous})
				if err != nil {
					t.Fatal(err)
				}
				defer h.Close()
				<-h.Outputs
				<-h.Outputs
				if inside {
					for {
						if _, ok := (<-h.Outputs).(SubagentEvent); ok {
							break
						}
					}
				}
				start := time.Now()
				send(t, h, input)
				if inside {
					if v := (<-h.Outputs).(SubagentEvent).Body.(*proto.EventItemCompleted); v.Item.Status != proto.ItemStatusFailed {
						t.Fatal(v)
					}
					if (<-h.Outputs).(SubagentEnded).OK {
						t.Fatal("child ok")
					}
					if v := (<-h.Outputs).(Event).Body.(*proto.EventItemCompleted); v.Item.Status != proto.ItemStatusFailed {
						t.Fatal(v)
					}
				}
				if _, ok := input.(Interrupt); ok {
					if _, ok := (<-h.Outputs).(TurnEnded); !ok {
						t.Fatal("no turn end")
					}
					send(t, h, Stop{})
				}
				if _, ok := (<-h.Outputs).(Exited); !ok || time.Since(start) != 0 {
					t.Fatal("slow cut")
				}
			})
		}
	}
}

func TestMockPermissionCut(t *testing.T) {
	h := mock(t, StartParams{Prompt: "work", PermissionMode: proto.PermissionModeAsk})
	for {
		if _, ok := next(t, h).(PermissionAsk); ok {
			break
		}
	}
	send(t, h, Stop{})
	if v := take[Event](t, h).Body.(*proto.EventItemCompleted); v.Item.Status != proto.ItemStatusFailed {
		t.Fatal(v)
	}
	exitOK(t, h)
}

func TestMockVerdict(t *testing.T) {
	prompt := strings.Repeat("é", 121) + "\nis one of " + string(rune(96)) + "approve" + string(rune(96))
	out := collectTurn(t, mock(t, StartParams{Prompt: prompt}), proto.PermissionDecisionAllow)
	text := contents(out)
	if !strings.Contains(text, strings.Repeat("é", 120)+"...") || !strings.HasSuffix(text, "VERDICT: approve") {
		t.Fatal(fmt.Sprint(text))
	}
	if quote("  hello \n world") != "hello" || quote("") != "" {
		t.Fatal("short prompt")
	}
	repeated := "Example is one of `skip`. Verdict is one of `approve`, `changes`."
	if got := contents(collectTurn(t, mock(t, StartParams{Prompt: repeated}), proto.PermissionDecisionAllow)); !strings.HasSuffix(got, "VERDICT: approve") {
		t.Fatal(got)
	}
}
func TestMockAfterLastTool(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, err := MockRunner{}.Start(t.Context(), StartParams{Prompt: "work", PermissionMode: proto.PermissionModeAutonomous})
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		take[NativeSession](t, h)
		take[InputTaken](t, h)
		for {
			e, ok := next(t, h).(Event)
			if !ok {
				continue
			}
			if done, ok := e.Body.(*proto.EventItemCompleted); ok {
				if tool, ok := done.Item.Content.(*proto.ContentTool); ok && tool.Name == "Edit" {
					break
				}
			}
		}
		send(t, h, UserMessage("late"))
		if strings.Contains(contents(collectTurn(t, h, proto.PermissionDecisionAllow)), "late") {
			t.Fatal("read before turn ended")
		}
		take[InputTaken](t, h)
		if out := collectTurn(t, h, proto.PermissionDecisionAllow); len(completedItems(out)) != 8 || !strings.Contains(contents(out), `You asked: "late"`) {
			t.Fatal("no next turn")
		}
	})
}
