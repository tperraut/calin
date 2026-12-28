package workflow

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestUnwired(t *testing.T) {
	w := valid(t, `version: 1
name: Test
nodes:
 - {id: start, type: start}
 - {id: q, type: ask, question: "Ready for {{session.branch}}?", options: [yes, no]}
 - {id: c, type: check, command: "test {{nodes.q.answer}}", repo: api, timeout_seconds: 5}
 - {id: e, type: end}
edges:
 - {from: start, to: q}
 - {from: q, to: c}
 - {from: c.fail, to: e}
`)
	s, a := Start(w, context)
	if !reflect.DeepEqual(a, AskQuestion{"q", "Ready for calin/verbose-flag?", []string{"yes", "no"}}) {
		t.Fatal(a)
	}
	check := step(t, &s, NewResult("q", "answered").With("answer", "yes")).(RunCheck)
	if check.Node != "c" || *check.Check.Command != "test yes" || *check.Check.Repo != "api" || check.TimeoutSeconds != 5 {
		t.Fatal(check)
	}
	if answer(t, &s, "pass") != (Finish{Success, FinishReason{Kind: "unwired_port", Node: "c", Port: "pass"}}) {
		t.Fatal(s)
	}
	s, _ = Start(w, context)
	answer(t, &s, "answered")
	if answer(t, &s, "fail").(Finish).Status != Success {
		t.Fatal(s)
	}
}

const parallel = `version: 1
name: Parallel
nodes:
 - {id: start, type: start}
 - id: par
   type: parallel
   branches:
    - {id: api, prompt: "API part of {{task}}", repos: [api]}
    - {id: web, prompt: "Web part"}
 - {id: save, type: commit, message: "{{session.title}}: {{nodes.par.summary}}"}
 - {id: ship, type: ship, title: "{{session.title}}", draft: false}
 - {id: ok, type: end}
 - {id: bad, type: end, status: failed}
edges:
 - {from: start, to: par}
 - {from: par.done, to: save}
 - {from: save.done, to: ship}
 - {from: save.nothing, to: ok}
 - {from: ship.done, to: ok}
 - {from: ship.failed, to: bad}
`

func TestParallel(t *testing.T) {
	w := valid(t, parallel)
	s, a := Start(w, context)
	b := a.(StartParallel).Branches
	if a.NodeID() != "par" || len(b) != 2 || b[0].Prompt != "API part of Add a --verbose flag" || !slices.Equal(b[0].Repos, []string{"api"}) || b[1].Repos != nil {
		t.Fatal(b)
	}
	var labels []string
	for key, tpl := range w.Node("par").Templates() {
		labels = append(labels, key+"="+tpl.String())
	}
	if !slices.Equal(labels, []string{"branches[api].prompt=API part of {{task}}", "branches[web].prompt=Web part"}) {
		t.Fatal(labels)
	}
	if step(t, &s, NewResult("par", "done").With("summary", "both done")) != (Commit{"save", "Verbose flag: both done"}) {
		t.Fatal(s)
	}
	if _, _, err := Advance(s, NewResult("save", "done").With("summary", "x")); err == nil || err.Error() != "node `save` has no output `summary`; its outputs are none" {
		t.Fatal(err)
	}
	ship := answer(t, &s, "done").(Ship)
	if *ship.Title != "Verbose flag" || ship.Draft {
		t.Fatal(ship)
	}
	if answer(t, &s, "failed") != (Finish{Failed, FinishReason{Kind: "end_node", Node: "bad"}}) {
		t.Fatal(s)
	}
	for ports, want := range map[string]EndStatus{"failed": Failed, "done nothing": Success, "done failed": Failed, "done done done": Success} {
		s, _ = Start(w, context)
		for _, port := range strings.Fields(ports) {
			answer(t, &s, port)
		}
		if s.Finish.Status != want {
			t.Fatal(s)
		}
	}
}

func TestActionJSON(t *testing.T) {
	for _, a := range []Action{RunAgent{Node: "n", Verdicts: []string{"yes"}}, RunCheck{"c", CheckCommand{Kind: "command", Command: new("ls")}, 20}, AskGate{"g", "?"}, AskQuestion{"q", "?", []string{"y"}}, StartParallel{"p", []ParallelBranch{{ID: "one"}}}, Commit{"m", "hi"}, Ship{"s", nil, true}, Finish{Success, FinishReason{Kind: "end_node", Node: "ok"}}} {
		b, err := MarshalAction(a)
		if err != nil {
			t.Fatal(err)
		}
		back, err := UnmarshalAction(b)
		if err != nil || !reflect.DeepEqual(back, a) {
			t.Fatalf("%s %v", b, err)
		}
		if a.NodeID() == "c" && !strings.Contains(string(b), `"repo":null`) {
			t.Error(string(b))
		}
	}
	s, _ := Start(Quick(), context)
	answer(t, &s, "done")
	if !strings.Contains(encoded(t, s.Snapshot()), `"state":"finished","port":null`) {
		t.Error(encoded(t, s.Snapshot()))
	}
}
