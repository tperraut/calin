package agents

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"uuid"

	"calin/internal/proto"
)

func lines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func recordings(t *testing.T, runner string, n int) []string {
	paths, err := filepath.Glob("../../../fixtures/" + runner + "/*/*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var result []string
	for _, path := range paths {
		if !strings.HasSuffix(path, ".expected.jsonl") {
			result = append(result, path)
		}
	}
	if len(result) < n {
		t.Fatal(result)
	}
	return result
}

func equalJSON(t *testing.T, got any, want string) {
	t.Helper()
	b, err := json.Marshal(got, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw(parse(string(b))), raw(parse(want))) {
		t.Fatalf("got %.1200s\nwant %.1200s", b, want)
	}
}

// withoutIDs are user messages as they are recorded: the id each one is sent with is random.
func withoutIDs(t *testing.T, messages ...obj) []obj {
	t.Helper()
	for _, m := range messages {
		if m["type"] != "user" || m.child("message")["content"] == nil {
			continue
		}
		if _, err := uuid.Parse(m.str("uuid")); err != nil {
			t.Fatal(m, err)
		}
		delete(m, "uuid")
	}
	return messages
}

func equalUserMessage(t *testing.T, want, got string) {
	t.Helper()
	equalJSON(t, withoutIDs(t, object(parse(got))), string(raw([]obj{claudeUser(want)})))
}

func golden(o Output) any {
	switch v := o.(type) {
	case Event:
		return obj{"event": v.Body}
	case PermissionVoid:
		return obj{"permission_void": v}
	case PermissionAsk:
		var access any = string(v.Access.Kind)
		if v.Access.Kind == Files {
			access = obj{"files": v.Access.Paths, "write": v.Access.Write}
		}
		result := obj{"permission_request": &v.Request, "access": access}
		if v.Subagent != nil {
			result["subagent"] = v.Subagent
		}
		return result
	case NativeSession:
		return obj{"native_session": obj{"id": v.ID, "model": v.Model}}
	case Limits:
		return obj{"limits": []proto.LimitWindow(v)}
	case LimitReached:
		return obj{"limit_reached": obj{"window": v.Window, "resets_at": v.ResetsAt}}
	case Retry:
		return obj{"retry": v}
	case CompactionAvailable:
		return obj{"compaction_available": v}
	case InputTaken:
		return "input_taken"
	case TurnEnded:
		return "turn_ended"
	case SubagentStart:
		return obj{"subagent_started": obj{"key": v.Key, "parent": v.Parent, "role": v.Role, "description": v.Description, "item_id": v.ItemID}}
	case SubagentEvent:
		return obj{"subagent_event": obj{"key": v.Key, "event": v.Body}}
	case SubagentEnded:
		return obj{"subagent_ended": obj{"key": v.Key, "ok": v.OK}}
	case Exited:
		return obj{"exited": v.Error}
	}
	panic(o)
}

func TestCodexRecordings(t *testing.T) {
	for _, path := range recordings(t, "codex", 24) {
		t.Run(filepath.Base(path), func(t *testing.T) {
			out := replayCodex(t, path)
			checkOutputs(t, path, out)
		})
	}
}

func replayCodex(t *testing.T, path string) []Output {
	var records, inputs []obj
	var prompt string
	params := StartParams{Cwd: "/work", PermissionMode: proto.PermissionModeAsk}
	for _, line := range lines(t, path) {
		rec := object(parse(line))
		records = append(records, rec)
		if rec.str("dir") != "in" {
			continue
		}
		m := rec.child("msg")
		inputs = append(inputs, m)
		p := m.child("params")
		switch m.str("method") {
		case "thread/start", "thread/resume":
			params.Model = textPtr(p["model"])
			params.Resume = textPtr(p["threadId"])
			switch p.str("sandbox") {
			case "workspace-write":
				params.PermissionMode = proto.PermissionModeAcceptEdits
			case "danger-full-access":
				params.PermissionMode = proto.PermissionModeAutonomous
			}
		case "turn/start":
			if prompt == "" {
				prompt = turnText(p)
			}
		}
	}
	c := newCodex(params, "codex-1")
	writes := c.open(prompt)
	var out []Output
	turns := 0
	for _, rec := range records {
		m := rec.child("msg")
		if rec.str("dir") == "out" {
			r := c.line(string(raw(m)))
			if r.fatal != nil {
				t.Fatal(*r.fatal)
			}
			out = append(out, r.outputs...)
			writes = append(writes, r.writes...)
			continue
		}
		switch m.str("method") {
		case "turn/start":
			turns++
			if turns > 1 {
				writes = append(writes, c.userMessage(turnText(m.child("params")))...)
			}
		case "turn/interrupt":
			writes = append(writes, c.interrupt()...)
		case "":
			d := Decision{RequestID: "codex-1-request-" + rpcText(m["id"]), Decision: proto.PermissionDecisionDeny}
			if m.child("result").str("decision") == "accept" {
				d.Decision = proto.PermissionDecisionAllow
			}
			writes = append(writes, c.decide(d))
		}
	}
	equalJSON(t, writes, string(raw(inputs)))
	return append(out, c.finish()...)
}

func turnText(p obj) string { return object(array(p["input"])[0]).str("text") }

func checkOutputs(t *testing.T, path string, out []Output) {
	t.Helper()
	claude := strings.Contains(path, "/claude/")
	turns := checkLifetimes(t, out, claude)
	if claude {
		results := 0
		for _, line := range lines(t, path) {
			r := object(parse(line))
			if r["dir"] == "out" && r.child("msg")["type"] == "result" {
				results++
			}
		}
		if turns != results {
			t.Fatal(turns, results)
		}
	}
	want := lines(t, strings.TrimSuffix(path, ".jsonl")+".expected.jsonl")
	for i, v := range out {
		if i >= len(want) {
			t.Fatalf("extra output %d %v", i, v)
		}
		equalJSON(t, golden(v), want[i])
	}
	if len(out) != len(want) {
		t.Fatalf("got %d of %d outputs", len(out), len(want))
	}
}

func TestClaudeRecordings(t *testing.T) {
	for _, path := range recordings(t, "claude", 18) {
		t.Run(filepath.Base(path), func(t *testing.T) {
			for _, answer := range []bool{false, true} {
				c := newClaude("/work", "claude-7")
				var out []Output
				for _, line := range lines(t, path) {
					rec := object(parse(line))
					m := rec.child("msg")
					if rec["dir"] == "out" {
						out = append(out, c.line(string(raw(m))).outputs...)
						continue
					}
					if !answer {
						continue
					}
					var written obj
					switch m.str("type") {
					case "user":
						written = withoutIDs(t, c.userMessage(object(array(m.child("message")["content"])[0]).str("text"))...)[0]
						delete(m, "uuid")
					case "control_request":
						if m.child("request")["subtype"] == "get_context_usage" {
							written = c.contextRequest()
						} else {
							written = c.interrupt()[0]
							if written["request_id"] != "calin-interrupt-1" {
								t.Fatal(written)
							}
						}
						written["request_id"] = m["request_id"]
					case "control_response":
						r := m.child("response")
						a := r.child("response")
						d := Decision{RequestID: r.str("request_id"), Decision: proto.PermissionDecisionDeny, Message: textPtr(a["message"])}
						if a["behavior"] == "allow" {
							d.Decision = proto.PermissionDecisionAllow
						}
						for _, u := range array(a["updatedPermissions"]) {
							update := object(u)
							if update["type"] == "addDirectories" {
								d.Grants = append(d.Grants, DirGrant{array(update["directories"])[0].(string), true})
							} else {
								rule := object(array(update["rules"])[0]).str("ruleContent")
								d.Grants = append(d.Grants, DirGrant{strings.TrimSuffix(strings.TrimPrefix(rule, "/"), "/**"), false})
							}
						}
						written = c.decide(d)
						if c.decide(d) != nil {
							t.Fatal("duplicate response")
						}
					default:
						t.Fatal(m)
					}
					equalJSON(t, written, string(raw(m)))
				}
				checkOutputs(t, path, append(out, c.finish()...))
			}
		})
	}
}
