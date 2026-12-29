package agents

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"calin/internal/process"
	"calin/internal/text"
)

const drain = 250 * time.Millisecond

type driver struct {
	*AgentIO
	child                                             *process.Process
	proto                                             protocol
	name                                              string
	grace                                             time.Duration
	tap                                               *os.File
	lines                                             chan string
	escalation                                        <-chan time.Time
	inputClosed, terminating, stopping, inTurn, heard bool
	unread                                            int
	fatal                                             *string
}

func launch(ctx context.Context, p StartParams, name, bin string, args, env []string, grace *time.Duration, tap string, protocol protocol) (*Handle, error) {
	if info, err := os.Stat(p.Cwd); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("the agent could not be started: the working directory %s does not exist", p.Cwd)
	}
	child, err := process.Start(command(bin, args, p.Cwd, env), process.Stdin|process.Stdout|process.Stderr)
	if err != nil {
		return nil, fmt.Errorf("the agent could not be started: %s: %s", bin, text.OSError(err))
	}
	d := &driver{child: child, proto: protocol, name: name, grace: 3 * time.Second, inTurn: true, lines: make(chan string, 16)}
	if grace != nil {
		d.grace = *grace
	}
	if tap != "" {
		d.tap, err = os.OpenFile(tap, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
		if err != nil {
			reap(child)
			return nil, fmt.Errorf("the agent could not be started: %s: %s", tap, text.OSError(err))
		}
	}
	return NewHandle(ctx, func(ctx context.Context, a *AgentIO) { d.AgentIO = a; d.run(ctx, p.Prompt) }), nil
}

func (d *driver) run(ctx context.Context, prompt string) {
	defer d.tap.Close()
	stop := watch(ctx, d.child)
	defer stop()
	readers, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); d.readLines(readers) }()
	tail := process.NewTail(4096)
	stderr := process.NewDrain(d.child.Stderr, func(b []byte) bool { tail.Add(b); return true })
	defer func() { cancel(); d.child.Close(); <-done; stderr.Wait(context.Background()) }()
	d.hand(d.proto.open(prompt))
	if !d.pump() {
		return
	}
	d.child.Kill()
	if !d.flush() {
		return
	}
	for _, o := range d.proto.finish() {
		if !d.Emit(o) {
			return
		}
	}
	d.Emit(d.exit(stderr, tail))
}

func (d *driver) readLines(ctx context.Context) {
	defer close(d.lines)
	r := bufio.NewReader(d.child.Stdout)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			select {
			case d.lines <- text.Lossy(line):
			case <-ctx.Done():
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (d *driver) exit(stderr *process.Drain, tail *process.Tail) Exited {
	if d.stopping {
		return Exited{}
	}
	if d.fatal != nil {
		return Exited{d.fatal}
	}
	status, err := d.child.Wait(d.ctx)
	if !d.inTurn && err == nil && status.Success() {
		return Exited{}
	}
	stderr.WaitFor(drain)
	said, _, _ := tail.Text()
	if msg := strings.TrimSpace(said); msg != "" {
		return Exited{new(d.proto.redact(msg))}
	}
	message := d.name + " ended unexpectedly"
	if err == nil {
		message += " (" + status.String() + ")"
	}
	return Exited{&message}
}

func (d *driver) pump() bool {
	lines := d.lines
	inputs := d.Ready()
	for {
		select {
		case <-d.ctx.Done():
			return false
		case <-d.child.Exited():
			return true
		case line, ok := <-lines:
			if !ok {
				lines = nil
				d.escalate()
			} else if !d.forward(line) {
				return false
			}
		case <-inputs:
			d.input(d.Receive())
			if d.stopping {
				inputs = nil
			}
		case <-d.escalation:
			if d.terminating {
				d.child.Kill()
				d.escalation = nil
			} else {
				d.child.Terminate()
				d.terminating = true
				d.escalation = time.After(500 * time.Millisecond)
			}
		}
	}
}

func (d *driver) flush() bool {
	for {
		select {
		case line, ok := <-d.lines:
			if !ok {
				return true
			}
			if !d.forward(line) {
				return false
			}
		case <-time.After(drain):
			return true
		case <-d.ctx.Done():
			return false
		}
	}
}

func (d *driver) escalate() {
	if d.escalation == nil {
		d.escalation = time.After(d.grace)
	}
}

func (d *driver) input(input Input) {
	switch v := input.(type) {
	case UserMessage:
		d.hand(d.proto.userMessage(string(v)))
	case Compact:
		if line := d.proto.compact(); line != nil {
			d.inTurn = true
			d.write(line)
		} else {
			d.Emit(TurnEnded{})
		}
	case Decision:
		d.write(d.proto.decide(v))
	case Interrupt, Stop:
		if d.inTurn {
			for _, m := range d.proto.interrupt() {
				d.write(m)
			}
		}
		if _, ok := v.(Stop); ok {
			d.stopping = true
			d.closeInput()
			d.escalate()
		}
	}
}

func (d *driver) hand(messages []obj) {
	d.inTurn = true
	for _, m := range messages {
		d.write(m)
	}
	if d.name == ClaudeID {
		d.unread++
	}
}

func (d *driver) record(dir string, m any) {
	if d.tap != nil {
		if _, err := d.tap.Write(append(raw(obj{"dir": dir, "msg": m}), '\n')); err != nil {
			d.tap = nil
		}
	}
}

func (d *driver) closeInput() { d.child.Stdin.Close(); d.inputClosed = true }

func (d *driver) write(m obj) {
	if d.inputClosed || m == nil {
		return
	}
	d.record("in", m)
	if _, err := d.child.Stdin.Write(append(raw(m), '\n')); err != nil {
		d.closeInput()
	}
}

func (d *driver) forward(line string) bool {
	if d.tap != nil {
		if v := parse(line); v != nil || strings.TrimSpace(line) == "null" {
			d.record("out", v)
		}
	}
	before := d.proto.canCompact()
	r := d.proto.line(line)
	if now := d.proto.canCompact(); before != now && !d.Emit(CompactionAvailable(now)) {
		return false
	}
	for _, m := range r.writes {
		d.write(m)
	}
	if r.fatal != nil {
		d.fatal = r.fatal
		d.closeInput()
		d.escalate()
	}
	for _, o := range r.outputs {
		_, ended := o.(TurnEnded)
		if ended && !d.inTurn {
			continue
		}
		if _, ok := o.(InputTaken); ok {
			d.unread = max(0, d.unread-1)
			d.heard = true
		}
		for ended && !d.heard && d.unread > 0 {
			d.unread--
			if !d.Emit(InputTaken{}) {
				return false
			}
		}
		if !d.Emit(o) {
			return false
		}
		if ended {
			d.inTurn = d.unread > 0
		}
	}
	return true
}
