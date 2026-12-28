package workflow

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

type rng uint64

func (r *rng) below(n int) int {
	*r ^= *r >> 12
	*r ^= *r << 25
	*r ^= *r >> 27
	return int(uint64(*r) * 0x2545F4914F6CDD1D % uint64(n))
}

func (r *rng) chance(percent int) bool { return r.below(100) < percent }
func (r *rng) template(types []NodeType) string {
	s := "Do {{ task }} on {{session.branch}}"
	for range r.below(3) {
		i := r.below(len(types))
		outputs := types[i].Outputs()
		j := r.below(max(1, len(outputs)))
		if len(outputs) > 0 {
			s += fmt.Sprintf(" [{{nodes.n%d.%s}}]", i, outputs[j])
		}
	}
	return s
}

func (r *rng) fields(t NodeType, types []NodeType) (string, []string) {
	tpl := func() string { return fmt.Sprintf("%q", r.template(types)) }
	switch t {
	case TypeEnd:
		if r.chance(30) {
			return ", status: failed", nil
		}
		return ", status: success", nil
	case TypeAgent:
		var ports []string
		extra := ""
		if r.chance(40) {
			verdicts := []string{"approve", "changes", "reject"}[:1+r.below(3)]
			extra = ", verdicts: [" + strings.Join(verdicts, ", ") + "]"
			ports = append(verdicts, "failed")
		}
		if r.chance(30) {
			extra += ", fresh: true, runner: mock, model: m"
		}
		return ", prompt: " + tpl() + extra, ports
	case TypeCheck:
		if r.chance(50) {
			return fmt.Sprintf(", command: %s, repo: api, timeout_seconds: %d", tpl(), 1+r.below(100)), nil
		}
	case TypeLoop:
		return fmt.Sprintf(", max: %d", 1+r.below(20)), nil
	case TypeGate, TypeCommit:
		return ", message: " + tpl(), nil
	case TypeAsk:
		return ", question: " + tpl() + ", options: [a,b]", nil
	case TypeParallel:
		branches := make([]string, 2+r.below(3))
		for i := range branches {
			branches[i] = fmt.Sprintf("{id: b%d, prompt: %s}", i, tpl())
		}
		return ", branches: [" + strings.Join(branches, ", ") + "]", nil
	case TypeShip:
		return fmt.Sprintf(", title: %s, draft: %t", tpl(), r.chance(50)), nil
	case TypeStart:
		panic("second start")
	}
	return "", nil
}

func (r *rng) generate() string {
	middle := []NodeType{TypeAgent, TypeCheck, TypeLoop, TypeGate, TypeAsk, TypeParallel, TypeCommit, TypeShip}
	types := []NodeType{TypeStart}
	type outlet struct {
		i    int
		port string
	}
	free := []outlet{{0, "next"}}
	var nodes, edges strings.Builder
	nodes.WriteString("version: 1\nname: Generated\nnodes:\n - {id: n0, type: start}\n")
	edges.WriteString("edges:\n")
	connect := func(from outlet, to int) { fmt.Fprintf(&edges, " - {from: n%d.%s, to: n%d}\n", from.i, from.port, to) }
	last := 2 + r.below(12)
	for i := 1; i <= last; i++ {
		typ := TypeEnd
		if i != last && !(len(free) >= 2 && r.chance(10)) {
			typ = middle[r.below(len(middle))]
		}
		fields, ports := r.fields(typ, types)
		fmt.Fprintf(&nodes, " - {id: n%d, type: %s%s}\n", i, typ, fields)
		j := r.below(len(free))
		connect(free[j], i)
		free[j] = free[len(free)-1]
		free = free[:len(free)-1]
		if ports == nil {
			ports = typ.DefaultPorts()
		}
		for _, port := range ports {
			free = append(free, outlet{i, port})
		}
		types = append(types, typ)
	}
	for _, from := range free {
		if !r.chance(60) {
			continue
		}
		if from.port == "repeat" {
			connect(from, 1+r.below(last))
		} else if from.i < last {
			connect(from, from.i+1+r.below(last-from.i))
		}
	}
	return nodes.String() + edges.String()
}

func TestRandomWorkflows(t *testing.T) {
	r := rng(0x9E3779B97F4A7C15)
	counts := map[EndStatus]int{}
	for range 400 {
		w := valid(t, r.generate())
		for range 3 {
			s, a := Start(w, Context{})
			for i := 0; a.NodeID() != ""; i++ {
				if i >= MaxSteps {
					t.Fatal("did not finish")
				}
				n := w.Node(a.NodeID())
				if r.chance(10) {
					before := encoded(t, s)
					_, _, err := Advance(s, NewResult(n.ID, "no-such-port"))
					var e EngineError
					if !errors.As(err, &e) || e.Kind != "unknown_port" || before != encoded(t, s) {
						t.Fatal(err)
					}
				}
				ports := n.PortNames()
				result := NewResult(n.ID, ports[r.below(len(ports))])
				for _, key := range n.Outputs() {
					if r.chance(50) {
						result = result.With(key, fmt.Sprintf("{{task}} %d", r.below(1000)))
					}
				}
				a = step(t, &s, result)
			}
			snap := s.Snapshot()
			if *s.Finish != a.(Finish) || s.Active != nil || len(snap.Nodes) != len(w.Nodes) || len(snap.TakenEdges) != len(s.Taken) {
				t.Fatal(s)
			}
			counts[s.Finish.Status]++
		}
	}
	if counts[Success] <= 50 || counts[Failed] <= 50 {
		t.Fatal(counts)
	}
}
