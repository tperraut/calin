package agents

import (
	"testing"

	"calin/internal/proto"
)

func checkLifetimes(t *testing.T, out []Output, claude bool) int {
	t.Helper()
	started, requests, keys := map[string]bool{}, map[string]bool{}, map[string]bool{}
	open, parents, streamed := map[string]string{}, map[string]string{}, map[string]string{}
	turns := 0
	checkOpen := func(id, owner string) {
		if who, ok := open[id]; !ok || who != owner {
			t.Fatalf("not open for %q: %q", owner, id)
		}
	}
	checkClosed := func(owner string) {
		for id, who := range open {
			if who == owner {
				t.Fatalf("%q left %q open", owner, id)
			}
		}
	}
	checkOwner := func(id string) {
		if _, ok := parents[id]; id != "" && !ok {
			t.Fatalf("unknown subagent %q", id)
		}
	}
	for _, o := range out {
		owner := ""
		var body proto.EventBody
		switch v := o.(type) {
		case Event:
			body = v.Body
		case SubagentEvent:
			owner = v.Key
			checkOwner(owner)
			body = v.Body
		case SubagentStart:
			if keys[v.Key] {
				t.Fatal("duplicate key", v.Key)
			}
			keys[v.Key] = true
			if v.Parent != nil {
				owner = *v.Parent
				checkOwner(owner)
			}
			parents[v.Key] = owner
			if claude {
				checkOpen(*v.ItemID, owner)
			} else if v.ItemID == nil || !started[*v.ItemID] {
				t.Fatal("missing call", v)
			}
		case SubagentEnded:
			checkOwner(v.Key)
			checkClosed(v.Key)
			for _, p := range parents {
				if claude && p == v.Key {
					t.Fatal("child still running")
				}
			}
			delete(parents, v.Key)
		case PermissionVoid:
			if !requests[string(v)] || claude {
				t.Fatal(v)
			}
			delete(requests, string(v))
		case PermissionAsk:
			if requests[v.Request.ID] {
				t.Fatal("duplicate request")
			}
			requests[v.Request.ID] = true
			if v.Subagent != nil {
				owner = *v.Subagent
				checkOwner(owner)
			}
			if claude {
				checkOpen(*v.Request.ItemID, owner)
			}
		case Limits:
			if len(v) == 0 {
				t.Fatal("empty limits")
			}
			for _, w := range v {
				if w.Used < 0 || w.Used > 1 {
					t.Fatal(w)
				}
			}
		case TurnEnded:
			turns++
			checkClosed("")
		case Retry:
			if claude {
				t.Fatal(o)
			}
		case Exited, LimitReached:
			t.Fatal(o)
		case CompactionAvailable, InputTaken, NativeSession:
		}
		if e, ok := body.(*proto.EventItemStarted); ok {
			if started[e.Item.ID] || e.Item.Status != proto.ItemStatusRunning {
				t.Fatal(e)
			}
			started[e.Item.ID] = true
			open[e.Item.ID] = owner
		}
		if e, ok := body.(*proto.EventItemDelta); ok {
			checkOpen(e.ItemID, owner)
			switch d := e.Delta.(type) {
			case *proto.DeltaText:
				streamed[e.ItemID] += d.Text
			case *proto.DeltaReasoning:
				streamed[e.ItemID] += d.Text
			case *proto.DeltaOutput:
				streamed[e.ItemID] += d.Text
			}
		}
		if e, ok := body.(*proto.EventItemCompleted); ok {
			id := e.Item.ID
			checkOpen(id, owner)
			delete(open, id)
			if e.Item.Status == proto.ItemStatusRunning {
				t.Fatal(e)
			}
			if claude {
				var text string
				switch c := e.Item.Content.(type) {
				case *proto.ContentText:
					text = c.Text
				case *proto.ContentReasoning:
					text = c.Text
				case *proto.ContentTool:
					if streamed[id] != "" {
						t.Fatal(id)
					}
					continue
				}
				if text == "" || streamed[id] != "" && streamed[id] != text {
					t.Fatal("bad deltas", id)
				}
			}
		}
		if _, ok := body.(*proto.EventUsage); ok && owner != "" {
			t.Fatal("subagent usage")
		}
	}
	if turns == 0 || len(open)+len(parents) > 0 {
		t.Fatal(turns, open, parents)
	}
	return turns
}
