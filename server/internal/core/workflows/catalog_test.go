package workflows

import (
	"calin/internal/core"
	"calin/internal/proto"
	"calin/internal/testkit"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestMain(m *testing.M) { testkit.Main(m) }

func TestCatalogResolvesLinksBeforeParents(t *testing.T) {
	c, home := catalog(t, "linked.yaml")
	path := t.TempDir() + "/link"
	if err := os.Symlink(filepath.Join(home, ".calin"), path); err != nil {
		t.Fatal(err)
	}
	c.Reload(new(path + "/.."))
	if got := ids(c.List()); got != "quick,linked" {
		t.Fatal(got)
	}
}

const valid = `
version: 1
name: Implement and test
description: The usual round.
budget_usd: 2.5
nodes:
  - { id: start, type: start }
  - { id: implement, type: agent, prompt: "{{task}}" }
  - { id: tests, type: check, command: "make test" }
  - { id: retry, type: loop, max: 3 }
  - { id: review, type: agent, prompt: "Review it.", verdicts: [approve, reject] }
  - { id: ok, type: end }
edges:
  - { from: start, to: implement }
  - { from: implement.done, to: tests }
  - { from: tests.pass, to: review }
  - { from: tests.fail, to: retry }
  - { from: retry.repeat, to: implement }
  - { from: review.approve, to: ok }
`

func write(t *testing.T, root, name, yaml string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, Dir, name), []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
}
func catalog(t *testing.T, names ...string) (*Catalog, string) {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, Dir), 0700); err != nil {
		t.Fatal(err)
	}
	c := &Catalog{}
	c.Reload(&home)
	for _, name := range names {
		write(t, home, name, valid)
	}
	return c, home
}
func ids(list []proto.WorkflowInfo) string {
	var names []string
	for _, w := range list {
		names = append(names, w.ID)
	}
	return strings.Join(names, ",")
}
func TestWithoutAHomeRepoThereIsOnlyQuick(t *testing.T) {
	var c Catalog
	list := c.List()
	q := list[0]
	if ids(list) != "quick" || !q.Builtin || q.Name != "Quick" || q.Problem != nil || q.BudgetUSD != nil || len(q.Graph.Edges) != 2 || len(q.Graph.Nodes) != 3 {
		t.Fatal(list)
	}
	for i, k := range []string{"start", "agent", "end"} {
		if q.Graph.Nodes[i].Kind != k {
			t.Error(k)
		}
	}
	for _, id := range []*string{nil, new("quick"), new(""), new("   ")} {
		if w, e := c.Resolve(id); w != nil || e != nil {
			t.Fatal(w, e)
		}
	}
	if _, err := c.Resolve(new("implement")); !core.IsKind(err, core.Invalid) {
		t.Error(err)
	}
	empty, _ := catalog(t)
	if ids(empty.List()) != "quick" {
		t.Error(empty.List())
	}
}
func TestFilesAreListedByIdWithTheirGraphOrTheirProblems(t *testing.T) {
	c, h := catalog(t, "zeta.yml", "implement.yaml", "notes.txt", "README.md")
	write(t, h, "broken.yaml", "version: 2\nname: Broken\nnodes: []\nedges: []\n")
	if err := os.Mkdir(filepath.Join(h, Dir, "folder.yaml"), 0700); err != nil {
		t.Fatal(err)
	}
	list := c.List()
	if ids(list) != "quick,broken,implement,zeta" {
		t.Fatal(list)
	}
	w := list[2]
	g := w.Graph
	if w.Builtin || w.Name != "Implement and test" || *w.Description != "The usual round." || *w.BudgetUSD != 2.5 || w.Problem != nil || !reflect.DeepEqual(g, list[3].Graph) {
		t.Fatal(w)
	}
	if len(g.Nodes) != 6 || len(g.Edges) != 6 || g.Edges[0] != (proto.WorkflowEdge{From: "start", Port: "next", To: "implement"}) || g.Edges[4].Port != "repeat" {
		t.Fatal(g)
	}
	for i, row := range [][2]string{{"start", "next"}, {"implement", "done -failed"}, {"tests", "pass -fail"}, {"retry", "repeat -exhausted"}, {"review", "approve -reject -failed"}, {"ok", ""}} {
		n := g.Nodes[i]
		var ports []string
		for _, p := range n.Ports {
			v := p.Name
			if p.Failure {
				v = "-" + v
			}
			ports = append(ports, v)
		}
		if n.ID != row[0] || strings.Join(ports, " ") != row[1] {
			t.Error(n)
		}
	}
	n := g.Nodes
	if n[1].Kind != "agent" || n[1].Label != "{{task}}" || n[2].Label != "make test" || n[3].Label != "Up to 3 times" || *core.LoopMax(&n[3]) != 3 || core.LoopMax(&n[2]) != nil {
		t.Fatal(n)
	}
	b := list[1]
	if b.Name != "broken" || b.Graph != nil || !strings.Contains(*b.Problem, "\n") || !strings.Contains(*b.Problem, "version") {
		t.Fatal(b)
	}
	for _, id := range []string{"implement", " zeta "} {
		if w, e := c.Resolve(&id); e != nil || w.ID != strings.TrimSpace(id) {
			t.Fatal(w, e)
		}
	}
	for _, id := range []string{"broken", "notes"} {
		if _, e := c.Resolve(&id); !core.IsKind(e, core.Invalid) || id == "broken" && !strings.Contains(e.Error(), "version") {
			t.Error(e)
		}
	}
}
func TestAnEditedFileShowsWithoutAReloadAndAnUnchangedOneIsNotParsedAgain(t *testing.T) {
	c, h := catalog(t, "implement.yaml")
	if c.List()[1].Name != "Implement and test" || len(c.stamps) != 1 {
		t.Fatal()
	}
	old := slices.Clone(c.stamps)
	c.List()
	if !slices.Equal(c.stamps, old) {
		t.Fatal()
	}
	write(t, h, "implement.yaml", strings.ReplaceAll(valid, "Implement and test", "Implement, test, repeat"))
	if c.List()[1].Name != "Implement, test, repeat" {
		t.Fatal()
	}
	write(t, h, "implement.yaml", "name: [")
	if b := c.List()[1]; b.Problem == nil || b.Graph != nil {
		t.Error(b)
	}
	if _, e := c.Resolve(new("implement")); !core.IsKind(e, core.Invalid) {
		t.Error(e)
	}
	write(t, h, "implement.yaml", valid)
	write(t, h, "second.yml", valid)
	if ids(c.List()) != "quick,implement,second" {
		t.Fatal()
	}
	if err := os.Remove(filepath.Join(h, Dir, "second.yml")); err != nil {
		t.Fatal(err)
	}
	if _, e := c.Resolve(new("second")); e == nil || ids(c.List()) != "quick,implement" {
		t.Fatal()
	}
	c.Reload(nil)
	if ids(c.List()) != "quick" {
		t.Error(c.List())
	}
}
func TestTwoFilesWithOneIdAndIdsThatCannotBeAreListedAsProblems(t *testing.T) {
	c, _ := catalog(t, "twice.yaml", "twice.yml", "Not An Id.yaml", "quick.yaml")
	l := c.List()
	if ids(l) != "quick,.calin/workflows/quick.yaml,Not An Id,twice" || !l[0].Builtin || l[0].Graph == nil {
		t.Fatal(l)
	}
	for _, w := range l[1:] {
		if w.Builtin || w.Graph != nil || w.Problem == nil {
			t.Fatal(w)
		}
		if _, e := c.Resolve(&w.ID); !core.IsKind(e, core.Invalid) {
			t.Error(e)
		}
	}
	if *l[1].Problem != "the id `quick` is reserved for the built-in workflow; rename the file" || !strings.Contains(*l[3].Problem, "twice.yaml") || !strings.Contains(*l[3].Problem, "twice.yml") {
		t.Fatal(l)
	}
	if w, e := c.Resolve(new("quick")); w != nil || e != nil {
		t.Fatal(w, e)
	}
}
func TestNoTwoListedWorkflowsEverShareAnId(t *testing.T) {
	c, _ := catalog(t, "quick.yaml", "quick.yml", "quick.yaml.yaml", "Quick.yaml", "same.yaml", "same.yml", "with spaces.yaml", "UPPER.yml", "plain.yaml")
	seen := map[string]bool{}
	for _, w := range c.List() {
		if seen[w.ID] {
			t.Fatal(w.ID)
		}
		seen[w.ID] = true
	}
	for _, id := range []string{".calin/workflows/quick.yaml", ".calin/workflows/quick.yml"} {
		if _, err := c.Resolve(&id); !seen[id] || err == nil {
			t.Error(id)
		}
	}
	if w, e := c.Resolve(new("plain")); !seen["quick"] || w == nil || e != nil {
		t.Fatal(w, e)
	}
}

func TestCatalogCopies(t *testing.T) {
	c, _ := catalog(t, "sample.yaml")
	w, err := c.Resolve(new("sample"))
	if err != nil {
		t.Fatal(err)
	}
	w.Nodes[0].ID = "changed"
	*w.Description = "changed"
	*c.List()[1].BudgetUSD = 9
	got, err := c.Resolve(new("sample"))
	if err != nil || got.Nodes[0].ID != "start" || *got.Description != "The usual round." || *got.BudgetUSD != 2.5 {
		t.Fatal(got, err)
	}
}
