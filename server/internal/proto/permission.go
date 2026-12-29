package proto

import "encoding/json/jsontext"

// An agent's request to use a tool, waiting for a decision.
type PermissionRequest struct {
	// Unique within the session.
	ID       string   `json:"id"`
	ToolName string   `json:"tool_name"`
	ToolKind ToolKind `json:"tool_kind"`

	// One line describing the call, for example the command or the file path.
	Title string         `json:"title"`
	Input jsontext.Value `json:"input"`

	// The tool item this request belongs to, when the runner knows it.
	ItemID *string `json:"item_id"`

	// False when Calin answers the request itself (the session's policy, or no turn to ask in):
	// the next event for it is that answer, so a client draws no question. Absent in logs
	// written before it existed, and by a runner: it then asks the user.
	AsksUser *bool `json:"asks_user,omitzero"`
}

type PermissionDecision string

const (
	PermissionDecisionAllow PermissionDecision = "allow"
	PermissionDecisionDeny  PermissionDecision = "deny"

	// Allow, and allow every later request of the same tool (by its name)
	// in this session without asking. Calin answers those itself, by
	// policy, so each call is still recorded; the agent CLI is only ever
	// told `allow`, one request at a time.
	PermissionDecisionAllowSession PermissionDecision = "allow_session"
)

// Who answered a permission request.
type DecisionSource string

const (
	DecisionSourceUser DecisionSource = "user"

	// The session's permission mode answered without asking.
	DecisionSourcePolicy DecisionSource = "policy"

	// Nobody answered before the turn ended, the agent exited or the session
	// was interrupted or stopped. Always paired with `deny`.
	DecisionSourceExpired DecisionSource = "expired"
)

type ResolvePermissionRequest struct {
	Decision PermissionDecision `json:"decision"`

	// Shown to the agent with a denial, so it can adapt.
	Message *string `json:"message" ts:"optional"`
}

// Allows reports whether the call may go ahead.
func (d PermissionDecision) Allows() bool {
	return d == PermissionDecisionAllow || d == PermissionDecisionAllowSession
}
