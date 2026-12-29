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

func completedItems(out []Output) []proto.Item {
	var items []proto.Item
	for _, o := range out {
		var body proto.EventBody
		if e, ok := o.(Event); ok {
			body = e.Body
		}
		if e, ok := o.(SubagentEvent); ok {
			body = e.Body
		}
		if e, ok := body.(*proto.EventItemCompleted); ok {
			items = append(items, e.Item)
		}
	}
	return items
}

func TestMockSequence(t *testing.T) {
	h := mock(t, StartParams{Prompt: "Fix the flaky login test\nsecond line", StartSeq: 3, PermissionMode: proto.PermissionModeAutonomous})
	var nextID int
	for turn := range 2 {
		if turn > 0 {
			send(t, h, Interrupt{})
			send(t, h, UserMessage("second"))
		}
		out := collectTurn(t, h, proto.PermissionDecisionAllow)
		checkLifetimes(t, out, false)
		var trace, chunks []string
		var task string
		outputs := 0
		var stack []string
		for _, o := range out {
			var body proto.EventBody
			if e, ok := o.(Event); ok {
				body = e.Body
			}
			if e, ok := o.(SubagentEvent); ok {
				if task == "" || e.Key != task {
					t.Fatal(e)
				}
				body = e.Body
				if _, ok := body.(*proto.EventUsage); ok {
					t.Fatal(body)
				}
				if _, ok := body.(*proto.EventPlanUpdated); ok {
					t.Fatal(body)
				}
			}
			if e, ok := o.(SubagentStart); ok {
				task = e.Key
				if len(stack) != 1 || stack[0] != task || task != *e.ItemID || task != fmt.Sprintf("mock-3-%d", 4+turn*8) || e.Parent != nil || e.Description != "Read the project notes" || e.Role != "explorer" {
					t.Fatal(e)
				}
				trace = append(trace, "child")
			}
			if e, ok := o.(SubagentEnded); ok {
				if !e.OK || e.Key != task {
					t.Fatal(e)
				}
				trace = append(trace, "end")
				task = ""
			}
			if _, ok := body.(*proto.EventPlanUpdated); ok {
				trace = append(trace, "plan")
			}
			if v, ok := body.(*proto.EventItemStarted); ok {
				nextID++
				if v.Item.ID != fmt.Sprintf("mock-3-%d", nextID) {
					t.Fatal(v)
				}
				stack = append(stack, v.Item.ID)
			}
			if v, ok := body.(*proto.EventItemDelta); ok {
				if _, ok := v.Delta.(*proto.DeltaOutput); ok {
					outputs++
				}
				if d, ok := v.Delta.(*proto.DeltaText); ok {
					chunks = append(chunks, d.Text)
				}
				if d, ok := v.Delta.(*proto.DeltaOutput); ok && v.ItemID == fmt.Sprintf("mock-3-%d", 4+8*turn) {
					trace = append(trace, "answer")
					if d.Text != fmt.Sprintf("The notes file holds %d lines.\n", turn) {
						t.Fatal(d)
					}
				}
			}
			if v, ok := body.(*proto.EventItemCompleted); ok {
				if stack[len(stack)-1] != v.Item.ID {
					t.Fatal(stack, v)
				}
				stack = stack[:len(stack)-1]
				if v.Item.Status != proto.ItemStatusCompleted {
					t.Fatal(v)
				}
				switch content := v.Item.Content.(type) {
				case *proto.ContentText:
					trace = append(trace, "text")
				case *proto.ContentReasoning:
					trace = append(trace, "reasoning")
				case *proto.ContentTool:
					trace = append(trace, content.Name)
					want := map[string]proto.ToolKind{"Bash": proto.ToolKindExecute, "Read": proto.ToolKindRead, "Agent": proto.ToolKindTask, "Edit": proto.ToolKindEdit}
					if content.ToolKind != want[content.Name] {
						t.Fatal(content)
					}
					if len(content.Locations) != 0 {
						t.Fatal(content)
					}
					if content.Name == "Agent" {
						equalJSON(t, content.Input, `{"description":"Read the project notes","subagent_type":"explorer","prompt":"Read calin-mock-notes.md and say what it holds."}`)
						if content.ToolKind != proto.ToolKindTask || content.Title != "Read the project notes" || *content.Output != fmt.Sprintf("The notes file holds %d lines.\n", turn) {
							t.Fatal(content)
						}
					}
					if content.Name == "Read" && *content.Output != fmt.Sprintf("%d notes from earlier turns\n", turn) {
						t.Fatal(content)
					}
				}
			}
		}
		if nextID != 8*(turn+1) || outputs < 2 || strings.Join(trace, " ") != "reasoning text plan Bash plan child Read text end answer Agent Edit plan text plan" {
			t.Fatal(trace)
		}
		if !slices.Equal(chunks[:4], []string{"I'll start by ", "running the test suite ", "to see where ", "things stand."}) {
			t.Fatal(chunks)
		}
		if turn == 0 && (!strings.Contains(contents(out), "Fix the flaky login test") || strings.Contains(contents(out), "second line")) {
			t.Fatal(contents(out))
		}
	}
}

func TestMockWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		period := 5 * time.Hour
		boundary := time.UnixMilli((time.Now().UnixMilli()/period.Milliseconds() + 1) * period.Milliseconds())
		time.Sleep(time.Until(boundary) - time.Millisecond)
		if w := mockWindow(100); w.Used != .95 || *w.ResetsAt != boundary.UnixMilli() {
			t.Fatal(w)
		}
		time.Sleep(time.Millisecond)
		if w := mockWindow(1); *w.ResetsAt != boundary.Add(period).UnixMilli() {
			t.Fatal(w)
		}
	})
}

func TestMockDenial(t *testing.T) {
	for _, denied := range []string{"Edit", "Bash"} {
		dir := t.TempDir()
		h := mock(t, StartParams{Prompt: "deny the command", PermissionMode: proto.PermissionModeAsk, Cwd: dir})
		var rejected string
		out := collectDeciding(t, h, func(ask PermissionAsk) Decision {
			d := Decision{RequestID: ask.Request.ID, Decision: proto.PermissionDecisionAllow}
			if ask.Request.ToolName == denied {
				d.Decision = proto.PermissionDecisionDeny
				d.Message = new("not now")
				rejected = *ask.Request.ItemID
			}
			return d
		})
		for _, o := range out {
			if e, ok := o.(Event); ok {
				if v, ok := e.Body.(*proto.EventItemDelta); ok && v.ItemID == rejected {
					t.Fatal(v)
				}
			}
		}
		items := completedItems(out)
		if len(items) != 8 || !strings.Contains(contents(out), "deny the command") || rejected == "" {
			t.Fatal(out)
		}
		for _, item := range items {
			if item.ID == rejected {
				if item.Status != proto.ItemStatusDeclined || *item.Content.(*proto.ContentTool).Output != "not now" {
					t.Fatal(item)
				}
			} else if item.Status != proto.ItemStatusCompleted {
				t.Fatal(item)
			}
		}
		if u := out[len(out)-3].(Event).Body.(*proto.EventUsage); u.TokensIn != 1200 || u.TokensOut != 350 || u.CostUSD != .0125 {
			t.Fatal(u)
		}
		if _, err := os.Stat(filepath.Join(dir, notes)); os.IsNotExist(err) != (denied == "Edit") {
			t.Fatal(err)
		}
	}
}

func TestMockPermissionInterrupt(t *testing.T) {
	h := mock(t, StartParams{Prompt: "first", PermissionMode: proto.PermissionModeAsk})
	for {
		if ask, ok := next(t, h).(PermissionAsk); ok {
			send(t, h, Interrupt{})
			item := take[Event](t, h).Body.(*proto.EventItemCompleted).Item
			if item.ID != *ask.Request.ItemID || item.Status != proto.ItemStatusFailed || item.Content.(*proto.ContentTool).ToolKind != proto.ToolKindExecute {
				t.Fatal(item)
			}
			take[TurnEnded](t, h)
			send(t, h, Decision{RequestID: ask.Request.ID, Decision: proto.PermissionDecisionDeny})
			break
		}
	}
	send(t, h, UserMessage("second"))
	items := completedItems(collectTurn(t, h, proto.PermissionDecisionAllow))
	if len(items) != 8 {
		t.Fatal(items)
	}
	for _, item := range items {
		if item.Status != proto.ItemStatusCompleted {
			t.Fatal(item)
		}
	}
}

