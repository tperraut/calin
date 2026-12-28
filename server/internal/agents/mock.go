package agents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"calin/internal/proto"
	"calin/internal/text"
)

const (
	MockID    = "mock"
	mockModel = "mock-1"
	notes     = "calin-mock-notes.md"
	busyFor   = 600 * time.Second
)

type MockRunner struct{ Delay, LimitReset *time.Duration }

func (MockRunner) ID() string { return MockID }

func (MockRunner) Model() *string { return new(mockModel) }

func (MockRunner) TakesInputMidTurn() bool { return true }

func (MockRunner) AdvisorProblem() *string { return nil }

func (MockRunner) Discover(context.Context) Discovery {
	return Discovery{SignedIn: new(true), Models: []proto.ModelInfo{{ID: mockModel, Label: mockModel, Default: true}, {ID: "mock-2", Label: "mock-2"}}}
}

func (MockRunner) LimitsNow(context.Context) (Limits, error) { return Limits{mockWindow(0)}, nil }

func (r MockRunner) Start(ctx context.Context, p StartParams) (*Handle, error) {
	a := &mockAgent{delay: 40 * time.Millisecond, reset: r.LimitReset, seq: p.StartSeq, mode: p.PermissionMode, model: mockModel}
	if r.Delay != nil {
		a.delay = *r.Delay
	}
	if p.Model != nil {
		a.model = *p.Model
	}
	if filepath.IsAbs(p.Cwd) {
		a.path = rooted(p.Cwd, notes)
	}
	if p.ToolEndpoint != nil {
		a.endpoint, a.endpointError = parseEndpoint(*p.ToolEndpoint)
	} else {
		a.endpointError = "none was given"
	}
	id := "mock-" + p.AgentID
	if p.Resume != nil {
		id = *p.Resume
	}
	return NewHandle(ctx, func(ctx context.Context, io *AgentIO) { a.AgentIO = io; a.run(id, p.Prompt) }), nil
}

type mockAgent struct {
	*AgentIO
	delay                        time.Duration
	reset                        *time.Duration
	seq, items, turns, rpcID     uint64
	mode                         proto.PermissionMode
	path, model, inside          string
	open, calling                *proto.Item
	queued                       []string
	interrupted, stopped, ranOut bool
	background                   string
	ends                         <-chan time.Time
	endpoint                     *endpoint
	endpointError                string
	dispatched                   int
	reported                     []string
}

func (a *mockAgent) run(id, prompt string) {
	if !a.Emit(NativeSession{ID: id, Model: &a.model}) {
		return
	}
	for {
		if !a.Emit(InputTaken{}) {
			return
		}
		a.turns++
		a.turn(prompt)
		if a.ctx.Err() != nil {
			return
		}
		a.closeItem()
		if a.inside != "" {
			a.Emit(SubagentEnded{Key: a.inside})
			a.leaveSubagent()
			a.closeItem()
		}
		if a.stopped || !a.Emit(TurnEnded{}) {
			break
		}
		a.interrupted = false
		var ok bool
		prompt, ok = a.nextMessage()
		if !ok {
			break
		}
	}
	a.Emit(Exited{})
}

func (a *mockAgent) nextMessage() (string, bool) {
	for len(a.queued) == 0 && !a.stopped {
		select {
		case <-a.ctx.Done():
			return "", false
		case <-a.ends:
			a.Emit(SubagentEnded{Key: a.background, OK: true})
			a.ends = nil
		case <-a.Ready():
			a.input(a.Receive())
			a.interrupted = false
		}
	}
	if a.stopped {
		return "", false
	}
	return a.pop(), true
}

func (a *mockAgent) pop() string { s := a.queued[0]; a.queued = a.queued[1:]; return s }

func (a *mockAgent) input(in Input) {
	switch v := in.(type) {
	case UserMessage:
		a.queued = append(a.queued, string(v))
	case Interrupt:
		a.interrupted = true
	case Stop:
		a.stopped = true
	case Compact, Decision:
	}
}

func (a *mockAgent) cut() bool { return a.stopped || a.interrupted || a.ctx.Err() != nil }

func (a *mockAgent) pause(delay time.Duration) bool {
	if delay == 0 {
		for !a.cut() {
			select {
			case <-a.Ready():
				a.input(a.Receive())
			default:
				return true
			}
		}
		return false
	}
	timer := time.After(delay)
	for !a.cut() {
		select {
		case <-timer:
			return true
		case <-a.ctx.Done():
			return false
		case <-a.Ready():
			a.input(a.Receive())
		}
	}
	return false
}

func (a *mockAgent) attributed(e Event) Output {
	if a.inside != "" {
		return SubagentEvent{Key: a.inside, Body: e.Body}
	}
	return e
}

func (a *mockAgent) event(e Event) bool { return a.pause(a.delay) && a.Emit(a.attributed(e)) }

