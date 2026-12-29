package workflow

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

const MaxSteps = 1000

type NodeResult struct {
	Node         string            `json:"node"`
	Port         string            `json:"port"`
	Outputs      map[string]string `json:"outputs"`
	CheckPreview *string           `json:"check_preview,omitzero"`
}

func NewResult(node, port string) NodeResult {
	return NodeResult{Node: node, Port: port, Outputs: map[string]string{}}
}

func (r NodeResult) With(output, value string) NodeResult {
	r.Outputs = maps.Clone(r.Outputs)
	if r.Outputs == nil {
		r.Outputs = map[string]string{}
	}
	r.Outputs[output] = value
	return r
}

type NodeRun struct {
	Runs      uint32  `json:"runs"`
	LastPort  *string `json:"last_port"`
	Finished  bool    `json:"finished"`
	Iteration uint32  `json:"iteration"`
}

type TakenEdge struct {
	Index int `json:"edge"`
	Edge
}

type RunState struct {
	Workflow      Workflow           `json:"workflow"`
	Context       Context            `json:"context"`
	Steps         uint32             `json:"steps"`
	Active        *string            `json:"active"`
	Finish        *Finish            `json:"finish"`
	Nodes         map[string]NodeRun `json:"nodes"`
	Outputs       Outputs            `json:"outputs"`
	CheckPreviews map[string]string  `json:"check_previews,omitempty"`
	Taken         []TakenEdge        `json:"taken"`
}

func Start(w Workflow, c Context) (RunState, Action) {
	s := RunState{Workflow: w, Context: c, Nodes: map[string]NodeRun{}, Outputs: Outputs{}}
	var a Action
	if n := w.StartNode(); n == nil {
		a = s.finish(Failed, FinishReason{Kind: "internal", Message: "the workflow has no start node"})
	} else {
		a = s.run(n.ID, "")
	}
	return s, a
}

func Advance(s RunState, r NodeResult) (RunState, Action, error) {
	if err := s.check(r); err != nil {
		return s, nil, err
	}
	s.Nodes = maps.Clone(s.Nodes)
	s.Taken = slices.Clone(s.Taken)
	s.Outputs = maps.Clone(s.Outputs)
	s.Outputs[r.Node] = maps.Clone(r.Outputs)
	s.CheckPreviews = maps.Clone(s.CheckPreviews)
	delete(s.CheckPreviews, r.Node)
	if r.CheckPreview != nil {
		if s.CheckPreviews == nil {
			s.CheckPreviews = map[string]string{}
		}
		s.CheckPreviews[r.Node] = *r.CheckPreview
	}
	s.Active = nil
	a := s.run(r.Node, r.Port)
	return s, a, nil
}

type EngineError struct {
	Kind    string
	Message string
}

func (e EngineError) Error() string { return e.Message }
func (s RunState) check(r NodeResult) error {
	if s.Finish != nil {
		return EngineError{"finished", "the run has finished; no node is waiting for a result"}
	}
	n := s.Workflow.Node(r.Node)
	if n == nil || s.Active == nil || *s.Active != r.Node {
		msg := "node `" + r.Node + "` is not active"
		if s.Active != nil {
			msg += "; the active node is `" + *s.Active + "`"
		}
		return EngineError{"not_active", msg}
	}
	if !n.HasPort(r.Port) {
		return EngineError{"unknown_port", fmt.Sprintf("node `%s` has no port `%s`; its ports are %s", r.Node, r.Port, strings.Join(n.PortNames(), ", "))}
	}
	outputs := n.Outputs()
	for _, key := range slices.Sorted(maps.Keys(r.Outputs)) {
		if !slices.Contains(outputs, key) {
			return EngineError{"unknown_output", fmt.Sprintf("node `%s` has no output `%s`; its outputs are %s", r.Node, key, cmp.Or(strings.Join(outputs, ", "), "none"))}
		}
	}
	return nil
}

func (s *RunState) finish(status EndStatus, r FinishReason) Action {
	s.Active = nil
	s.Finish = &Finish{status, r}
	return *s.Finish
}

func (s *RunState) run(id, port string) Action {
	for {
		if port != "" {
			run := s.Nodes[id]
			run.Finished = true
			run.LastPort = new(port)
			s.Nodes[id] = run
			index, edge := s.Workflow.EdgeFrom(id, port)
			if edge == nil {
				status := Success
				if IsFailurePort(port) {
					status = Failed
				}
				return s.finish(status, FinishReason{Kind: "unwired_port", Node: id, Port: port})
			}
			s.Taken = append(s.Taken, TakenEdge{index, *edge})
			id = edge.To
		}
		if s.Steps >= MaxSteps {
			return s.finish(Failed, FinishReason{Kind: "step_limit", Limit: MaxSteps})
		}
		n := s.Workflow.Node(id)
		if n == nil {
			return s.finish(Failed, FinishReason{Kind: "internal", Message: "an edge leads to unknown node `" + id + "`"})
		}
		s.Steps++
		run := s.Nodes[id]
		run.Runs++
		switch k := n.Kind.(type) {
		case StartNode:
			port = "next"
		case EndNode:
			run.Finished = true
			run.LastPort = nil
			s.Nodes[id] = run
			return s.finish(k.Status, FinishReason{Kind: "end_node", Node: id})
		case LoopNode:
			port = "exhausted"
			if run.Iteration < k.Max {
				run.Iteration++
				port = "repeat"
			}
			s.Outputs[id] = map[string]string{"iteration": strconv.Itoa(int(run.Iteration)), "max": strconv.Itoa(int(k.Max))}
		case AgentNode, CheckNode, AskNode, GateNode, CommitNode, ShipNode, ParallelNode:
			s.Nodes[id] = run
			s.Active = new(id)
			return s.PendingAction()
		}
		s.Nodes[id] = run
	}
}

type RunSnapshot struct {
	Nodes      []NodeSnapshot `json:"nodes"`
	TakenEdges []TakenEdge    `json:"taken_edges"`
	Finish     *Finish        `json:"finish"`
	Steps      uint32         `json:"steps"`
}

type NodeSnapshot struct {
	ID        string    `json:"id"`
	State     NodeState `json:"state"`
	Runs      uint32    `json:"runs"`
	Iteration *uint32   `json:"iteration"`
}

type NodeState struct {
	State string  `json:"state"`
	Port  *string `json:"port"`
}

func (s RunState) Snapshot() RunSnapshot {
	snap := RunSnapshot{TakenEdges: slices.Clone(s.Taken), Finish: s.Finish, Steps: s.Steps}
	for _, n := range s.Workflow.Nodes {
		run := s.Nodes[n.ID]
		state := NodeState{State: "idle"}
		if s.Active != nil && *s.Active == n.ID {
			state.State = "active"
		} else if run.Finished {
			state = NodeState{"finished", run.LastPort}
		}
		item := NodeSnapshot{ID: n.ID, State: state, Runs: run.Runs}
		if n.Type() == TypeLoop {
			item.Iteration = new(run.Iteration)
		}
		snap.Nodes = append(snap.Nodes, item)
	}
	return snap
}
