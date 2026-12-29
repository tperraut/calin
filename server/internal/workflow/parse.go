package workflow

import (
	"fmt"
	"regexp"
	"strconv"
)

var topKeys = []string{"version", "name", "description", "budget_usd", "nodes", "edges"}
var branchKeys = []string{"id", "prompt", "repos"}
var edgeKeys = []string{"from", "to"}
var word = regexp.MustCompile("^[a-z][a-z0-9-]*$")

const idRule = "must match `[a-z][a-z0-9-]*` and be at most 40 characters"

func IsValidID(s string) bool { return len(s) <= MaxIDLen && word.MatchString(s) }

type draft struct {
	Workflow
	p            Problems
	top          location
	nodes, edges []location
	version      string
}

func Parse(id, source string) (Workflow, Problems) {
	d := draft{Workflow: Workflow{ID: id, Version: FormatVersion}}
	if !IsValidID(id) {
		d.p.add(0, document, "workflow id `%s` (the file name) "+idRule, id)
	} else if id == "quick" {
		d.p.add(0, document, "workflow id `quick` is reserved for the built-in workflow; rename the file")
	}
	doc, problem := read(source)
	if problem != nil {
		d.p = append(d.p, *problem)
	} else if doc.kind == "null" {
		d.p.add(0, document, "the file is empty; expected a mapping with `version`, `name`, `nodes` and `edges`")
	} else if r := mapping(doc, "the document", document, &d.p); r != nil {
		d.read(r)
		d.validate()
	}
	if len(d.p) > 0 {
		return Workflow{}, d.p.sorted()
	}
	return d.Workflow, nil
}

func (d *draft) read(r *reader) {
	r.allow(topKeys, "")
	if v := r.get("version", "an integer", "an integer from -170141183460469231731687303715884105728 to 170141183460469231731687303715884105727", true); v != nil {
		d.version = v.value
	}
	if name := r.text("name", true); name != nil {
		d.Name = *name
	}
	d.Description = r.text("description", false)
	if b := r.get("budget_usd", "a number", "a number", false); b != nil {
		value, _ := strconv.ParseFloat(b.value, 64)
		d.BudgetUSD = &value
	}
	d.top = r.location
	for i, v := range r.list("nodes") {
		node, loc := readNode(v, i, &d.p)
		d.Nodes = append(d.Nodes, node)
		d.nodes = append(d.nodes, loc)
	}
	for i, v := range r.list("edges") {
		edge, loc := readEdge(v, i, &d.p)
		d.Edges = append(d.Edges, edge)
		d.edges = append(d.edges, loc)
	}
}

func nodeLocation(id string) location {
	return location{what: "node `" + id + "`", subject: Subject{Kind: "node", ID: &id}}
}

func readNode(v *raw, i int, p *Problems) (Node, location) {
	fallback := fmt.Sprintf("#%d", i+1)
	l := nodeLocation(fallback)
	l.what = "node " + fallback
	l.line = v.line
	l.incomplete = true
	r := mapping(v, l.what, l.subject, p)
	if r == nil {
		return Node{}, l
	}
	var n Node
	r.incomplete = true
	if id := r.text("id", true); id != nil {
		r.incomplete = false
		n.ID = *id
		loc := nodeLocation(n.ID)
		r.what = loc.what
		r.subject = loc.subject
	}
	if name := r.text("type", true); name != nil {
		t := NodeType(*name)
		if _, ok := specs[t]; !ok {
			r.fail("type", r.at("type"), "unknown type `"+*name+"`; expected one of start, end, agent, check, loop, gate, ask, parallel, commit, ship")
		} else {
			r.allow(append([]string{"id", "type"}, t.Fields()...), " for type `"+*name+"`")
			n.Kind = r.kind(t)
		}
	}
	return n, r.location
}

func (r *reader) kind(t NodeType) NodeKind {
	switch t {
	case TypeStart:
		return StartNode{}
	case TypeEnd:
		status := Success
		if s := r.text("status", false); s != nil {
			if *s == "failed" {
				status = Failed
			} else if *s != "success" {
				r.fail("status", r.at("status"), "`status` must be `success` or `failed`, found `"+*s+"`")
			}
		}
		return EndNode{status}
	case TypeAgent:
		a := AgentNode{Prompt: *r.template("prompt", true), Fresh: r.boolean("fresh", false), Verdicts: r.strings("verdicts")}
		if a.Verdicts != nil && len(a.Verdicts) == 0 {
			r.fail("verdicts", r.at("verdicts"), "`verdicts` must not be an empty list; leave it out for `done`/`failed` ports")
		}
		a.Runner = r.text("runner", false)
		a.Model = r.text("model", false)
		return a
	case TypeCheck:
		return CheckNode{r.template("command", false), r.text("repo", false), r.integer("timeout_seconds", MaxTimeoutSeconds, DefaultTimeoutSeconds, false)}
	case TypeLoop:
		return LoopNode{uint32(r.integer("max", MaxLoop, 1, true))}
	case TypeAsk:
		return AskNode{*r.template("question", true), r.strings("options")}
	case TypeGate:
		return GateNode{*r.template("message", true)}
	case TypeCommit:
		return CommitNode{*r.template("message", true)}
	case TypeShip:
		return ShipNode{r.template("title", false), r.boolean("draft", true)}
	case TypeParallel:
		var branches []Branch
		for i, v := range r.list("branches") {
			b, l := r.branch(i, v)
			branches = append(branches, b)
			r.branches = append(r.branches, l)
		}
		return ParallelNode{branches}
	}
	panic("unknown node type")
}

func (parent *reader) branch(i int, v *raw) (Branch, location) {
	r := mapping(v, fmt.Sprintf("%s: branch #%d", parent.what, i+1), parent.subject, parent.p)
	if r == nil {
		return Branch{}, location{reported: map[string]bool{"id": true}}
	}
	var b Branch
	if id := r.values["id"]; id != nil && id.kind == "a string" {
		r.what = parent.what + ": branch `" + id.value + "`"
	}
	r.allow(branchKeys, "")
	if id := r.text("id", true); id != nil {
		b.ID = *id
	}
	b.Prompt = *r.template("prompt", true)
	b.Repos = r.strings("repos")
	return b, r.location
}

func readEdge(v *raw, i int, p *Problems) (Edge, location) {
	l := location{incomplete: true, line: v.line, what: fmt.Sprintf("edge #%d", i+1), subject: Subject{Kind: "edge", Index: &i}}
	r := mapping(v, l.what, l.subject, p)
	if r == nil {
		return Edge{}, l
	}
	f, t := r.values["from"], r.values["to"]
	if f != nil && f.kind == "a string" && t != nil && t.kind == "a string" {
		r.what = "edge `" + f.value + " -> " + t.value + "`"
	}
	r.allow(edgeKeys, "")
	from, to := r.text("from", true), r.text("to", true)
	if from == nil || to == nil {
		return Edge{}, l
	}
	return Edge{From: *from, To: *to}, r.location
}
