package agents

import (
	"context"
	"errors"
	"sync"

	"calin/internal/proto"
)

type Discovery struct {
	SignedIn *bool
	Models   []proto.ModelInfo
	Err      error
}

type Runner interface {
	ID() string
	Model() *string
	TakesInputMidTurn() bool
	AdvisorProblem() *string
	Discover(context.Context) Discovery
	LimitsNow(context.Context) (Limits, error)
	Start(context.Context, StartParams) (*Handle, error)
}

var ErrGone = errors.New("the agent is no longer running")

type Handle struct {
	Outputs <-chan Output
	cancel  context.CancelFunc
	done    chan struct{}
	io      *AgentIO
}

type AgentIO struct {
	ctx     context.Context
	outputs chan Output
	ready   chan struct{}
	mu      sync.Mutex
	queue   []Input
}

func NewHandle(parent context.Context, run func(context.Context, *AgentIO)) *Handle {
	ctx, cancel := context.WithCancel(parent)
	io := &AgentIO{ctx: ctx, outputs: make(chan Output, 64), ready: make(chan struct{}, 1)}
	h := &Handle{Outputs: io.outputs, cancel: cancel, done: make(chan struct{}), io: io}
	go func() {
		defer close(h.done)
		defer close(io.outputs)
		defer cancel()
		run(ctx, io)
	}()
	return h
}

// Close cancels the run and joins it. Defer it immediately after a successful Start.
func (h *Handle) Close() { h.cancel(); h.Wait() }

func (h *Handle) Wait() { <-h.done }

func (h *Handle) Send(in Input) error {
	a := h.io
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil {
		return ErrGone
	}
	a.queue = append(a.queue, in)
	if len(a.queue) == 1 {
		a.ready <- struct{}{}
	}
	return nil
}

func (a *AgentIO) Ready() <-chan struct{} { return a.ready }

// Receive consumes one input after a receive from Ready.
func (a *AgentIO) Receive() Input {
	a.mu.Lock()
	defer a.mu.Unlock()
	in := a.queue[0]
	a.queue[0] = nil
	a.queue = a.queue[1:]
	if len(a.queue) > 0 {
		a.ready <- struct{}{}
	}
	return in
}

func (a *AgentIO) Emit(o Output) bool {
	select {
	case <-a.ctx.Done():
		return false
	case a.outputs <- o:
		return true
	}
}
