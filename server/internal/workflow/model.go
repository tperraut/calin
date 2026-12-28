package workflow

import (
	"fmt"
	"iter"
	"slices"
	"strings"
)

const (
	FormatVersion         = 1
	MaxIDLen              = 40
	MaxLoop               = 20
	MaxTimeoutSeconds     = 86400
	DefaultTimeoutSeconds = 600
	MinBranches           = 2
	MaxBranches           = 4
)

type Workflow struct {
	ID          string   `json:"id"`
	Version     uint32   `json:"version"`
	Name        string   `json:"name"`
	Description *string  `json:"description,omitzero"`
	BudgetUSD   *float64 `json:"budget_usd,omitzero"`
	Nodes       []Node   `json:"nodes"`
	Edges       []Edge   `json:"edges"`
}

type Node struct {
	ID   string
	Kind NodeKind
}

type Edge struct {
	From string `json:"from"`
	Port string `json:"port"`
	To   string `json:"to"`
}

type EndStatus string

const (
	Success EndStatus = "success"
	Failed  EndStatus = "failed"
)

type NodeType string

const (
	TypeStart    NodeType = "start"
	TypeEnd      NodeType = "end"
	TypeAgent    NodeType = "agent"
	TypeCheck    NodeType = "check"
	TypeLoop     NodeType = "loop"
	TypeGate     NodeType = "gate"
	TypeAsk      NodeType = "ask"
	TypeParallel NodeType = "parallel"
	TypeCommit   NodeType = "commit"
	TypeShip     NodeType = "ship"
)

//sumtype:decl
type NodeKind interface{ nodeType() NodeType }
type StartNode struct{}
type EndNode struct {
	Status EndStatus `json:"status"`
}

type AgentNode struct {
	Prompt   Template `json:"prompt"`
	Fresh    bool     `json:"fresh"`
	Verdicts []string `json:"verdicts,omitempty"`
	Runner   *string  `json:"runner,omitzero"`
	Model    *string  `json:"model,omitzero"`
}

type CheckNode struct {
	Command        *Template `json:"command,omitzero"`
	Repo           *string   `json:"repo,omitzero"`
	TimeoutSeconds uint64    `json:"timeout_seconds"`
}

type LoopNode struct {
	Max uint32 `json:"max"`
}

type GateNode struct {
	Message Template `json:"message"`
}

type AskNode struct {
	Question Template `json:"question"`
	Options  []string `json:"options,omitzero"`
}

type ParallelNode struct {
	Branches []Branch `json:"branches"`
}

type Branch struct {
	ID     string   `json:"id"`
	Prompt Template `json:"prompt"`
	Repos  []string `json:"repos,omitzero"`
}

type CommitNode struct {
	Message Template `json:"message"`
}

type ShipNode struct {
	Title *Template `json:"title,omitzero"`
	Draft bool      `json:"draft"`
}

func (StartNode) nodeType() NodeType    { return TypeStart }
func (EndNode) nodeType() NodeType      { return TypeEnd }
func (AgentNode) nodeType() NodeType    { return TypeAgent }
func (CheckNode) nodeType() NodeType    { return TypeCheck }
func (LoopNode) nodeType() NodeType     { return TypeLoop }
func (GateNode) nodeType() NodeType     { return TypeGate }
func (AskNode) nodeType() NodeType      { return TypeAsk }
func (ParallelNode) nodeType() NodeType { return TypeParallel }
func (CommitNode) nodeType() NodeType   { return TypeCommit }
func (ShipNode) nodeType() NodeType     { return TypeShip }

type nodeSpec struct{ fields, ports, outputs []string }

var specs = map[NodeType]nodeSpec{
	TypeStart:    {ports: []string{"next"}},
	TypeEnd:      {fields: []string{"status"}},
	TypeAgent:    {[]string{"prompt", "fresh", "verdicts", "runner", "model"}, []string{"done", "failed"}, []string{"summary", "verdict"}},
	TypeCheck:    {[]string{"command", "repo", "timeout_seconds"}, []string{"pass", "fail"}, []string{"output", "exit_code"}},
	TypeLoop:     {[]string{"max"}, []string{"repeat", "exhausted"}, []string{"iteration", "max"}},
	TypeGate:     {[]string{"message"}, []string{"approve", "reject"}, []string{"comment"}},
	TypeAsk:      {[]string{"question", "options"}, []string{"answered"}, []string{"answer"}},
	TypeParallel: {[]string{"branches"}, []string{"done", "failed"}, []string{"summary"}},
	TypeCommit:   {[]string{"message"}, []string{"done", "nothing", "failed"}, nil},
	TypeShip:     {[]string{"title", "draft"}, []string{"done", "failed"}, []string{"urls"}},
}

