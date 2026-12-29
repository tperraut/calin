package workflow

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

func (d *draft) validate() {
	if d.version != "" && d.version != "1" {
		d.p.add(d.top.at("version"), document, "`version` must be 1, found %s", d.version)
	}
	if !d.top.reported["name"] && strings.TrimSpace(d.Name) == "" {
		d.p.add(d.top.at("name"), document, "`name` must not be empty")
	}
	if b := d.BudgetUSD; b != nil && (*b <= 0 || math.IsNaN(*b) || math.IsInf(*b, 0)) {
		d.p.add(d.top.at("budget_usd"), document, "`budget_usd` must be a positive number, found %s", strconv.FormatFloat(*b, 'f', -1, 64))
	}
	ids := map[string]int{}
	for i, n := range d.Nodes {
		l := d.nodes[i]
		if !l.hasID() {
			continue
		}
		if !IsValidID(n.ID) {
			d.p.add(l.at("id"), l.subject, "%s: id "+idRule, l.what)
		}
		if first, ok := ids[n.ID]; ok {
			at := ""
			if line := d.nodes[first].line; line > 0 {
				at = fmt.Sprintf(" (line %d)", line)
			}
			d.p.add(l.at("id"), l.subject, "%s: id is already used by an earlier node%s", l.what, at)
		} else {
			ids[n.ID] = i
		}
	}
	for i, n := range d.Nodes {
		if n.Kind == nil {
			continue
		}
		l := d.nodes[i]
		l.fields(n, &d.p)
		d.templates(l, n, ids)
	}
	d.graph(ids)
}

func (l location) hasID() bool { return !l.incomplete }
func (l location) fields(n Node, p *Problems) {
	blank := func(key string, value *string) {
		if value != nil && !l.reported[key] && strings.TrimSpace(*value) == "" {
			p.add(l.at(key), l.subject, "%s: `%s` must not be empty", l.what, key)
		}
	}
	checkRange := func(key string, v, max uint64) {
		if !l.reported[key] && (v == 0 || v > max) {
			p.add(l.at(key), l.subject, "%s: `%s` must be from 1 to %d, found %d", l.what, key, max, v)
		}
	}
	if n.Type() != TypeParallel {
		for key, t := range n.Templates() {
			blank(key, &t.source)
		}
	}
	switch k := n.Kind.(type) {
	case AgentNode:
		seen := map[string]bool{}
		for _, v := range k.Verdicts {
			if !word.MatchString(v) {
				p.add(l.at("verdicts"), l.subject, "%s: verdict `%s` must match `[a-z][a-z0-9-]*`", l.what, v)
			} else if v == FailedPort {
				p.add(l.at("verdicts"), l.subject, "%s: verdict `failed` collides with the node's `failed` port", l.what)
			}
			if seen[v] {
				p.add(l.at("verdicts"), l.subject, "%s: verdict `%s` is listed twice", l.what, v)
			}
			seen[v] = true
		}
		blank("runner", k.Runner)
		blank("model", k.Model)
	case CheckNode:
		blank("repo", k.Repo)
		if k.Repo != nil && k.Command == nil && !l.reported["command"] {
			p.add(l.at("repo"), l.subject, "%s: `repo` applies only with `command`", l.what)
		}
		checkRange("timeout_seconds", k.TimeoutSeconds, MaxTimeoutSeconds)
	case LoopNode:
		checkRange("max", uint64(k.Max), MaxLoop)
	case AskNode:
		l.list(p, "options", "option", k.Options)
	case ParallelNode:
		l.parallel(p, k.Branches)
	case StartNode, EndNode, GateNode, CommitNode, ShipNode:
	}
}

func (l location) parallel(p *Problems, branches []Branch) {
	if !l.reported["branches"] && (len(branches) < MinBranches || len(branches) > MaxBranches) {
		p.add(l.at("branches"), l.subject, "%s: `branches` must have 2 to 4 entries, found %d", l.what, len(branches))
	}
	seen := map[string]bool{}
	for j, b := range branches {
		loc := l.branches[j]
		if loc.reported["id"] {
			continue
		}
		if !IsValidID(b.ID) {
			p.add(loc.line, l.subject, "%s: branch id `%s` "+idRule, l.what, b.ID)
		}
		if seen[b.ID] {
			p.add(loc.line, l.subject, "%s: branch id `%s` is used twice", l.what, b.ID)
		}
		seen[b.ID] = true
		if !loc.reported["prompt"] && strings.TrimSpace(b.Prompt.source) == "" {
			p.add(loc.at("prompt"), l.subject, "%s: `prompt` must not be empty", loc.what)
		}
		loc.list(p, "repos", "repo", b.Repos)
	}
}

func (l location) list(p *Problems, key, what string, items []string) {
	if items == nil {
		return
	}
	if len(items) == 0 {
		p.add(l.at(key), l.subject, "%s: `%s` must not be an empty list", l.what, key)
	}
	seen := map[string]bool{}
	for _, s := range items {
		if strings.TrimSpace(s) == "" {
			p.add(l.at(key), l.subject, "%s: `%s` has an empty %s", l.what, key, what)
		} else if seen[s] {
			p.add(l.at(key), l.subject, "%s: %s `%s` is listed twice", l.what, what, s)
		}
		seen[s] = true
	}
}

func (d *draft) templates(l location, n Node, ids map[string]int) {
	for key, t := range n.Templates() {
		line := l.at(key)
		if parallel, ok := n.Kind.(ParallelNode); ok {
			for j, b := range parallel.Branches {
				if key == "branches["+b.ID+"].prompt" {
					line = l.branches[j].at("prompt")
					break
				}
			}
		}
		for id, output := range t.References() {
			prefix := fmt.Sprintf("%s: `%s` refers to `{{nodes.%s.%s}}`, but ", l.what, key, id, output)
			i, ok := ids[id]
			if !ok {
				d.p.add(line, l.subject, "%sthere is no node `%s`", prefix, id)
				continue
			}
			target := d.Nodes[i]
			outputs := target.Outputs()
			if target.Kind == nil || slices.Contains(outputs, output) {
				continue
			}
			has := "it has no outputs"
			if len(outputs) > 0 {
				has = "its outputs are " + strings.Join(outputs, ", ")
			}
			d.p.add(line, l.subject, "%s`%s` (type `%s`) has no output `%s`; %s", prefix, id, target.Type(), output, has)
		}
	}
}
