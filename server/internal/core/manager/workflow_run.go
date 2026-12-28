package manager

import (
	"fmt"
	"log/slog"

	"calin/internal/core/workflows"
	"calin/internal/git"
	"calin/internal/proto"
	"calin/internal/workflow"
)

// A workflow run inside a session (workflows spec, section 6). The engine of `internal/workflow`
// decides what comes next; the driver turns each of its actions into work of the session, and each
// piece of finished work into the result the engine waits for.
//
// Whatever ends a node only leaves its result in run.done, and advanceRun feeds it to the engine
// once the step that produced it is over.

// sessionStopped is what a node that was cut short says, and the run with it.
const sessionStopped = "the session was stopped"

// workflowState is the workflow of a session and its run.
type workflowState struct {
	// next is the workflow the session was created with, until its run starts.
	next *workflow.Workflow
	// run is the one in progress.
	run *run
	// children are the sessions workflow nodes dispatched. Their reports are the workflow's, never a
	// turn of the lead agent.
	children map[string]bool
	// reservedLead is the id kept for the next lead; empty when none is.
	reservedLead string
	// flush is true once a run ended well: the inputs that waited for the lead start a turn.
	flush bool
}

// run is a workflow run in progress.
type run struct {
	state  workflow.RunState
	budget *float64
	// startedEvent is the `workflow_started` event: the cause of every node's start.
	startedEvent string
	// nodeEvent is the active node's `started` event: the cause of what the node does.
	nodeEvent *string
	// waits is what the active node waits for; nil between two nodes, within one step of the driver.
	waits nodeWait
	// done is the active node's result, ready for the engine.
	done *nodeDone
	// edgesSeen is how many of the engine's taken edges are on record as node events.
	edgesSeen int
	// loops is how often each loop was entered.
	loops map[string]uint32
	// work is the check or the commit of the active node.
	work *job[worked]
	// shipped is true once a `ship` node left pull requests: the session ends in `shipping`.
	shipped bool
	// notes are what the next lead turn is told first: the branches of the child sessions that
	// reported since the last one.
	notes []string
}

// nodeWait is what the active node of a run waits for.
//
//sumtype:decl
type nodeWait interface{ nodeID() string }

// leadWait is for the lead agent to come to rest.
type leadWait struct {
	node     string
	verdicts []string
	// said is the lead's last text since the node started.
	said string
	// captured is the node's result, fixed when its own turn ended. Turns on what the user sent
	// meanwhile may still follow before it is fed.
	captured *nodeDone
}

// childrenWait is for the reports of the child sessions the node dispatched.
type childrenWait struct {
	node     string
	verdicts []string
	parallel bool
	children []childWait
}

// answerWait is for the user's answer at a gate or to an `ask` node.
type answerWait struct {
	node, questionID string
	gate             bool
}

type (
	checkWait  struct{ node string }
	commitWait struct{ node string }
	shipWait   struct{ node string }
)

func (w *leadWait) nodeID() string     { return w.node }
func (w *childrenWait) nodeID() string { return w.node }
func (w answerWait) nodeID() string    { return w.node }
func (w checkWait) nodeID() string     { return w.node }
func (w commitWait) nodeID() string    { return w.node }
func (w shipWait) nodeID() string      { return w.node }

// out are the steps of the active node's background work.
func (w *workflowState) out() <-chan worked {
	if w.run == nil {
		return nil
	}
	return w.run.work.out()
}

func (w *workflowState) idle() bool { return w.run == nil }

// abort forgets the workflow with its run, and says nothing in the log.
func (w *workflowState) abort() {
	w.next = nil
	if w.run != nil {
		w.run.leaveWork()
		w.run = nil
	}
}

func (w *workflowState) isRunning() bool { return w.run != nil }

// toStart is true for a session whose workflow did not start yet.
func (w *workflowState) toStart() bool { return w.next != nil }

// holdsLead is true while a run is at a node that is not a turn of the lead: what arrives for the
// lead then waits for its next turn to end, or for the run to (workflows spec, section 6).
func (w *workflowState) holdsLead() bool {
	if w.run == nil {
		return false
	}
	_, isLeads := w.run.waits.(*leadWait)
	return !isLeads
}

