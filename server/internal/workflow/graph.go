package workflow

import (
	"fmt"
	"slices"
	"strings"
)

func (d *draft) graph(ids map[string]int) {
	all := make([][]int, len(d.Nodes))
	unbounded := make([][]int, len(d.Nodes))
	type outlet struct {
		from int
		port string
	}
	used := map[outlet]int{}
	for i, e := range d.Edges {
		l := d.edges[i]
		if l.incomplete {
			continue
		}
		id, port, explicit := strings.Cut(e.From, ".")
		from, known := ids[id]
		to, found := ids[e.To]
		if !known {
			d.p.add(l.line, l.subject, "%s: `from` names unknown node `%s`", l.what, id)
		}
		if !found {
			hint := ""
			if strings.Contains(e.To, ".") {
				hint = "; `to` is a node id, without a port"
			}
			d.p.add(l.line, l.subject, "%s: `to` names unknown node `%s`%s", l.what, e.To, hint)
		} else if d.Nodes[to].Type() == TypeStart {
			d.p.add(l.line, l.subject, "%s: no edge may lead into the `start` node `%s`", l.what, e.To)
		}
		if !known {
			continue
		}
		if found {
			all[from] = append(all[from], to)
		}
		node := d.Nodes[from]
		port, ok := l.port(&d.p, node, port, explicit)
		if !ok {
			continue
		}
		key := outlet{from, port}
		if first, claimed := used[key]; claimed {
			at := ""
			if line := d.edges[first].line; line > 0 {
				at = fmt.Sprintf(" on line %d", line)
			}
			d.p.add(l.line, l.subject, "%s: port `%s.%s` already has an outgoing edge%s; a port has at most one", l.what, id, port, at)
			continue
		}
		used[key] = i
		d.Edges[i] = Edge{id, port, e.To}
		if found && node.Kind != nil && !(node.Type() == TypeLoop && port == "repeat") {
			unbounded[from] = append(unbounded[from], to)
		}
	}
	d.reachability(all)
	cycles(unbounded, d.cycle)
}

func (l location) port(p *Problems, n Node, port string, explicit bool) (string, bool) {
	if n.Kind == nil {
		return port, explicit
	}
	names := n.PortNames()
	if explicit && slices.Contains(names, port) {
		return port, true
	}
	if !explicit && len(names) == 1 {
		return names[0], true
	}
	detail := "its ports are " + strings.Join(names, ", ")
	if len(names) == 0 {
		detail = "an `" + string(n.Type()) + "` node has no ports"
	}
	if explicit {
		p.add(l.line, l.subject, "%s: node `%s` has no port `%s`; %s", l.what, n.ID, port, detail)
	} else {
		p.add(l.line, l.subject, "%s: node `%s` has more than one port, so `from` must name one as `%s.<port>`; %s", l.what, n.ID, n.ID, detail)
	}
	return "", false
}

func (d *draft) reachability(adj [][]int) {
	start := -1
	end := false
	for i, n := range d.Nodes {
		if n.Type() == TypeEnd {
			end = true
		}
		if n.Type() != TypeStart {
			continue
		}
		if start < 0 {
			start = i
			continue
		}
		l := d.nodes[i]
		d.p.add(l.line, l.subject, "%s: a second `start` node; there must be exactly one (the first is %s)", l.what, d.nodes[start].what)
	}
	if start < 0 {
		d.p.add(d.top.lines["nodes"], document, "there is no `start` node; there must be exactly one")
	}
	if !end {
		d.p.add(d.top.lines["nodes"], document, "there is no `end` node; there must be at least one")
	}
	if start < 0 {
		return
	}
	seen := make([]bool, len(adj))
	seen[start] = true
	queue := []int{start}
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		for _, j := range adj[i] {
			if !seen[j] {
				seen[j] = true
				queue = append(queue, j)
			}
		}
	}
	for i, l := range d.nodes {
		if !seen[i] && l.hasID() {
			d.p.add(l.line, l.subject, "%s is not reachable from `start`", l.what)
		}
	}
}

func (d *draft) cycle(component []int) {
	slices.Sort(component)
	var names, loops []string
	for _, i := range component {
		name := "`" + d.Nodes[i].ID + "`"
		names = append(names, name)
		if d.Nodes[i].Type() == TypeLoop {
			loops = append(loops, name)
		}
	}
	detail := "it passes through no `loop` node"
	if len(loops) > 0 {
		detail = "it leaves loop " + strings.Join(loops, ", ") + " only through `exhausted`, which does not bound it"
	}
	l := d.nodes[component[0]]
	d.p.add(l.line, l.subject, "nodes %s form a cycle that is not bounded: %s; every cycle must go through a `loop` node's `repeat` port", strings.Join(names, ", "), detail)
}

func cycles(adj [][]int, report func([]int)) {
	index := make([]int, len(adj))
	low := make([]int, len(adj))
	open := make([]bool, len(adj))
	var stack []int
	next := 0
	var visit func(int)
	visit = func(v int) {
		next++
		index[v] = next
		low[v] = next
		open[v] = true
		start := len(stack)
		stack = append(stack, v)
		for _, w := range adj[v] {
			if index[w] == 0 {
				visit(w)
				low[v] = min(low[v], low[w])
			} else if open[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] != index[v] {
			return
		}
		component := stack[start:]
		for _, w := range component {
			open[w] = false
		}
		if len(component) > 1 || slices.Contains(adj[v], v) {
			report(component)
		}
		stack = stack[:start]
	}
	for v := range adj {
		if index[v] == 0 {
			visit(v)
		}
	}
}