func (a *mockAgent) start(content proto.ItemContent) bool {
	if a.cut() {
		return false
	}
	a.items++
	id := fmt.Sprintf("mock-%d-%d", a.seq, a.items)
	if !a.event(started(id, content)) {
		return false
	}
	a.open = &proto.Item{ID: id, Content: content, Status: proto.ItemStatusRunning}
	return true
}

func (a *mockAgent) closeItem() {
	if a.open != nil {
		a.Emit(a.attributed(completed(a.open.ID, CutStatus(a.open.Content), a.open.Content)))
		a.open = nil
	}
}

func (a *mockAgent) complete(status proto.ItemStatus) {
	if a.cut() || !a.event(completed(a.open.ID, status, a.open.Content)) {
		return
	}
	_, tool := a.open.Content.(*proto.ContentTool)
	a.open = nil
	if tool && a.inside == "" {
		for !a.cut() && len(a.queued) > 0 && demoScript(a.queued[0]).kind == "" {
			a.Emit(InputTaken{})
			a.say("Noted: \"", quote(a.pop()), "\". I'll take it into account.")
		}
	}
}

func (a *mockAgent) chunk(s string) {
	if a.cut() {
		return
	}
	var content proto.ItemContent
	var d proto.ItemDelta
	switch v := a.open.Content.(type) {
	case *proto.ContentText:
		d = &proto.DeltaText{Text: s}
		content = &proto.ContentText{Text: v.Text + s}
	case *proto.ContentReasoning:
		d = &proto.DeltaReasoning{Text: s}
		content = &proto.ContentReasoning{Text: v.Text + s}
	case *proto.ContentTool:
		d = &proto.DeltaOutput{Text: s}
		out := ""
		if v.Output != nil {
			out = *v.Output
		}
		tool := *v
		tool.Output = new(out + s)
		content = &tool
	}
	if a.event(delta(a.open.ID, d)) {
		a.open.Content = content
	}
}

func (a *mockAgent) say(chunks ...string) { a.stream(&proto.ContentText{}, chunks...) }

func (a *mockAgent) stream(content proto.ItemContent, chunks ...string) {
	if !a.start(content) {
		return
	}
	for _, s := range chunks {
		a.chunk(s)
	}
	a.complete(proto.ItemStatusCompleted)
}

func (a *mockAgent) permit(tool *proto.ContentTool, access ToolAccess) bool {
	id := a.open.ID
	req := proto.PermissionRequest{ID: id + "-permission", ToolName: tool.Name, ToolKind: tool.ToolKind, Title: tool.Title, Input: tool.Input, ItemID: &id}
	a.Emit(PermissionAsk{Request: req, Access: access, Subagent: optional(a.inside)})
	for !a.cut() {
		select {
		case <-a.ctx.Done():
			return false
		case <-a.Ready():
			input := a.Receive()
			if d, ok := input.(Decision); ok && d.RequestID == req.ID {
				if d.Decision.Allows() {
					return true
				}
				a.finishTool(proto.ItemStatusDeclined, d.Message)
				return false
			}
			a.input(input)
		}
	}
	return false
}

func (a *mockAgent) finishTool(status proto.ItemStatus, output *string) {
	tool := *a.open.Content.(*proto.ContentTool)
	tool.Output = output
	a.open.Content = &tool
	a.complete(status)
}

func (a *mockAgent) tool(tool *proto.ContentTool, note string, chunks ...string) {
	if !a.start(tool) {
		return
	}
	edit := tool.ToolKind == proto.ToolKindEdit
	if a.mode != proto.PermissionModeAutonomous && (tool.ToolKind == proto.ToolKindExecute || edit && a.mode != proto.PermissionModeAcceptEdits) {
		access := ToolAccess{Kind: Other}
		if edit && a.path != "" {
			access = ToolAccess{Kind: Files, Paths: []string{a.path}, Write: true}
		}
		if !a.permit(tool, access) {
			return
		}
	}
	if note != "" && a.path != "" {
		if err := appendNote(a.path, note); err != nil {
			a.finishTool(proto.ItemStatusFailed, new(err.Error()))
			return
		}
	}
	for _, s := range chunks {
		a.chunk(s)
	}
	if len(chunks) == 0 {
		a.finishTool(proto.ItemStatusCompleted, new(""))
	} else {
		a.complete(proto.ItemStatusCompleted)
	}
}

func appendNote(path, note string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0666)
	if err != nil {
		return fmt.Errorf("cannot open %s: %s", path, text.OSError(err))
	}
	defer f.Close()
	if _, err = f.WriteString(note); err != nil {
		return fmt.Errorf("cannot write %s: %s", path, text.OSError(err))
	}
	return nil
}

func quote(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	line = strings.TrimSpace(line)
	chars := []rune(line)
	if len(chars) > 120 {
		return string(chars[:120]) + "..."
	}
	return line
}