// takeFlush is true once after a run ended well.
func (w *workflowState) takeFlush() bool {
	flush := w.flush
	w.flush = false
	return flush
}

// reserveLead is the id the next lead gets: a run may have fixed it before that agent starts.
func (w *workflowState) reserveLead(next func() string) string {
	if w.reservedLead == "" {
		w.reservedLead = next()
	}
	return w.reservedLead
}

func (w *workflowState) forgetReservedLead() { w.reservedLead = "" }

// awaits is true for a child that a node dispatched, whose report is the workflow's.
func (w *workflowState) awaits(sessionID string) bool { return w.children[sessionID] }

func (r *run) leaveWork() {
	if r.work != nil {
		r.work.leave()
		r.work = nil
	}
}

// startRun starts the session's workflow: the run is on record, then its first node begins. The
// session holds its queue slot by now.
func (d *driver) startRun(prompt input) error {
	flow := *d.workflow.next
	d.workflow.next = nil
	d.turn.cause = &prompt.eventID
	if d.status != proto.SessionStatusRunning {
		if err := d.setStatus(proto.SessionStatusRunning, nil); err != nil {
			return err
		}
	}
	started, err := d.append(byCalin(&proto.EventWorkflowStarted{
		WorkflowID: flow.ID,
		Name:       flow.Name,
		Graph:      workflows.Graph(flow),
		BudgetUSD:  flow.BudgetUSD,
	}, d.turn.cause))
	if err != nil {
		return err
	}
	state, action := workflow.Start(flow, workflow.Context{
		Task:          d.task(),
		SessionTitle:  d.title,
		SessionBranch: d.sessionBranch(),
	})
	d.workflow.run = &run{state: state, budget: flow.BudgetUSD, startedEvent: started.ID, loops: map[string]uint32{}}
	return d.follow("", action)
}

func (d *driver) sessionBranch() string {
	for _, repo := range d.repos {
		if repo.Branch != nil {
			return *repo.Branch
		}
	}
	return git.SessionBranchName(d.title, d.id)
}

// advanceRun feeds the engine every result that is ready, each followed by what the engine wants
// next. It follows every step of the driver.
func (d *driver) advanceRun() error {
	for d.workflow.run != nil && d.workflow.run.done != nil {
		run := d.workflow.run
		done := run.done
		run.done, run.waits = nil, nil
		run.leaveWork()
		state, action, err := workflow.Advance(run.state, done.result)
		if err != nil {
			// The result names a node or a port the engine does not expect: a fault of this package,
			// which must not hang the run.
			return d.endRun(proto.WorkflowStatusFailed, new("internal error: "+err.Error()))
		}
		run.state = state
		if err := d.nodeFinished(done.result.Node, &done.result.Port, done.outcome); err != nil {
			return err
		}
		if err := d.follow(done.result.Node, action); err != nil {
			return err
		}
	}
	return nil
}

// follow records the nodes the engine went through on its own (`start`, `loop` and `end`), then
// begins what it asks for. from is the node whose result led here, already on record.
func (d *driver) follow(from string, action workflow.Action) error {
	for _, passed := range d.workflow.run.passed(from, action) {
		outcome := d.workflow.run.loopOutcome(passed)
		if err := d.nodeStarted(passed.node, ""); err != nil {
			return err
		}
		if err := d.nodeFinished(passed.node, passed.port, outcome); err != nil {
			return err
		}
	}
	if action == nil {
		return d.endRun(proto.WorkflowStatusFailed, new("internal error: the engine asked for nothing"))
	}
	return d.begin(action)
}

// passedNode is a node the engine went through, and the port it left through, if it has any.
type passedNode struct {
	node string
	port *string
}

