package workflow

import (
	"encoding/json/v2"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var context = Context{"Add a --verbose flag", "Verbose flag", "calin/verbose-flag"}

func step(t *testing.T, s *RunState, r NodeResult) Action {
	t.Helper()
	next, a, err := Advance(*s, r)
	if err != nil {
		t.Fatal(err)
	}
	*s = next
	if !reflect.DeepEqual(a, s.PendingAction()) {
		t.Fatalf("pending: %#v vs %#v", a, s.PendingAction())
	}
	return a
}

func answer(t *testing.T, s *RunState, port string) Action {
	t.Helper()
	return step(t, s, NewResult(*s.Active, port))
}

func TestQuick(t *testing.T) {
	s, a := Start(Quick(), context)
	if !reflect.DeepEqual(a, RunAgent{Node: "agent", Prompt: context.Task}) {
		t.Fatal(a)
	}
	done := NewResult("agent", "done").With("summary", "Done.")
	if step(t, &s, done) != (Finish{Success, FinishReason{Kind: "end_node", Node: "end"}}) {
		t.Fatal(s)
	}
	if _, _, err := Advance(s, done); err == nil {
		t.Fatal("accepted after finish")
	}
	s, _ = Start(Quick(), context)
	if answer(t, &s, "failed") != (Finish{Failed, FinishReason{Kind: "unwired_port", Node: "agent", Port: "failed"}}) {
		t.Fatal(s)
	}
}

func TestSuccess(t *testing.T) {
	s, a := Start(spec(t), context)
	if a.(RunAgent).Prompt != context.Task || a.NodeID() != "implement" || a.(RunAgent).Fresh {
		t.Fatal(a)
	}
	if step(t, &s, NewResult("implement", "done").With("summary", "Added.")) != (RunCheck{"tests", CheckCommand{Kind: "repo_defaults"}, 600}) {
		t.Fatal(s)
	}
	review := step(t, &s, NewResult("tests", "pass").With("exit_code", "0")).(RunAgent)
	words := []string{"approve", "changes"}
	if review.Node != "review" || !review.Fresh || !slices.Equal(review.Verdicts, words) || review.Prompt != "Review the changes on this branch.\n\n"+VerdictInstruction(words) {
		t.Fatal(review)
	}
	text := "Looks right.\nVERDICT: approve"
	v := ExtractVerdict(text, words)
	if step(t, &s, NewResult("review", v.Port()).With("summary", text).With("verdict", v.Word)) != (AskGate{"gate", "Open pull requests?"}) {
		t.Fatal(s)
	}
	if answer(t, &s, "approve") != (Ship{"ship", nil, true}) {
		t.Fatal(s)
	}
	if step(t, &s, NewResult("ship", "done").With("urls", "https://x/1")) != (Finish{Success, FinishReason{Kind: "end_node", Node: "ok"}}) {
		t.Fatal(s)
	}
	snap := s.Snapshot()
	var taken []string
	for _, e := range snap.TakenEdges {
		taken = append(taken, e.From+"."+e.Port+">"+e.To)
	}
	if strings.Join(taken, " ") != "start.next>implement implement.done>tests tests.pass>review review.approve>gate gate.approve>ship ship.done>ok" || snap.Steps != 7 || snap.Nodes[8].State.State != "finished" || snap.Nodes[8].State.Port != nil || snap.Nodes[4].State.State != "idle" || snap.Nodes[4].Runs != 0 || *snap.Nodes[3].Iteration != 0 || *snap.Nodes[5].State.Port != "approve" {
		t.Fatal(snap)
	}
}

func TestRetries(t *testing.T) {
	s, _ := Start(spec(t), context)
	answer(t, &s, "done")
	r := NewResult("tests", "fail").With("output", "1 test failed: {{task}}").With("exit_code", "101")
	fix := step(t, &s, r).(RunAgent)
	retry := s.Snapshot().Nodes[3]
	if fix.Node != "fix" || fix.Prompt != "The checks failed (attempt 1 of 3):\n1 test failed: {{task}}\n" || *retry.Iteration != 1 || retry.Runs != 1 || *retry.State.Port != "repeat" || s.Snapshot().Nodes[4].State.State != "active" {
		t.Fatal(s)
	}
	if answer(t, &s, "done").NodeID() != "tests" || answer(t, &s, "pass").NodeID() != "review" {
		t.Fatal(s)
	}
	fix = step(t, &s, NewResult("review", "changes").With("verdict", "changes")).(RunAgent)
	if fix.Prompt != "The checks failed (attempt 2 of 3):\n\n" || s.Nodes["tests"].Runs != 2 {
		t.Fatal(s)
	}
}

func TestPreviewAndExhaustion(t *testing.T) {
	s, _ := Start(spec(t), context)
	answer(t, &s, "done")
	for i := 1; i <= 3; i++ {
		r := NewResult("tests", "fail").With("output", "short")
		want := "short"
		if i == 1 {
			want = "partial {{task}}"
			r.CheckPreview = &want
		}
		fix := step(t, &s, r).(RunAgent)
		if fix.Node != "fix" || fix.Prompt != fmt.Sprintf("The checks failed (attempt %d of 3):\n%s\n", i, want) || s.Outputs["tests"]["output"] != "short" {
			t.Fatal(fix)
		}
		answer(t, &s, "done")
	}
	if answer(t, &s, "fail") != (Finish{Failed, FinishReason{Kind: "end_node", Node: "gave-up"}}) {
		t.Fatal(s)
	}
	l := s.Snapshot().Nodes[3]
	if *l.Iteration != 3 || l.Runs != 4 || *l.State.Port != "exhausted" || s.Outputs["retry"]["iteration"] != "3" {
		t.Fatal(l)
	}
}

func TestRejections(t *testing.T) {
	s, _ := Start(spec(t), context)
	answer(t, &s, "done")
	before := encoded(t, s)
	for _, r := range []NodeResult{NewResult("implement", "done"), NewResult("retry", "repeat"), NewResult("nope", "pass"), NewResult("tests", "done"), NewResult("tests", "pass").With("summary", "x")} {
		_, _, err := Advance(s, r)
		if err == nil || encoded(t, s) != before {
			t.Fatal(r)
		}
		if r.Node == "tests" && r.Port == "done" && err.Error() != "node `tests` has no port `done`; its ports are pass, fail" {
			t.Fatal(err)
		}
	}
	answer(t, &s, "pass")
	if _, _, err := Advance(s, NewResult("review", "done")); err == nil {
		t.Fatal("review needs a verdict")
	}
	answer(t, &s, "approve")
	if step(t, &s, NewResult("gate", "reject").With("comment", "not yet")) != (Finish{Failed, FinishReason{Kind: "unwired_port", Node: "gate", Port: "reject"}}) || s.Outputs["gate"]["comment"] != "not yet" {
		t.Fatal(s)
	}
}

func TestReplay(t *testing.T) {
	s, _ := Start(spec(t), context)
	restored, _ := Start(spec(t), context)
	for i, r := range []NodeResult{NewResult("implement", "done").With("summary", "first"), NewResult("tests", "fail").With("output", "e1"), NewResult("fix", "done"), NewResult("tests", "pass"), NewResult("review", "changes").With("verdict", "changes"), NewResult("fix", "done").With("summary", "second"), NewResult("tests", "pass"), NewResult("review", "approve"), NewResult("gate", "approve").With("comment", "go"), NewResult("ship", "done")} {
		if i == 5 {
			restored = RunState{}
			if err := json.Unmarshal([]byte(encoded(t, s)), &restored); err != nil {
				t.Fatal(err)
			}
			if restored.PendingAction().NodeID() != "fix" || !reflect.DeepEqual(restored.PendingAction(), s.PendingAction()) {
				t.Fatal(restored)
			}
		}
		a, b := step(t, &s, r), step(t, &restored, r)
		if !reflect.DeepEqual(a, b) || encoded(t, s) != encoded(t, restored) {
			t.Fatal(i)
		}
	}
	if s.Finish.Status != Success || *s.Snapshot().Nodes[3].Iteration != 2 || s.Snapshot().Nodes[8].State.State != "finished" {
		t.Fatal(s)
	}
}

func TestStepCeiling(t *testing.T) {
	nodes := "version: 1\nname: Steps\nnodes:\n - {id: start, type: start}\n - {id: l, type: loop, max: 20}\n - {id: e, type: end}\n"
	edges := "edges:\n - {from: start, to: l}\n - {from: l.repeat, to: a1}\n - {from: l.exhausted, to: e}\n"
	for i := 1; i <= 50; i++ {
		nodes += fmt.Sprintf(" - {id: a%d, type: agent, prompt: p}\n", i)
		to := fmt.Sprintf("a%d", i+1)
		if i == 50 {
			to = "l"
		}
		edges += fmt.Sprintf(" - {from: a%d.done, to: %s}\n", i, to)
	}
	s, _ := Start(valid(t, nodes+edges), context)
	for i := 0; s.Active != nil; i++ {
		if i >= MaxSteps {
			t.Fatal("never ended")
		}
		answer(t, &s, "done")
	}
	if s.Steps != MaxSteps || s.Finish.Status != Failed || !strings.Contains(s.Finish.Reason.String(), "1000 node activations") {
		t.Fatal(s)
	}
}
