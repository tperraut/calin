package workflow

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
)

//sumtype:decl
type Action interface {
	NodeID() string
	actionName() string
}

type RunAgent struct {
	Node     string   `json:"node"`
	Prompt   string   `json:"prompt"`
	Fresh    bool     `json:"fresh"`
	Verdicts []string `json:"verdicts"`
	Runner   *string  `json:"runner"`
	Model    *string  `json:"model"`
}

type RunCheck struct {
	Node           string       `json:"node"`
	Check          CheckCommand `json:"check"`
	TimeoutSeconds uint64       `json:"timeout_seconds"`
}

type CheckCommand struct {
	Kind    string  `json:"kind"`
	Command *string `json:"command,omitzero"`
	Repo    *string `json:"repo"`
}

type AskGate struct {
	Node    string `json:"node"`
	Message string `json:"message"`
}

type AskQuestion struct {
	Node     string   `json:"node"`
	Question string   `json:"question"`
	Options  []string `json:"options"`
}

type StartParallel struct {
	Node     string           `json:"node"`
	Branches []ParallelBranch `json:"branches"`
}

type ParallelBranch struct {
	ID     string   `json:"id"`
	Prompt string   `json:"prompt"`
	Repos  []string `json:"repos"`
}

type Commit struct {
	Node    string `json:"node"`
	Message string `json:"message"`
}

type Ship struct {
	Node  string  `json:"node"`
	Title *string `json:"title"`
	Draft bool    `json:"draft"`
}

type Finish struct {
	Status EndStatus    `json:"status"`
	Reason FinishReason `json:"reason"`
}

type FinishReason struct {
	Kind    string `json:"kind"`
	Node    string `json:"node,omitempty"`
	Port    string `json:"port,omitempty"`
	Limit   uint32 `json:"limit,omitzero"`
	Message string `json:"message,omitempty"`
}

func (r FinishReason) String() string {
	switch r.Kind {
	case "end_node":
		return fmt.Sprintf("reached end node `%s`", r.Node)
	case "unwired_port":
		return fmt.Sprintf("node `%s` left through `%s`, which has no outgoing edge", r.Node, r.Port)
	case "step_limit":
		return fmt.Sprintf("stopped after %d node activations, the most one run may take", r.Limit)
	}
	return "internal error: " + r.Message
}

func (a RunAgent) NodeID() string        { return a.Node }
func (RunAgent) actionName() string      { return "run_agent" }
func (a RunCheck) NodeID() string        { return a.Node }
func (RunCheck) actionName() string      { return "run_check" }
func (a AskGate) NodeID() string         { return a.Node }
func (AskGate) actionName() string       { return "ask_gate" }
func (a AskQuestion) NodeID() string     { return a.Node }
func (AskQuestion) actionName() string   { return "ask_question" }
func (a StartParallel) NodeID() string   { return a.Node }
func (StartParallel) actionName() string { return "start_parallel" }
func (a Commit) NodeID() string          { return a.Node }
func (Commit) actionName() string        { return "commit" }
func (a Ship) NodeID() string            { return a.Node }
func (Ship) actionName() string          { return "ship" }
func (a Finish) NodeID() string          { return "" }
func (Finish) actionName() string        { return "finish" }

type actionJSON struct {
	Action string         `json:"action"`
	Fields jsontext.Value `json:",embed"`
}

func MarshalAction(a Action) ([]byte, error) {
	fields, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	return json.Marshal(actionJSON{a.actionName(), fields})
}

func UnmarshalAction(b []byte) (Action, error) {
	var header actionJSON
	if err := json.Unmarshal(b, &header); err != nil {
		return nil, err
	}
	switch header.Action {
	case (RunAgent{}).actionName():
		return decodeAction[RunAgent](header.Fields)
	case (RunCheck{}).actionName():
		return decodeAction[RunCheck](header.Fields)
	case (AskGate{}).actionName():
		return decodeAction[AskGate](header.Fields)
	case (AskQuestion{}).actionName():
		return decodeAction[AskQuestion](header.Fields)
	case (StartParallel{}).actionName():
		return decodeAction[StartParallel](header.Fields)
	case (Commit{}).actionName():
		return decodeAction[Commit](header.Fields)
	case (Ship{}).actionName():
		return decodeAction[Ship](header.Fields)
	case (Finish{}).actionName():
		return decodeAction[Finish](header.Fields)
	}
	return nil, fmt.Errorf("unknown action %q", header.Action)
}

func decodeAction[T Action](data []byte) (Action, error) {
	var a T
	if err := json.Unmarshal(data, &a); err != nil {
		return nil, err
	}
	return a, nil
}

func (s RunState) PendingAction() Action {
	if s.Finish != nil {
		return *s.Finish
	}
	if s.Active == nil {
		return nil
	}
	n := s.Workflow.Node(*s.Active)
	if n == nil {
		return nil
	}
	render := func(t Template) string { return t.Render(s.Context, s.Outputs) }
	id := n.ID
	switch k := n.Kind.(type) {
	case AgentNode:
		var previews map[string]string
		if !k.Fresh {
			previews = s.CheckPreviews
		}
		prompt := k.Prompt.render(s.Context, s.Outputs, previews)
		if len(k.Verdicts) > 0 {
			prompt += "\n\n" + VerdictInstruction(k.Verdicts)
		}
		return RunAgent{id, prompt, k.Fresh, slices.Clone(k.Verdicts), k.Runner, k.Model}
	case CheckNode:
		cmd := CheckCommand{Kind: "repo_defaults"}
		if k.Command != nil {
			cmd = CheckCommand{"command", new(render(*k.Command)), k.Repo}
		}
		return RunCheck{id, cmd, k.TimeoutSeconds}
	case GateNode:
		return AskGate{id, render(k.Message)}
	case AskNode:
		return AskQuestion{id, render(k.Question), slices.Clone(k.Options)}
	case ParallelNode:
		var branches []ParallelBranch
		for _, b := range k.Branches {
			branches = append(branches, ParallelBranch{b.ID, render(b.Prompt), slices.Clone(b.Repos)})
		}
		return StartParallel{id, branches}
	case CommitNode:
		return Commit{id, render(k.Message)}
	case ShipNode:
		var title *string
		if k.Title != nil {
			title = new(render(*k.Title))
		}
		return Ship{id, title, k.Draft}
	case StartNode, EndNode, LoopNode:
	}
	return nil
}
