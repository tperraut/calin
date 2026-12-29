package agents

import (
	"fmt"
	"io"
	"strings"

	"calin/internal/proto"
)

type TokenTotals struct {
	Input, Output         uint64
	CacheRead, CacheWrite *uint64
}

type StartParams struct {
	SessionID, AgentID, Prompt, Cwd   string
	AddDirs, Env                      []string
	PermissionMode                    proto.PermissionMode
	Model                             *string
	Effort                            *proto.Effort
	Resume                            *string
	ReportedTokens                    TokenTotals
	StartSeq                          uint64
	ToolEndpoint, SystemPrompt, Agent *string
	Advisor                           bool
}

func (p StartParams) Format(s fmt.State, _ rune) {
	if p.ToolEndpoint != nil {
		io.WriteString(s, "StartParams{ToolEndpoint: <redacted>}")
		return
	}
	io.WriteString(s, "StartParams{ToolEndpoint: nil}")
}

type AccessKind string

const (
	Files        AccessKind = "files"
	Other        AccessKind = "other"
	Orchestrator AccessKind = "orchestrator"
	Escalation   AccessKind = "escalation"
)

type ToolAccess struct {
	Kind  AccessKind
	Paths []string
	Write bool
}

type DirGrant struct {
	Dir   string
	Write bool
}

//sumtype:decl
type Output interface{ isOutput() }

type Event struct{ Body proto.EventBody }
type PermissionVoid string
type PermissionAsk struct {
	Request  proto.PermissionRequest
	Access   ToolAccess
	Subagent *string
}

type NativeSession struct {
	ID    string
	Model *string
}

type Limits []proto.LimitWindow
type LimitReached struct {
	Window   *string
	ResetsAt *int64
}

const (
	CommandRole         = "shell"
	defaultSubagentRole = "subagent"
)

type SubagentStart struct {
	Key               string
	Parent            *string
	Role, Description string
	ItemID            *string
}

type SubagentEvent struct {
	Key  string
	Body proto.EventBody
}

type SubagentEnded struct {
	Key string
	OK  bool
}

type InputTaken struct{}
type TurnEnded struct{}
type CompactionAvailable bool
type Exited struct{ Error *string }
type Retry string

const (
	Overloaded     Retry = "Overloaded"
	RetryOther     Retry = "Other"
	OverloadFailed Retry = "OverloadFailed"
	RetryFinished  Retry = "Finished"
)

func (Event) isOutput()               {}
func (PermissionVoid) isOutput()      {}
func (PermissionAsk) isOutput()       {}
func (NativeSession) isOutput()       {}
func (Limits) isOutput()              {}
func (LimitReached) isOutput()        {}
func (SubagentStart) isOutput()       {}
func (SubagentEvent) isOutput()       {}
func (SubagentEnded) isOutput()       {}
func (InputTaken) isOutput()          {}
func (TurnEnded) isOutput()           {}
func (CompactionAvailable) isOutput() {}
func (Exited) isOutput()              {}
func (Retry) isOutput()               {}

//sumtype:decl
type Input interface{ isInput() }
type UserMessage string
type Compact struct{}
type Decision struct {
	RequestID string
	Decision  proto.PermissionDecision
	Message   *string
	Grants    []DirGrant
}

type Interrupt struct{}
type Stop struct{}

func (UserMessage) isInput() {}
func (Compact) isInput()     {}
func (Decision) isInput()    {}
func (Interrupt) isInput()   {}
func (Stop) isInput()        {}

type protocol interface {
	open(string) []obj
	line(string) reply
	userMessage(string) []obj
	canCompact() bool
	compact() obj
	decide(Decision) obj
	interrupt() []obj
	finish() []Output
	redact(string) string
}

type reply struct {
	outputs []Output
	writes  []obj
	fatal   *string
}

func CutStatus(content proto.ItemContent) proto.ItemStatus {
	if _, ok := content.(*proto.ContentTool); ok {
		return proto.ItemStatusFailed
	}
	return proto.ItemStatusCompleted
}

func observed() Event { return Event{&proto.EventCompaction{Action: proto.CompactionActionObserved}} }

func failed(msg string) Event { return Event{&proto.EventError{Message: msg}} }

func started(id string, content proto.ItemContent) Event {
	return Event{&proto.EventItemStarted{Item: proto.Item{ID: id, Status: proto.ItemStatusRunning, Content: content}}}
}

func completed(id string, status proto.ItemStatus, content proto.ItemContent) Event {
	return Event{&proto.EventItemCompleted{Item: proto.Item{ID: id, Status: status, Content: content}}}
}

func delta(id string, d proto.ItemDelta) Event {
	return Event{&proto.EventItemDelta{ItemID: id, Delta: d}}
}

func oneLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return clip(line, 200)
}

func eventOf(owner *string, e Event) Output {
	if owner == nil {
		return e
	}
	return SubagentEvent{Key: *owner, Body: e.Body}
}