// passed are the nodes the engine went through on its own since it was last asked. They end with the
// node the run finishes at, when action finishes it.
func (r *run) passed(from string, action workflow.Action) []passedNode {
	var passed []passedNode
	for _, edge := range r.state.Taken[r.edgesSeen:] {
		if edge.From != from {
			passed = append(passed, passedNode{edge.From, &edge.Port})
		}
	}
	r.edgesSeen = len(r.state.Taken)
	finish, finishes := action.(workflow.Finish)
	if !finishes {
		return passed
	}
	switch reason := finish.Reason; {
	// A loop left through a port nothing is wired to took no edge.
	case reason.Kind == "unwired_port" && reason.Node != from:
		passed = append(passed, passedNode{reason.Node, &reason.Port})
	case reason.Kind == "end_node":
		passed = append(passed, passedNode{node: reason.Node})
	}
	return passed
}

// loopOutcome counts an entry of a loop node and says where it stands; nil for any other node.
func (r *run) loopOutcome(passed passedNode) *string {
	node := r.state.Workflow.Node(passed.node)
	if node == nil {
		return nil
	}
	loop, isLoop := node.Kind.(workflow.LoopNode)
	if !isLoop {
		return nil
	}
	r.loops[passed.node]++
	if orEmpty(passed.port) == "repeat" {
		return new(fmt.Sprintf("iteration %d of %d", min(r.loops[passed.node], loop.Max), loop.Max))
	}
	return new(fmt.Sprintf("exhausted after %d", loop.Max))
}

// nodeStarted records that a node started, with one line saying on what. What the node does from
// here on is caused by this event, and the start itself by the run's.
func (d *driver) nodeStarted(node, line string) error {
	run := d.workflow.run
	body := &proto.EventWorkflowNode{NodeID: node, Phase: proto.NodePhaseStarted, Outcome: filled(line)}
	started, err := d.append(byCalin(body, &run.startedEvent))
	if err != nil {
		return err
	}
	run.nodeEvent = &started.ID
	d.turn.cause = &started.ID
	return nil
}

func (d *driver) nodeFinished(node string, port, outcome *string) error {
	run := d.workflow.run
	parent := run.nodeEvent
	if parent == nil {
		parent = &run.startedEvent
	}
	body := &proto.EventWorkflowNode{NodeID: node, Phase: proto.NodePhaseFinished, Port: port, Outcome: outcome}
	_, err := d.append(byCalin(body, parent))
	return err
}

// begin begins what the engine asks for. A node that is over at once leaves its result for
// advanceRun.
func (d *driver) begin(action workflow.Action) error {
	switch action := action.(type) {
	case workflow.Finish:
		if action.Status == workflow.Success {
			return d.endRun(proto.WorkflowStatusSuccess, nil)
		}
		return d.endRun(proto.WorkflowStatusFailed, new(action.Reason.String()))
	case workflow.AskGate:
		return d.beginQuestion(action.Node, proto.Question{Text: action.Message, Options: []string{gateApprove, gateReject}, Gate: true})
	case workflow.AskQuestion:
		return d.beginQuestion(action.Node, proto.Question{Text: action.Question, Options: append([]string{}, action.Options...)})
	case workflow.RunAgent, workflow.StartParallel, workflow.RunCheck, workflow.Commit, workflow.Ship:
	}
	// Everything else is work: the session runs, which takes a slot.
	if d.status != proto.SessionStatusRunning {
		if !d.takeSlot() {
			return d.park(resumeAction{action})
		}
		if err := d.setStatus(proto.SessionStatusRunning, nil); err != nil {
			return err
		}
	}
	return d.beginWork(action)
}

// beginWork begins a node that is work of the session.
func (d *driver) beginWork(action workflow.Action) error {
	switch action := action.(type) {
	case workflow.RunAgent:
		if action.Fresh {
			return d.beginFresh(&action)
		}
		return d.beginLead(&action)
	case workflow.StartParallel:
		return d.beginParallel(&action)
	case workflow.RunCheck:
		return d.beginCheck(&action)
	case workflow.Commit:
		return d.beginCommit(&action)
	case workflow.Ship:
		return d.beginShipNode(&action)
	case workflow.Finish, workflow.AskGate, workflow.AskQuestion:
	}
	return nil
}