func TestMockPermissionModes(t *testing.T) {
	dir := t.TempDir()
	var autonomous []Output
	for _, mode := range []proto.PermissionMode{proto.PermissionModeAutonomous, proto.PermissionModeAsk, proto.PermissionModeAcceptEdits} {
		h := mock(t, StartParams{Cwd: dir, Prompt: "work", PermissionMode: mode})
		out := collectTurn(t, h, proto.PermissionDecisionAllow)
		checkLifetimes(t, out, false)
		var asks []PermissionAsk
		var events []Output
		for _, o := range out {
			if ask, ok := o.(PermissionAsk); ok {
				if ask.Subagent != nil {
					t.Fatal(ask)
				}
				asks = append(asks, ask)
			} else if _, limit := o.(Limits); !limit {
				events = append(events, o)
			}
		}
		if mode == proto.PermissionModeAutonomous {
			if len(asks) != 0 {
				t.Fatal(asks)
			}
			autonomous = events
			continue
		}
		items := completedItems(events)
		if !reflect.DeepEqual(events, autonomous) || len(asks) == 0 {
			t.Fatal(mode, events)
		}
		cmd := asks[0]
		if cmd.Access.Kind != Other || cmd.Request.ToolKind != proto.ToolKindExecute || cmd.Request.Title != "cargo test -q" || *cmd.Request.ItemID != items[2].ID {
			t.Fatal(cmd)
		}
		equalJSON(t, cmd.Request.Input, `{"command":"cargo test -q"}`)
		if mode == proto.PermissionModeAcceptEdits {
			if len(asks) != 1 {
				t.Fatal(asks)
			}
			continue
		}
		if len(asks) != 2 {
			t.Fatal(asks)
		}
		edit := asks[1]
		if cmd.Request.ID == edit.Request.ID || edit.Request.Title != notes || edit.Request.ToolKind != proto.ToolKindEdit || *edit.Request.ItemID != items[6].ID || !reflect.DeepEqual(edit.Access, ToolAccess{Kind: Files, Paths: []string{filepath.Join(dir, notes)}, Write: true}) {
			t.Fatal(edit)
		}
	}
}

func TestMockQueuedBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := MockRunner{}
		if !r.TakesInputMidTurn() {
			t.Fatal("no steering")
		}
		h, err := r.Start(t.Context(), StartParams{Prompt: "first", PermissionMode: proto.PermissionModeAutonomous})
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		take[NativeSession](t, h)
		take[InputTaken](t, h)
		for {
			if _, ok := next(t, h).(SubagentStart); ok {
				break
			}
		}
		send(t, h, UserMessage("extra"))
		send(t, h, UserMessage("demo: impact release"))
		var marks []string
		for {
			o := next(t, h)
			if _, ok := o.(SubagentEnded); ok {
				marks = append(marks, "end")
			}
			if _, ok := o.(InputTaken); ok {
				marks = append(marks, "taken")
			}
			if e, ok := o.(Event); ok {
				if v, ok := e.Body.(*proto.EventItemCompleted); ok {
					if tool, ok := v.Item.Content.(*proto.ContentTool); ok {
						marks = append(marks, tool.Name)
					}
				}
			}
			if _, ok := o.(TurnEnded); ok {
				break
			}
		}
		if strings.Join(marks, " ") != "end Agent taken Edit" {
			t.Fatal(marks)
		}
		take[InputTaken](t, h)
		if got := contents(collectTurn(t, h, proto.PermissionDecisionAllow)); !strings.Contains(got, "Low: a color without a dark value would show unreadable text.") {
			t.Fatal(got)
		}
	})
}