func (t NodeType) Fields() []string       { return slices.Clone(specs[t].fields) }
func (t NodeType) Outputs() []string      { return slices.Clone(specs[t].outputs) }
func (t NodeType) DefaultPorts() []string { return slices.Clone(specs[t].ports) }
func (n Node) Type() NodeType {
	if n.Kind == nil {
		return ""
	}
	return n.Kind.nodeType()
}

func (n Node) Outputs() []string { return n.Type().Outputs() }
func (n Node) PortNames() []string {
	if a, ok := n.Kind.(AgentNode); ok && len(a.Verdicts) > 0 {
		return append(slices.Clone(a.Verdicts), FailedPort)
	}
	return n.Type().DefaultPorts()
}

func IsFailurePort(s string) bool {
	return s == "failed" || s == "fail" || s == "exhausted" || s == "reject"
}

func (n Node) HasPort(port string) bool { return slices.Contains(n.PortNames(), port) }

type Port struct {
	Name    string `json:"name"`
	Failure bool   `json:"failure"`
}

func (n Node) Ports() []Port {
	var out []Port
	for _, p := range n.PortNames() {
		out = append(out, Port{p, IsFailurePort(p)})
	}
	return out
}

func (n Node) Templates() iter.Seq2[string, Template] {
	return func(yield func(string, Template) bool) {
		switch k := n.Kind.(type) {
		case AgentNode:
			yield("prompt", k.Prompt)
		case CheckNode:
			if k.Command != nil {
				yield("command", *k.Command)
			}
		case GateNode:
			yield("message", k.Message)
		case CommitNode:
			yield("message", k.Message)
		case AskNode:
			yield("question", k.Question)
		case ShipNode:
			if k.Title != nil {
				yield("title", *k.Title)
			}
		case ParallelNode:
			for _, b := range k.Branches {
				if !yield("branches["+b.ID+"].prompt", b.Prompt) {
					return
				}
			}
		case StartNode, EndNode, LoopNode:
		}
	}
}

func (n Node) Label() string {
	switch k := n.Kind.(type) {
	case StartNode:
		return "Start"
	case EndNode:
		return "End: " + string(k.Status)
	case LoopNode:
		return fmt.Sprintf("Up to %d times", k.Max)
	case ParallelNode:
		return fmt.Sprintf("%d branches", len(k.Branches))
	case CheckNode:
		if k.Command == nil {
			return "Repository checks"
		}
	case ShipNode:
		if k.Title == nil {
			return "Open pull requests"
		}
	case AgentNode, GateNode, AskNode, CommitNode:
	}
	for _, t := range n.Templates() {
		for line := range strings.Lines(t.source) {
			r := []rune(strings.TrimSpace(line))
			if len(r) > 60 {
				return string(r[:59]) + "…"
			}
			if len(r) > 0 {
				return string(r)
			}
		}
	}
	return ""
}

type Graph struct {
	Nodes []GraphNode `json:"nodes"`
	Edges []Edge      `json:"edges"`
}

type GraphNode struct {
	ID    string   `json:"id"`
	Type  NodeType `json:"type"`
	Label string   `json:"label"`
	Ports []Port   `json:"ports"`
}

func (w Workflow) Graph() Graph {
	g := Graph{Edges: slices.Clone(w.Edges)}
	for _, n := range w.Nodes {
		g.Nodes = append(g.Nodes, GraphNode{n.ID, n.Type(), n.Label(), n.Ports()})
	}
	return g
}

func (w Workflow) Node(id string) *Node {
	for i, n := range w.Nodes {
		if n.ID == id {
			return &w.Nodes[i]
		}
	}
	return nil
}

func (w Workflow) StartNode() *Node {
	for i, n := range w.Nodes {
		if n.Type() == TypeStart {
			return &w.Nodes[i]
		}
	}
	return nil
}

func (w Workflow) EdgeFrom(id, port string) (int, *Edge) {
	for i, e := range w.Edges {
		if e.From == id && e.Port == port {
			return i, &w.Edges[i]
		}
	}
	return -1, nil
}

func Quick() Workflow {
	prompt, _ := ParseTemplate("{{task}}")
	return Workflow{ID: "quick", Version: FormatVersion, Name: "Quick", Description: new("One agent turn on the task."),
		Nodes: []Node{{"start", StartNode{}}, {"agent", AgentNode{Prompt: prompt}}, {"end", EndNode{Success}}},
		Edges: []Edge{{"start", "next", "agent"}, {"agent", "done", "end"}}}
}
