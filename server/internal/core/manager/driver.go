package manager

import (
	"context"
	"log/slog"
	"runtime/debug"
	"slices"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

const (
	// stopGrace is how long a stopped agent, or a git command of a stopped preparation, may take to
	// end before the session is cancelled without it.
	stopGrace = 5 * time.Second
	leadRole  = "lead"
	// waitingForSlot is the reason of `queued` while every slot is taken (the "queue" semantics in
	// `internal/proto/api.go`).
	waitingForSlot = "waiting for a slot: as many sessions as the settings allow are running"
)

// driver is the one goroutine that changes a session. It takes the manager's commands, the agent's
// output and the results of its background jobs, one at a time, and appends what follows from each.
// Nothing here is shared: other goroutines reach it through its mailbox only.
type driver struct {
	m        *Manager
	id       string
	self     *driverHandle
	commands *mailbox
	// ctx lives as long as the driver; its agent hangs on it.
	ctx    context.Context
	cancel context.CancelFunc

	status   proto.SessionStatus
	archived bool
	// deliveryOwed is true while the task may be `done` once its lead rests.
	deliveryOwed bool
	// releaseOwed is true from the move to `done` until the agent is released, once whoever asked for
	// the move has its answer and no background work is left.
	releaseOwed bool
	// belowArchived is whether a session above was archived when last read: the agent is then released
	// whenever it rests.
	belowArchived bool
	title         string
	prompt        string
	// rootSessionID is the root of the session's tree: the session itself unless it is a child.
	rootSessionID string
	// advisor is true when the lead may use its advisor at its next start: the task's option, and
	// only for a root session.
	advisor  bool
	runnerID string
	// leadRunner is the runner name a move put the lead on, when one did.
	leadRunner     *string
	permissionMode proto.PermissionMode
	setup          store.SessionSetup
	headSeq        uint64
	// repos are those attached so far, in order.
	repos []proto.SessionRepo

	runner       agents.Runner
	lead         *lead
	previousLead *lead
	agent        agentState
	turn         turnState
	inbox        inbox
	idleInput    *idleInput
	compaction   compactionState
	overload     overloadState
	// paused is the turn that waits for the user's word to run.
	paused *pausedTurn
	// allowedTools are those the user allowed for the whole session: their later requests are
	// allowed by policy, so each one is still recorded.
	allowedTools map[string]bool
	// question waits for the user: one at a time.
	question *store.OpenQuestion
	child    childState

	preparation *preparation
	attach      attachState
	// parked is set while the session waits for a queue slot.
	parked *parked
	// held are permission decisions of the user's that wait with the session for a slot: handing
	// one over lets the agent's tool call run.
	held []heldDecision

	workflow workflowState
}

// lead is the lead agent as the driver knows it.
type lead struct {
	id                  string
	status              proto.AgentStatus
	idleReadings        idleReadings
	lastTurnInterrupted bool
	// nativeSessionID is the runner's conversation id, passed back to resume the agent.
	nativeSessionID *string
	model           *string
}

// agentState is the running agent process. It is empty before the first turn, after the agent
// exited and after a restart; the next turn starts it (again).
type agentState struct {
	handle *agents.Handle
	// token is the agent's key to Calin's tools.
	token *core.Token
	// takesInput is true for an agent that takes input mid-turn.
	takesInput bool
	// granted are the session repos it can work in without asking: the ones it was started with and
	// the ones opened to it since.
	granted map[string]bool
	model   *string
	effort  *proto.Effort
	// subagents are the open ones: the runner's key for each to the id it is on record as.
	subagents map[string]string
	// taskCalls are the `item_started` events of the finished calls that may still start a
	// subagent, by item id.
	taskCalls map[string]string
	// mergeCalls are the finished calls that merge a pull request, by item id: a command left
	// running in the background ends later, as the subagent with that key.
	mergeCalls map[string]bool
}

// turnState is the lead's current turn.
type turnState struct {
	running bool
	// interrupted is true once the turn was asked to end. What waits runs once it has.
	interrupted bool
	// unheeded fires when an interrupted turn did not end in time: the agent is then restarted on
	// its conversation.
	unheeded *time.Timer
	// cause is the input the turn answers: the parent of its events.
	cause *string
	// text is what the turn was started with, before any handoff, then what the agent read during it.
	text *string
	// opening is the input text starts with.
	opening string
	// open are the permission requests that wait for the user.
	open []openRequest
	// items are the running ones, by item id.
	items map[string]turnItem
	// calledSince is when the first tool call of the turn began.
	calledSince *int64
	// limitHit is set once the runner said the turn ran out of the plan's allowance.
	limitHit *agents.LimitReached
}

func (t *turnState) startText(text, inputID string) { t.text, t.opening = &text, inputID }

// turnItem is an item of the current turn that is still running.
type turnItem struct {
	// eventID is its `item_started` event.
	eventID string
	// tool is the name of a tool call's tool.
	tool *string
	// item as it started, and whose it is: what closes it when its agent never does.
	item      proto.Item
	agentID   *string
	startedAt int64
}

// openRequest is a permission request waiting for the user.
type openRequest struct {
	requestID string
	// eventID is the `permission_requested` event: the cause of the answer.
	eventID string
	// repos are those of the session the request reaches into, as indexes into the driver's list:
	// what an allow may have to open to the agent.
	repos []int
	// agentID is the agent that asked: the lead, or one of its subagents.
	agentID *string
	tool    string
}

type heldDecision struct {
	request  openRequest
	decision proto.PermissionDecision
	message  *string
}

// childState is what a session dispatched by another keeps for its report.
type childState struct {
	// report is what its agent passed to the `report` tool since its last report.
	report *string
	// lastText is the lead's last finished text since the last report: what a child reports when
	// its agent called no `report`.
	lastText *string
}

func newDriver(m *Manager, sessionID string, self *driverHandle) *driver {
	ctx, cancel := context.WithCancel(context.Background())
	return &driver{
		m:            m,
		id:           sessionID,
		self:         self,
		commands:     self.commands,
		ctx:          ctx,
		cancel:       cancel,
		status:       proto.SessionStatusQueued,
		agent:        newAgentState(),
		turn:         turnState{items: map[string]turnItem{}},
		inbox:        inbox{waited: map[string]wait{}},
		allowedTools: map[string]bool{},
	}
}

func newAgentState() agentState {
	return agentState{granted: map[string]bool{}, subagents: map[string]string{}, taskCalls: map[string]string{}, mergeCalls: map[string]bool{}}
}

// run drives the session until there is nothing left to do, then releases all the driver holds.
func (d *driver) run() {
	defer d.release()
	defer func() {
		if failure := recover(); failure != nil {
			slog.Error("a session's driver panicked", "session", d.id, "panic", failure, "stack", string(debug.Stack()))
		}
	}()
	d.drive()
}

// release ends what the driver started and answers whoever still waits for it. It is the one owner
// of everything the driver holds, however the driver ended.
func (d *driver) release() {
	defer d.cancel()
	d.closeAgent()
	d.m.trackers.forget(d.id)
	if d.preparation != nil {
		d.preparation.leave()
		d.preparation = nil
	}
	d.abortAttaching()
	d.workflow.abort()
	d.leaveQueue()
	// Last of all that goes by the session's id: the next driver may run from here on.
	d.m.dropDriver(d)
	for {
		late, found, _ := d.commands.take()
		if !found {
			return
		}
		late.drop()
	}
}

// drive runs until the session has no agent, no background job and no command, or the driver cannot
// go on.
func (d *driver) drive() {
	if !d.goesOn(d.load(), "could not load the session") {
		return
	}
	for {
		if d.idle() && d.commands.isEmpty() {
			if d.m.retire(d) {
				return
			}
			continue
		}
		if !d.step() || !d.afterStep() {
			return
		}
	}
}

// idle is true when nothing but a command can wake the driver. A run and a place in the queue only
// exist in this goroutine.
func (d *driver) idle() bool {
	return d.agent.handle == nil && d.preparation == nil && d.attach.current == nil &&
		d.parked == nil && !d.holdsTurn() && d.workflow.idle()
}

// step waits for whatever comes first and handles it. A source that is not there never yields.
func (d *driver) step() bool {
	select {
	case <-d.commands.news:
		next, found, ended := d.commands.take()
		if found {
			return next.run(d)
		}
		return !ended
	case output := <-d.agentOutputs():
		return d.goesOn(d.onOutput(output), "could not record agent output")
	case step := <-d.preparation.out():
		return d.goesOn(d.onPrepared(step), "could not record the session's repos")
	case step := <-d.attach.out():
		return d.goesOn(d.onAttached(step), "could not record an attached repo")
	case <-d.parked.out():
		return d.goesOn(d.onGranted(), "could not start the session from the queue")
	case <-d.unheededInterrupt():
		return d.goesOn(d.restartUnheeding(), "could not restart an agent that ignored an interrupt")
	case step := <-d.workflow.out():
		return d.goesOn(d.onWorked(step), "could not record a step of the workflow")
	}
}

func (d *driver) agentOutputs() <-chan agents.Output {
	if d.agent.handle == nil {
		return nil
	}
	return d.agent.handle.Outputs
}

func (d *driver) unheededInterrupt() <-chan time.Time {
	if d.turn.unheeded == nil {
		return nil
	}
	return d.turn.unheeded.C
}

// afterStep is what follows every step, whichever it was.
func (d *driver) afterStep() bool {
	// Whatever the step ended of the workflow run, the run goes on from.
	if !d.goesOn(d.advanceRun(), "could not go on with the workflow") {
		return false
	}
	if d.workflow.takeFlush() && !d.defersInput() {
		if !d.goesOn(d.runPending(), "could not go on after the workflow") {
			return false
		}
	}
	if d.deliveryOwed && !d.goesOn(d.finishDelivered(), "could not make the task done") {
		return false
	}
	if !d.goesOn(d.releaseIfOver(), "could not release the agent of a session that is over") {
		return false
	}
	// A slot is for a session that prepares or runs. Every path gives it back with the status; this
	// holds for the one that does not.
	if !d.status.IsActive() && d.parked == nil {
		d.leaveQueue()
	}
	return true
}

// goesOn is false for an error the driver cannot go on after: it is logged, saying what failed.
func (d *driver) goesOn(err error, what string) bool {
	if err == nil {
		return true
	}
	slog.Error(what, "session", d.id, "err", err)
	return false
}

// answerWith sends the result of a command to its caller. A refusal is an answer like any other;
// after anything else the driver cannot go on, and it is false.
func answerWith[T any](d *driver, to *reply[T], value T, err error, what string) bool {
	to.send(value, err)
	return isRefusal(err) || d.goesOn(err, what)
}

func (d *driver) load() error {
	detail, err := d.m.store.Session(d.ctx, d.id)
	if err != nil {
		return err
	}
	setup, err := d.m.store.Setup(d.ctx, d.id)
	if err != nil {
		return err
	}
	allowed, err := d.m.store.AllowedTools(d.ctx, d.id)
	if err != nil {
		return err
	}
	for _, tool := range allowed {
		d.allowedTools[tool] = true
	}
	session := detail.Session
	d.setup = *setup
	d.setup.Model, d.setup.Effort = session.SelectedModel, session.Effort
	d.status, d.archived = session.Status, session.Archived
	if d.belowArchived, err = d.m.isBelowArchived(d.ctx, &session); err != nil {
		return err
	}
	d.title, d.prompt = session.Title, session.Prompt
	d.rootSessionID = session.RootSessionID
	d.advisor = session.ParentSessionID == nil && session.Advisor != nil && *session.Advisor
	d.runnerID = session.Runner
	d.permissionMode = session.PermissionMode
	d.headSeq = session.HeadSeq
	d.repos = detail.Repos
	d.lead = leadOf(detail.Agents)
	// A question outlives the driver that recorded it: the agent may have exited while the user was
	// still thinking.
	questions, err := d.m.store.OpenQuestions(d.ctx, &d.id)
	if err != nil {
		return err
	}
	if len(questions) > 0 {
		d.question = &questions[0]
	}
	// Missing them is better than not starting at all.
	if d.inbox.notes, err = d.unheardReports(); err != nil {
		slog.Warn("could not look for reports the agent never got", "session", d.id, "err", err)
	}
	return nil
}

func leadOf(all []proto.Agent) *lead {
	for _, agent := range slices.Backward(all) {
		if agent.Role == leadRole {
			return &lead{id: agent.ID, status: agent.Status, nativeSessionID: agent.NativeSessionID, model: agent.Model}
		}
	}
	return nil
}

func missing(format string, args ...any) error { return core.Errorf(core.Missing, format, args...) }

func conflict(format string, args ...any) error { return core.Errorf(core.Conflict, format, args...) }

func invalid(format string, args ...any) error { return core.Errorf(core.Invalid, format, args...) }