// endRun records the end of the run and brings the session to rest: `shipping` when a `ship` node
// left pull requests, `review` otherwise, also for a run that failed (workflows spec, section 6).
// From here on the session is an ordinary one.
func (d *driver) endRun(status proto.WorkflowStatus, reason *string) error {
	run := d.workflow.run
	d.workflow.run = nil
	run.leaveWork()
	if err := d.runFinished(run, status, reason); err != nil {
		return err
	}
	// Branches no lead turn was told about go with its next message.
	if d.agent.handle != nil {
		d.inbox.notes = append(d.inbox.notes, run.notes...)
	}
	if err := d.settleRun(run.shipped); err != nil {
		return err
	}
	// What arrived for the lead meanwhile starts a turn once this step is over. After a failure it
	// waits for the user's next message, as after an interrupt.
	d.workflow.flush = status == proto.WorkflowStatusSuccess
	return nil
}

func (d *driver) runFinished(run *run, status proto.WorkflowStatus, reason *string) error {
	_, err := d.append(byCalin(&proto.EventWorkflowFinished{Status: status, Reason: reason}, &run.startedEvent))
	return err
}

func (d *driver) settleRun(shipped bool) error {
	wanted := proto.SessionStatusReview
	if shipped && len(d.pullRequests) > 0 {
		wanted = proto.SessionStatusShipping
	}
	if d.status == wanted {
		return nil
	}
	return d.setStatus(wanted, nil)
}

// spent follows a rise of what the tree costs: the budget of the run is checked here, and in the
// session that dispatched this one.
func (d *driver) spent() error {
	if d.setup.Dispatch != nil {
		if err := d.m.notify(d.setup.Dispatch.ParentSessionID, "could not check the budget", (*driver).spent); err != nil {
			slog.Warn("could not tell the parent what a child spent", "session", d.id, "err", err)
		}
	}
	return d.checkBudget()
}

// checkBudget ends the run when the session's tree has cost more than its budget (workflows spec,
// section 6).
func (d *driver) checkBudget() error {
	if d.workflow.run == nil || d.workflow.run.budget == nil {
		return nil
	}
	budget := *d.workflow.run.budget
	used, err := d.m.store.TreeUsage(d.ctx, d.id)
	if err != nil || used.CostUSD <= budget {
		return err
	}
	return d.overBudget(fmt.Sprintf("the budget of %s was passed: the session and its child sessions have cost %s", dollars(budget), dollars(used.CostUSD)))
}

// overBudget ends the run, and brings the session to `review`.
func (d *driver) overBudget(why string) error {
	run := d.workflow.run
	d.workflow.run = nil
	defer run.leaveWork()
	if _, ships := run.waits.(shipWait); ships {
		d.shipping.abort()
	}
	if err := d.cutRun(run, "the budget was passed", why); err != nil {
		return err
	}
	if !d.turn.running {
		return d.settleRun(run.shipped)
	}
	// The turn is asked to end; the session rests when it has.
	if err := d.expirePermissions(); err != nil {
		return err
	}
	d.held = nil
	return d.askToEndTurn()
}

// stopRun ends the workflow of a session that is being stopped. A ship under way is the stop's to
// end, so that what it opened is on record.
func (d *driver) stopRun() error {
	defer d.workflow.abort()
	run := d.workflow.run
	if run == nil {
		return nil
	}
	return d.cutRun(run, sessionStopped, sessionStopped)
}

// cutRun ends a run from outside: what its active node waits for is called off, then the node and
// the run are closed in the log.
func (d *driver) cutRun(run *run, nodeLine, why string) error {
	switch waits := run.waits.(type) {
	case *childrenWait:
		var unsettled []string
		for _, child := range waits.children {
			if child.report == nil {
				unsettled = append(unsettled, child.sessionID)
			}
		}
		d.stopChildren(unsettled)
	case checkWait:
		if err := d.drainCheck(run); err != nil {
			return err
		}
	case answerWait:
		if err := d.expireQuestion(); err != nil {
			return err
		}
	case *leadWait, commitWait, shipWait:
	}
	if run.waits != nil {
		closed := &proto.EventWorkflowNode{NodeID: run.waits.nodeID(), Phase: proto.NodePhaseFinished, Outcome: new("stopped: " + nodeLine)}
		if _, err := d.append(byCalin(closed, run.nodeEvent)); err != nil {
			return err
		}
	}
	return d.runFinished(run, proto.WorkflowStatusFailed, &why)
}
