package workflows

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"calin/internal/core"
	"calin/internal/proto"
	"calin/internal/text"
	"calin/internal/workflow"
)

const (
	Dir   = ".calin/workflows"
	Quick = "quick"
)

type stamp struct {
	name     string
	modified time.Time
	size     int64
}
type loaded struct {
	workflow workflow.Workflow
	problem  string
}
type Catalog struct {
	mu     sync.Mutex
	dir    string
	stamps []stamp
	loaded map[string]loaded
}

func (c *Catalog) Reload(home *string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dir = ""
	if home != nil {
		c.dir = Dir
		if *home != "" {
			c.dir = *home + "/" + Dir
		}
	}
	c.stamps, c.loaded = nil, nil
}
func (c *Catalog) List() []proto.WorkflowInfo {
	list := []proto.WorkflowInfo{info(workflow.Quick(), true)}
	all := c.current()
	for _, id := range slices.Sorted(maps.Keys(all)) {
		item := all[id]
		if item.problem != "" {
			list = append(list, proto.WorkflowInfo{ID: id, Name: id, Problem: &item.problem})
		} else {
			list = append(list, info(item.workflow, false))
		}
	}
	return list
}
func (c *Catalog) Resolve(wanted *string) (*workflow.Workflow, error) {
	if wanted == nil {
		return nil, nil
	}
	id := strings.TrimSpace(*wanted)
	if id == "" || id == Quick {
		return nil, nil
	}
	item, ok := c.current()[id]
	if !ok {
		return nil, core.Errorf(core.Invalid, "unknown workflow %s", id)
	}
	if item.problem != "" {
		return nil, core.Errorf(core.Invalid, "the workflow %s cannot be used:\n%s", id, item.problem)
	}
	return new(clone(item.workflow)), nil
}
func (c *Catalog) current() map[string]loaded {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dir == "" {
		return nil
	}
	entries, _ := os.ReadDir(c.dir)
	var stamps []stamp
	for _, entry := range entries {
		name := entry.Name()
		ext := filepath.Ext(name)
		if ext != ".yaml" && ext != ".yml" || name == ext || !utf8.ValidString(name) {
			continue
		}
		meta, err := os.Stat(c.dir + "/" + name)
		if err == nil && meta.Mode().IsRegular() {
			stamps = append(stamps, stamp{name, meta.ModTime(), meta.Size()})
		}
	}
	if !slices.Equal(stamps, c.stamps) {
		c.loaded = load(c.dir, stamps)
		c.stamps = stamps
	}
	return c.loaded
}
func load(dir string, stamps []stamp) map[string]loaded {
	all := make(map[string]loaded)
	names := map[string]string{}
	for _, s := range stamps {
		id := strings.TrimSuffix(s.name, filepath.Ext(s.name))
		if id == Quick {
			all[Dir+"/"+s.name] = loaded{problem: "the id `quick` is reserved for the built-in workflow; rename the file"}
			continue
		}
		if other, ok := names[id]; ok {
			all[id] = loaded{problem: fmt.Sprintf("both %s and %s define the workflow %s; keep one of them", other, s.name, id)}
			continue
		}
		names[id] = s.name
		all[id] = read(dir, id, s)
	}
	return all
}
func read(dir, id string, s stamp) loaded {
	if s.size > MaxYAMLBytes {
		return loaded{problem: fmt.Sprintf("the file is larger than %d bytes, which no workflow is", MaxYAMLBytes)}
	}
	data, err := os.ReadFile(dir + "/" + s.name)
	if err != nil {
		return loaded{problem: "the file cannot be read: " + text.OSError(err)}
	}
	if !utf8.Valid(data) {
		return loaded{problem: "the file cannot be read: stream did not contain valid UTF-8"}
	}
	w, p := workflow.Parse(id, string(data))
	return loaded{w, p.Error()}
}
func info(w workflow.Workflow, builtin bool) proto.WorkflowInfo {
	return proto.WorkflowInfo{ID: w.ID, Name: w.Name, Description: core.ClonePtr(w.Description), Builtin: builtin, BudgetUSD: core.ClonePtr(w.BudgetUSD), Graph: new(Graph(w))}
}
func Graph(w workflow.Workflow) proto.WorkflowGraph {
	var g proto.WorkflowGraph
	for _, n := range w.Nodes {
		node := proto.WorkflowNodeInfo{ID: n.ID, Kind: string(n.Type()), Label: n.Label()}
		for _, p := range n.Ports() {
			node.Ports = append(node.Ports, proto.WorkflowPort(p))
		}
		g.Nodes = append(g.Nodes, node)
	}
	for _, e := range w.Edges {
		g.Edges = append(g.Edges, proto.WorkflowEdge(e))
	}
	return g
}
func clone(w workflow.Workflow) workflow.Workflow {
	w.Description, w.BudgetUSD = core.ClonePtr(w.Description), core.ClonePtr(w.BudgetUSD)
	w.Nodes, w.Edges = slices.Clone(w.Nodes), slices.Clone(w.Edges)
	for i, n := range w.Nodes {
		switch k := n.Kind.(type) {
		case workflow.AgentNode:
			k.Runner, k.Model, k.Verdicts = core.ClonePtr(k.Runner), core.ClonePtr(k.Model), slices.Clone(k.Verdicts)
			w.Nodes[i].Kind = k
		case workflow.CheckNode:
			k.Command, k.Repo = core.ClonePtr(k.Command), core.ClonePtr(k.Repo)
			w.Nodes[i].Kind = k
		case workflow.ShipNode:
			k.Title = core.ClonePtr(k.Title)
			w.Nodes[i].Kind = k
		case workflow.AskNode:
			k.Options = slices.Clone(k.Options)
			w.Nodes[i].Kind = k
		case workflow.ParallelNode:
			k.Branches = slices.Clone(k.Branches)
			for j, b := range k.Branches {
				k.Branches[j].Repos = slices.Clone(b.Repos)
			}
			w.Nodes[i].Kind = k
		case workflow.StartNode, workflow.EndNode, workflow.GateNode, workflow.LoopNode, workflow.CommitNode:
		}
	}
	return w
}
