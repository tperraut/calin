package workflow

import (
	"encoding/json/v2"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func valid(t *testing.T, s string) Workflow {
	t.Helper()
	w, p := Parse("test", s)
	if len(p) > 0 {
		t.Fatal(p)
	}
	return w
}

func spec(t *testing.T) Workflow {
	b, err := os.ReadFile("../../../docs/specs/2026-11-27-workflows.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(string(b), "## 2. File format")
	_, block, _ := strings.Cut(section, "```yaml\n")
	src, _, _ := strings.Cut(block, "```")
	return valid(t, src)
}

func TestSpec(t *testing.T) {
	w := spec(t)
	g := w.Graph()
	if w.Name != "Implement, test, review" || w.ID != "test" || *w.Description != "Optional one-liner." || *w.BudgetUSD != 5 || len(w.Nodes) != 9 || len(w.Edges) != 10 || w.Edges[0].Port != "next" || !reflect.DeepEqual(g.Edges, w.Edges) {
		t.Fatal(w)
	}
	for i, id := range strings.Fields("start implement tests retry fix review gate ok gave-up") {
		if g.Nodes[i].ID != id {
			t.Fatal(g)
		}
	}
	if !slices.Equal(w.Node("review").PortNames(), []string{"approve", "changes", "failed"}) || w.Node("tests").Kind != (CheckNode{TimeoutSeconds: 600}) || w.Node("ok").Kind != (EndNode{Success}) {
		t.Fatal(w)
	}
	if g.Nodes[4].Label != "The checks failed (attempt {{nodes.retry.iteration}} of {{n…" || g.Nodes[3].Label != "Up to 3 times" || g.Nodes[2].Label != "Repository checks" || !slices.Equal(g.Nodes[3].Ports, []Port{{"repeat", false}, {"exhausted", true}}) || len(g.Nodes[7].Ports) > 0 {
		t.Fatal(g)
	}
}

const basic = `version: 1
name: Quick
nodes:
 - {id: start, type: start}
 - {id: agent, type: agent, prompt: "{{task}}"}
 - {id: end, type: end}
edges:
 - {from: start, to: agent}
 - {from: agent.done, to: end}
`

func encoded(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestWorkflowJSON(t *testing.T) {
	if !reflect.DeepEqual(Quick().Graph(), valid(t, basic).Graph()) {
		t.Fatal("quick graph")
	}
	for _, w := range []Workflow{Quick(), spec(t)} {
		var back Workflow
		if err := json.Unmarshal([]byte(encoded(t, w)), &back); err != nil || !reflect.DeepEqual(w, back) {
			t.Fatalf("%v: %#v", err, back)
		}
	}
	for old, replacement := range map[string]string{`"to":"implement"`: `"to":"nowhere"`, `"timeout_seconds":600`: `"timeout_seconds":0`, `"max":3`: `"max":21`} {
		bad := strings.Replace(encoded(t, spec(t)), old, replacement, 1)
		var w Workflow
		if err := json.Unmarshal([]byte(bad), &w); err == nil || !strings.Contains(err.Error(), map[string]string{`"to":"nowhere"`: "nowhere", `"max":21`: "from 1 to 20", `"timeout_seconds":0`: "from 1 to 86400"}[replacement]) {
			t.Errorf("%s %v", bad, err)
		}
	}
}

func TestIDs(t *testing.T) {
	if _, p := Parse("good-id", basic); len(p) > 0 {
		t.Fatal(p)
	}
	for _, id := range []string{"Bad Name", "quick"} {
		_, p := Parse(id, strings.Replace(basic, "version: 1", "version: 2", 1))
		if len(p) != 2 || *p[0].Line != 1 || p[1].Line != nil || !strings.Contains(p.Error(), "\nworkflow id `"+id+"`") {
			t.Error(p)
		}
	}
	id := strings.Repeat("a", 40)
	if valid(t, strings.ReplaceAll(strings.ReplaceAll(basic, "agent", id), "type: "+id, "type: agent")).Node(id) == nil {
		t.Fatal(id)
	}
}

func TestLabels(t *testing.T) {
	for _, size := range []int{60, 61} {
		s := strings.Repeat("ø", size)
		w := valid(t, strings.Replace(basic, "{{task}}", s, 1))
		if size > 60 {
			s = strings.Repeat("ø", 59) + "…"
		}
		if w.Node("agent").Label() != s {
			t.Error(size)
		}
	}
	for _, p := range strings.Fields("failed fail exhausted reject") {
		if !IsFailurePort(p) {
			t.Error(p)
		}
	}
	for _, p := range strings.Fields("done pass repeat approve nothing answered next") {
		if IsFailurePort(p) {
			t.Error(p)
		}
	}
	if !slices.Equal(TypeCommit.DefaultPorts(), strings.Fields("done nothing failed")) || !slices.Equal(TypeCheck.Outputs(), strings.Fields("output exit_code")) || len(TypeEnd.DefaultPorts()) > 0 {
		t.Fatal("port/output definitions")
	}
}

func TestWorkflowJSONShape(t *testing.T) {
	src := encoded(t, Quick())
	for _, key := range []string{"fresh", "verdicts"} {
		var w Workflow
		b := strings.Replace(src, `"fresh":false`, `"`+key+`":null`, 1)
		if err := json.Unmarshal([]byte(b), &w); err == nil {
			t.Errorf("accepted null %s", key)
		}
	}
	var w Workflow
	withExtra := strings.Replace(src, `"from":"start"`, `"from":"start","extra":1`, 1)
	if err := json.Unmarshal([]byte(withExtra), &w); err != nil {
		t.Fatal(err)
	}
}

func TestTheRemovedShipNodeIsAnUnknownType(t *testing.T) {
	_, p := Parse("test", strings.Replace(basic, `type: agent, prompt: "{{task}}"`, "type: ship", 1))
	if len(p) != 1 || !strings.Contains(p.Error(), "node `agent`: unknown type `ship`; expected one of start, end, agent, check, loop, gate, ask, parallel, commit") {
		t.Fatal(p)
	}
}
