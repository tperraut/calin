package proto

import "encoding/json/jsontext"

// Workflows: the graph that decides what a session does after it starts.
// The file format and the engine's rules are in
// `docs/specs/2026-11-27-workflows.md`; these are the shapes a client sees.

// An output port of a workflow node.
type WorkflowPort struct {
	Name string `json:"name"`

	// True for ports that end the run as failed when nothing is wired to them.
	Failure bool `json:"failure"`
}

type WorkflowNodeInfo struct {
	ID string `json:"id"`

	// The node type as written in the file: `start`, `end`, `agent`, `check`,
	// `loop`, `gate`, `ask`, `parallel`, `commit` or `ship`.
	Kind string `json:"kind"`

	// One short line describing the node, for example the start of its prompt
	// or its command.
	Label string         `json:"label"`
	Ports []WorkflowPort `json:"ports"`
}

type WorkflowEdge struct {
	From string `json:"from"`
	Port string `json:"port"`
	To   string `json:"to"`
}

// A workflow as a picture: nodes and edges in file order.
type WorkflowGraph struct {
	Nodes []WorkflowNodeInfo `json:"nodes"`
	Edges []WorkflowEdge     `json:"edges"`
}

// A workflow that can be chosen for a session, or one that cannot and why.
type WorkflowInfo struct {
	// The file name without its extension, or `quick` for the built-in one.
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description *string  `json:"description"`
	Builtin     bool     `json:"builtin"`
	BudgetUSD   *float64 `json:"budget_usd"`

	// Absent when the file does not validate.
	Graph *WorkflowGraph `json:"graph"`

	// Why the file cannot be used: every problem found, one per line. Absent
	// for a valid workflow.
	Problem *string `json:"problem"`
}

type WorkflowStatus string

const (
	WorkflowStatusRunning WorkflowStatus = "running"
	WorkflowStatusSuccess WorkflowStatus = "success"
	WorkflowStatusFailed  WorkflowStatus = "failed"
)

type NodeRunState string

const (
	NodeRunStateIdle     NodeRunState = "idle"
	NodeRunStateActive   NodeRunState = "active"
	NodeRunStateFinished NodeRunState = "finished"
)

type NodePhase string

const (
	NodePhaseStarted  NodePhase = "started"
	NodePhaseFinished NodePhase = "finished"
)

// Where one node stands in a run.
type WorkflowNodeRun struct {
	ID    string       `json:"id"`
	State NodeRunState `json:"state"`

	// How many times the node has started.
	Runs uint32 `json:"runs"`

	// The port it last left through.
	LastPort *string `json:"last_port"`

	// One short line about its last result: a check's failing command, an
	// agent's verdict, the answer at a gate.
	Outcome *string `json:"outcome"`

	// For loop nodes: how many times it has been entered, and its limit.
	Iteration *uint32 `json:"iteration"`
	Max       *uint32 `json:"max"`
}

// A workflow run inside a session.
type WorkflowRun struct {
	WorkflowID string `json:"workflow_id"`
	Name       string `json:"name"`

	// The graph as it was when the run started.
	Graph WorkflowGraph `json:"graph"`

	// One entry per node of `graph`, in the same order.
	Nodes []WorkflowNodeRun `json:"nodes"`

	// The edges the run went through, in order. An edge appears once per traversal.
	Taken  []WorkflowEdge `json:"taken"`
	Status WorkflowStatus `json:"status"`

	// Why it failed, when it did: the port that ended it, the budget, a stop.
	Reason    *string  `json:"reason"`
	BudgetUSD *float64 `json:"budget_usd"`

	// What the session tree has cost so far.
	CostUSD float64 `json:"cost_usd"`
}

// Asks the engine about a workflow being edited (workspace spec, section 4):
// either its YAML or its draft, the file's structure as JSON.
type WorkflowCheckRequest struct {
	YAML  *string        `json:"yaml" ts:"optional"`
	Draft jsontext.Value `json:"draft" wire:"default" ts:"optional,type=unknown"`
}

// One thing the engine found wrong, pointing at what it is about.
type WorkflowProblem struct {
	// The node it is about, when it is about one.
	NodeID *string `json:"node_id"`

	// The edge it is about, by its position in `edges`, when it is about one.
	EdgeIndex *uint32 `json:"edge_index"`

	// 1-based line in the YAML, when known.
	Line    *uint32 `json:"line"`
	Message string  `json:"message"`
}

type WorkflowCheck struct {
	// The YAML: as sent, or rendered from the draft.
	YAML string `json:"yaml"`

	// The draft: as sent, or read from the YAML; absent when the YAML does
	// not parse as YAML at all.
	Draft jsontext.Value `json:"draft" wire:"default" ts:"type=unknown"`

	// Empty when the workflow is valid.
	Problems []WorkflowProblem `json:"problems"`

	// True when the YAML holds comments, which rewriting it from the draft
	// drops (workspace spec, section 4).
	HasComments bool `json:"has_comments" wire:"default"`
}

// A workflow file of the home repo, as written.
type WorkflowSource struct {
	ID string `json:"id"`

	// Relative to the home repo, for example `.calin/workflows/review.yaml`.
	Path string `json:"path"`
	YAML string `json:"yaml"`
}

type SaveWorkflowRequest struct {
	YAML string `json:"yaml"`

	// Also commit that file, and only it, in the home repo. Never pushed.
	Commit bool `json:"commit" wire:"default" ts:"optional"`
}

type SavedWorkflow struct {
	ID   string `json:"id"`
	Path string `json:"path"`

	// The file did not exist before.
	Created bool `json:"created"`

	// The commit made, when one was asked for and the file changed.
	Commit *string `json:"commit"`
}
