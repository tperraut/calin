package workflows

import (
	"calin/internal/core"
	"calin/internal/proto"
	"calin/internal/workflow"
	"strings"
	"testing"
	"time"
)

const draftYAML = `version: 1
name: Try
nodes:
  - { id: start, type: start }
  - { id: work, type: agent, prompt: "{{task}}" }
  - { id: ok, type: end }
edges:
  - { from: start, to: work }
  - { from: work.done, to: ok }
`

func TestSaveValidationMessages(t *testing.T) {
	if err := CheckedID("quick"); !core.IsKind(err, core.Invalid) || err.Error() != "\"quick\" cannot name a workflow file: use lowercase letters, digits, `-` and `_`, not `quick`" {
		t.Fatal(err)
	}
	if err := CheckedID("ok"); err != nil {
		t.Fatal(err)
	}
	if err := RefuseInvalid("ok", draftYAML); err != nil {
		t.Fatal(err)
	}
	bad := strings.ReplaceAll(draftYAML, "{{task}}", "")
	var messages []string
	for _, p := range ProblemsOf("bad", bad) {
		messages = append(messages, p.Message)
	}
	if err := RefuseInvalid("bad", bad); !core.IsKind(err, core.Invalid) || err.Error() != "the workflow does not validate:\n"+strings.Join(messages, "\n") {
		t.Fatal(err)
	}
}

func TestIdsAreFileNamesAndNeverQuick(t *testing.T) {
	for _, s := range []string{strings.Repeat("x", 64), "review", "a1", "fix-and-test", "x_y", "1"} {
		if !IsID(s) {
			t.Error(s)
		}
	}
	for _, s := range []string{"", "quick", "../x", "A", "-x", "a/b", "a.yaml", strings.Repeat("x", 65)} {
		if IsID(s) {
			t.Error(s)
		}
	}
}
func check(t *testing.T, yaml string) proto.WorkflowCheck {
	t.Helper()
	v, err := Check(proto.WorkflowCheckRequest{YAML: &yaml})
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func TestAYamlReadsAsADraftAndADraftRendersInTheFilesOrder(t *testing.T) {
	v := check(t, draftYAML)
	if len(v.Problems) != 0 || !strings.Contains(string(v.Draft), `"prompt":"{{task}}"`) {
		t.Fatal(v)
	}
	w, err := Check(proto.WorkflowCheckRequest{Draft: v.Draft})
	if err != nil || len(w.Problems) != 0 {
		t.Fatal(w, err)
	}
	last := -1
	for _, s := range []string{"version", "name", "nodes", "- id: start\n", "edges", "from: work.done\n"} {
		i := strings.Index(w.YAML, s)
		if i <= last {
			t.Fatal(w.YAML)
		}
		last = i
	}
}
func TestProblemsPointAtTheNodeTheyAreAbout(t *testing.T) {
	v := check(t, strings.ReplaceAll(draftYAML, "{{task}}", ""))
	found := false
	for _, p := range v.Problems {
		if p.NodeID != nil && *p.NodeID == "work" {
			found = true
		}
	}
	if !found {
		t.Fatal(v)
	}
	if v := check(t, "name: ["); v.Draft != nil || len(v.Problems) == 0 {
		t.Fatal(v)
	}
	for _, r := range []proto.WorkflowCheckRequest{{}, {Draft: []byte(`"x"`)}} {
		if _, err := Check(r); !core.IsKind(err, core.Invalid) {
			t.Error(err)
		}
	}
}
func TestCommentsAreToldAndAHashInAValueIsNotOne(t *testing.T) {
	for _, s := range []string{draftYAML, strings.ReplaceAll(draftYAML, "{{task}}", "# Task {{task}}"), "version: 1\nname: x\nnodes:\n  - id: a\n    type: agent\n    prompt: |\n      # Heading\n      text\n", "name: ["} {
		if workflow.HasComments(s) {
			t.Error(s)
		}
	}
	if !workflow.HasComments(strings.ReplaceAll(draftYAML, "Try", "Try # short")) {
		t.Fatal()
	}
	v := check(t, "# kept?\n"+draftYAML)
	w, err := Check(proto.WorkflowCheckRequest{Draft: v.Draft})
	if err != nil || !v.HasComments || w.HasComments || strings.Contains(w.YAML, "#") {
		t.Error(v, w, err)
	}
}
func TestAliasesCannotBlowASmallTextUp(t *testing.T) {
	now := time.Now()
	v := check(t, "a: &a ["+strings.Repeat("x,", 2000)+"]\nb: ["+strings.Repeat("*a,", 2000)+"]\n")
	if time.Since(now) >= 5*time.Second || len(v.Problems) == 0 || v.Draft != nil {
		t.Fatal(v.Problems)
	}
	if _, err := Check(proto.WorkflowCheckRequest{YAML: new(strings.Repeat("#", 1024*1024+1))}); !core.IsKind(err, core.Invalid) {
		t.Error(err)
	}
}

func TestADraftKeepsEmojiAndLines(t *testing.T) {
	draft := `{"version":1,"name":"N","nodes":[{"id":"a","type":"agent","prompt":"Fix it 🚀\nthen test\n"}]}`
	v, err := Check(proto.WorkflowCheckRequest{Draft: []byte(draft)})
	if want := "prompt: |\n    Fix it 🚀\n    then test\n"; err != nil || !strings.Contains(v.YAML, want) {
		t.Fatalf("%q %v", v.YAML, err)
	}
}

func TestCommentsBeforeSyntaxError(t *testing.T) {
	for src, want := range map[string]bool{
		"# before\nname: [":          true,
		"name: [ # oops":             true,
		"name: foo # inline\nb: [":   true,
		"name: ]\n# late":            false,
		"name: '# literal'\nb: [":    false,
		"name: |\n  # literal\nb: [": false,
	} {
		v, err := Check(proto.WorkflowCheckRequest{YAML: &src})
		if err != nil || v.HasComments != want {
			t.Errorf("%q: comments=%v, %v", src, v.HasComments, err)
		}
	}
}
