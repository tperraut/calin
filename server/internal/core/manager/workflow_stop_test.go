package manager

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
	"calin/internal/testkit"
)

// steps is a run of twoSteps whose lead was handed its first prompt.
func steps(t *testing.T) (*flow, string, *leadPlayer) {
	t.Helper()
	f := newFlow(t, map[string]string{"steps": twoSteps})
	id := f.follow("steps", "the task")
	lead := f.lead()
	equal(t, lead.prompt(), "the task")
	return f, id, lead
}

func TestAUserMessageWaitsForATurnOfTheLeadToEndAndMovesNothing(t *testing.T) {
	f, id, lead := steps(t)

	// Sent while the lead works: handed over when its turn ends, as a turn of its own, with the node
	// still where it was.
	f.send(id, "also the docs")
	lead.wantNoInput(t)
	lead.answer("The work is done.")
	equal(t, lead.prompt(), "also the docs")
	equal(t, nodeOf(t, f.run(id), "work").State, proto.NodeRunStateActive)
	f.wantStatus(id, proto.SessionStatusRunning)
	lead.answer("The docs too.")

	// The node's result is what its own turn ended on.
	question, _ := f.asked(id)
	equal(t, question.Text, "Go on after The work is done.?")

	// Sent at the gate: the lead is not started for it, and the gate stays.
	f.send(id, "and the changelog")
	lead.wantNoInput(t)
	f.wantStatus(id, proto.SessionStatusWaiting)
	equal(t, nodeOf(t, f.run(id), "gate").State, proto.NodeRunStateActive)

	check(t, f.answer(id, question.ID, "approve"))
	equal(t, lead.prompt(), "Go on from: The work is done.")
	lead.answer("Went on.")
	// That turn's end is the next boundary: the message from the gate.
	equal(t, lead.prompt(), "and the changelog")
	equal(t, nodeOf(t, f.run(id), "more").State, proto.NodeRunStateActive)
	lead.answer("Changelog written.")

	events := f.reviewed(id)
	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
	var said []string
	for _, message := range bodiesOf[*proto.EventUserMessage](events) {
		said = append(said, message.Text)
	}
	equal(t, said, []string{"the task", "also the docs", "and the changelog"})
	for _, node := range f.run(id).Nodes {
		equal(t, node.Runs, uint32(1))
	}
}

// smallAtGate is a run of smallFlow that waits at its gate.
func smallAtGate(t *testing.T) (*flow, string, *leadPlayer, proto.Question, uint64) {
	t.Helper()
	f := newFlow(t, map[string]string{"small": smallFlow})
	id := f.follow("small", "the task")
	lead := f.lead()
	lead.prompt()
	lead.answer("Did it.")
	question, seq := f.asked(id)
	return f, id, lead, question, seq
}

func TestAMessageNobodyCouldTakeStartsATurnWhenTheRunHasEndedWell(t *testing.T) {
	f, id, lead, question, _ := smallAtGate(t)
	f.send(id, "thanks, now tidy up")
	check(t, f.answer(id, question.ID, "approve"))
	// The run is over; the session is an ordinary one and takes the turn.
	equal(t, lead.prompt(), "thanks, now tidy up")
	lead.answer("Tidied.")
	over := f.untilStep(id, 0, "workflow_finished:success")
	wantSteps(t, f.until(id, lastSeq(over)+1, proto.SessionStatusReview),
		"session_status:running",
		"agent_status:running",
		// It waited for the run (`input_queued:workflow`), and has it now.
		"input_handed",
		"item_started",
		"item_completed",
		"agent_status:idle",
		"session_status:review",
	)
}

func TestAnInterruptEndsTheTurnAndFailsItsNode(t *testing.T) {
	f, id, lead := steps(t)
	lead.say("Half way there.")
	f.untilStep(id, 0, "item_started")

	check(t, f.m.Interrupt(f.ctx, id))
	lead.wantInput(t, agents.Interrupt{})
	lead.emit(t, agents.TurnEnded{})

	events := f.reviewed(id)
	wantLeft(t, events, "work", [2]string{"failed", "interrupted"})
	wantFinish(t, events, proto.WorkflowStatusFailed, "node `work` left through `failed`, which has no outgoing edge")
	wantSteps(t, lastOf(events, 4),
		"agent_status:idle",
		"workflow_node:work:finished:failed",
		"workflow_finished:failed",
		"session_status:review",
	)
	// There is no turn to interrupt at rest, in a run or out of one.
	refused(t, f.m.Interrupt(f.ctx, id), core.Conflict, "")
}

func TestAnInterruptIsRefusedAtANodeThatIsNoTurnOfTheLead(t *testing.T) {
	f, id, _, _, seq := smallAtGate(t)
	refused(t, f.m.Interrupt(f.ctx, id), core.Conflict, "")
	equal(t, f.head(id), seq)

	children, parent, _, _ := freshReview(t)
	before := children.head(parent)
	refused(t, children.m.Interrupt(children.ctx, parent), core.Conflict, "")
	equal(t, children.head(parent), before)
}

func TestAnAgentThatCrashesFailsItsNodeAndNotTheSession(t *testing.T) {
	wired := strings.Replace(twoSteps, "  - { from: work.done, to: gate }", "  - { from: work.done, to: gate }\n  - { from: work.failed, to: more }", 1)
	f := newFlow(t, map[string]string{"steps": wired})
	id := f.follow("steps", "the task")
	lead := f.lead()
	lead.prompt()
	lead.emit(t, agents.Exited{Error: new("the model is overloaded")})

	// `failed` is wired: the next node starts the agent again.
	again := f.lead()
	equal(t, again.prompt(), "Go on from: ")
	f.wantStatus(id, proto.SessionStatusRunning)
	again.answer("Went on.")
	events := f.reviewed(id)
	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
	wantLeft(t, events, "work", [2]string{"failed", "the model is overloaded"})
	wantSteps(t, fromStep(t, events, "error:the model is overloaded", 5),
		"error:the model is overloaded",
		"agent_status:failed",
		"workflow_node:work:finished:failed",
		"workflow_node:more:started",
		"item_completed",
	)
	equal(t, anyLabel(events, func(label string) bool { return label == "session_status:failed" }), false)
	// One agent, started twice.
	equal(t, len(f.get(id).Agents), 1)
}

const slowCheck = `
version: 1
name: A slow check
budget_usd: 0.05
nodes:
  - { id: start, type: start }
  - { id: slow, type: check, command: "echo $$ > check.pid; echo begun; sleep 60; echo never" }
  - { id: end, type: end }
edges:
  - { from: start, to: slow }
  - { from: slow.pass, to: end }
`

// checkPid is the process of the check that runs in dir, once it is at work.
func checkPid(t *testing.T, dir string) int {
	t.Helper()
	pid := 0
	eventually(t, "the check runs", func() bool {
		written, err := os.ReadFile(filepath.Join(dir, "check.pid"))
		if err != nil || !strings.HasSuffix(string(written), "\n") {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(written)))
		return err == nil
	})
	equal(t, testkit.Alive(pid), true)
	return pid
}

func TestStoppingDuringACheckKillsTheCommandAndEndsTheRun(t *testing.T) {
	f := newFlow(t, map[string]string{"slow": slowCheck})
	id := f.follow("slow", "wait")
	pid := checkPid(t, f.m.store.Home().WorkDir(id))

	check(t, finish(t, async(func() error { return f.m.Stop(f.ctx, id) })))
	equal(t, testkit.Alive(pid), false)

	events := f.log(id)
	wantSteps(t, events[6:],
		"workflow_node:slow:started",
		"item_started",
		"item_completed",
		"workflow_node:slow:finished",
		"workflow_finished:failed",
		"session_status:cancelled",
	)
	ran := checksIn(t, events)
	equal(t, []any{ran[0].status, ran[0].output}, []any{proto.ItemStatusFailed, "begun\n"})
	wantLeft(t, events, "slow", [2]string{"-", "stopped: the session was stopped"})
	wantFinish(t, events, proto.WorkflowStatusFailed, "the session was stopped")
	run := f.run(id)
	equal(t, run.Status, proto.WorkflowStatusFailed)
	equal(t, nodeOf(t, run, "slow").State, proto.NodeRunStateFinished)
	equal(t, nodeOf(t, run, "slow").LastPort, (*string)(nil))
	f.wantReindexed(id)
}

func TestStoppingAtAGateClosesTheQuestionAndTheRun(t *testing.T) {
	f, id, lead, question, seq := smallAtGate(t)
	stopping := async(func() error { return f.m.Stop(f.ctx, id) })
	lead.obeyStop(t)
	check(t, finish(t, stopping))
	wantSteps(t, f.until(id, seq, proto.SessionStatusCancelled),
		"question_answered::expired",
		"workflow_node:gate:finished",
		"workflow_finished:failed",
		"agent_status:stopped",
		"session_status:cancelled",
	)
	refused(t, f.answer(id, question.ID, "approve"), core.Conflict, "")
}

func TestStoppingDuringATurnOrAChildEndsTheRun(t *testing.T) {
	f, id, lead := steps(t)
	stopping := async(func() error { return f.m.Stop(f.ctx, id) })
	lead.obeyStop(t)
	check(t, finish(t, stopping))
	events := f.log(id)
	wantLeft(t, events, "work", [2]string{"-", "stopped: the session was stopped"})
	wantFinish(t, events, proto.WorkflowStatusFailed, "the session was stopped")

	at, parent, parentLead, child := freshReview(t)
	at.stopObeyed(parent, parentLeadFirst(parentLead, child)...)
	events = at.log(parent)
	wantLeft(t, events, "review", [2]string{"-", "stopped: the session was stopped"})
	wantFinish(t, events, proto.WorkflowStatusFailed, "the session was stopped")
	at.until(child.id, 0, proto.SessionStatusCancelled)
	equal(t, len(receivedIn(at.log(parent))) <= 1, true)
}

func parentLeadFirst(lead *leadPlayer, child *played) []*played {
	return []*played{child, {puppetAgent: lead.puppetAgent, f: lead.f.fixture}}
}

// queuedAfterGate is a run approved at its gate that waits for a slot: only another session's end
// gives it one.
func queuedAfterGate(t *testing.T, budget string) (*flow, string, *leadPlayer, *leadPlayer) {
	t.Helper()
	f := newFlow(t, map[string]string{"steps": strings.Replace(twoSteps, "name: Two steps", "name: Two steps\n"+budget, 1)})
	f.configure(proto.Settings{HomeRepo: &f.home, MaxParallel: new(uint32(1))})
	id := f.follow("steps", "a")
	lead, other := f.lead(), f.lead()
	lead.prompt()
	lead.answer("A is done.")
	question, seq := f.asked(id)
	f.session("hold the slot", "puppet")
	other.prompt()
	check(t, f.answer(id, question.ID, "approve"))
	f.until(id, seq, proto.SessionStatusQueued)
	return f, id, lead, other
}

func TestStoppingARunThatWaitsForASlotEndsItAndTheSlotGoesToNobody(t *testing.T) {
	f, id, lead, other := queuedAfterGate(t, "")
	before := f.head(id)
	stopping := async(func() error { return f.m.Stop(f.ctx, id) })
	lead.obeyStop(t)
	check(t, finish(t, stopping))
	wantSteps(t, f.log(id)[before:], "workflow_finished:failed", "agent_status:stopped", "session_status:cancelled")
	other.answer("Done.")
	f.stepOver(id)
	f.wantStatus(id, proto.SessionStatusCancelled)
	f.wantNothingHeld(id)
}

func TestARunIsClosedWhereverARestartCutsIt(t *testing.T) {
	afterRestart := func(t *testing.T, f *flow, id string, want ...string) {
		t.Helper()
		before := f.head(id)
		f = f.crashed()
		wantSteps(t, f.until(id, before, proto.SessionStatusFailed), want...)
		run := f.run(id)
		equal(t, run.Status, proto.WorkflowStatusFailed)
		equal(t, run.Reason, new("server restarted"))
		for _, node := range run.Nodes {
			equal(t, node.State != proto.NodeRunStateActive, true)
		}
		f.wantReindexed(id)
		// The session is an ordinary one: its next message is a plain turn.
		head := f.head(id)
		f.send(id, "go on")
		lead := f.lead()
		equal(t, strings.HasSuffix(lead.prompt(), "go on"), true)
		lead.answer("Went on.")
		after := f.until(id, head, proto.SessionStatusReview)
		equal(t, anyLabel(after, func(label string) bool { return strings.HasPrefix(label, "workflow_") }), false)
		equal(t, f.run(id), run)
		// A second restart finds nothing left to close.
		f.stepOver(id)
		head = f.head(id)
		equal(t, f.crashed().head(id), head)
	}
	t.Run("at a gate", func(t *testing.T) {
		f, id, _, _, _ := smallAtGate(t)
		afterRestart(t, f, id,
			"question_answered::expired",
			"workflow_node:gate:finished",
			"workflow_finished:failed",
			"agent_status:failed",
			"session_status:failed",
		)
	})
	t.Run("during a check", func(t *testing.T) {
		f := newFlow(t, map[string]string{"slow": slowCheck})
		id := f.follow("slow", "wait")
		checkPid(t, f.m.store.Home().WorkDir(id))
		afterRestart(t, f, id,
			"workflow_node:slow:finished",
			"workflow_finished:failed",
			"session_status:failed",
		)
	})
	t.Run("during a commit", func(t *testing.T) {
		f := newFlow(t, map[string]string{"commit": commitFlow})
		repo := f.repo("api")
		gate := t.TempDir()
		f.hook(repo, "touch "+gate+"/begun; while [ ! -e "+gate+"/go ]; do sleep 0.01; done")
		id := f.follow("commit", "Add the file", repo)
		lead := f.lead()
		lead.prompt()
		writeFile(t, lead.params.Cwd, "added.txt", "new\n")
		lead.answer("Added it.")
		eventually(t, "the commit runs", func() bool { return exists(gate + "/begun") })
		before := f.head(id)
		// The process ends for real only once git has: what it does to a repo is never cut.
		writeFile(t, gate, "go", "")
		f = f.crashed()
		wantSteps(t, f.until(id, before, proto.SessionStatusFailed),
			"workflow_node:save:finished",
			"workflow_finished:failed",
			"agent_status:failed",
			"session_status:failed",
		)
	})
	t.Run("in the queue", func(t *testing.T) {
		f, id, _, _ := queuedAfterGate(t, "")
		before := f.head(id)
		f = f.crashed()
		wantSteps(t, f.until(id, before, proto.SessionStatusFailed),
			"workflow_finished:failed",
			"agent_status:failed",
			"session_status:failed",
		)
	})
}

func TestARestartEndsTheRunWhereItWasAndTheSessionGoesOnPlain(t *testing.T) {
	f, id, lead := steps(t)
	lead.say("Half way.")
	// The lead's own item: the run records an item of its own before it.
	f.events(id, 0, func(event *proto.Event) bool {
		body, ok := event.Body.(*proto.EventItemCompleted)
		return ok && body.Item.ID == "said-1"
	})
	before := f.head(id)
	f = f.crashed()
	events := f.until(id, before, proto.SessionStatusFailed)
	wantSteps(t, events,
		"workflow_node:work:finished",
		"workflow_finished:failed",
		"agent_status:failed",
		"session_status:failed",
	)
	wantFinish(t, events, proto.WorkflowStatusFailed, "server restarted")
	run := f.run(id)
	equal(t, run.Status, proto.WorkflowStatusFailed)
	equal(t, run.Reason, new("server restarted"))
	equal(t, nodeOf(t, run, "work").State, proto.NodeRunStateFinished)
	equal(t, nodeOf(t, run, "work").Outcome, new("stopped: server restarted"))
	equal(t, nodeOf(t, run, "gate").State, proto.NodeRunStateIdle)
	equal(t, f.get(id).Session.Workflow, new("steps"))

	// Continuing it is a plain turn: the run is not taken up again.
	head := f.head(id)
	f.send(id, "go on")
	lead = f.lead()
	equal(t, lead.prompt(), "go on")
	lead.answer("Went on.")
	after := f.until(id, head, proto.SessionStatusReview)
	equal(t, anyLabel(after, func(label string) bool { return strings.HasPrefix(label, "workflow_") }), false)
	equal(t, f.run(id), run)

	// A second restart finds nothing left to close.
	f.stepOver(id)
	head = f.head(id)
	equal(t, f.crashed().head(id), head)
}

func TestRetryCannotBypassAWorkflowThatNeverStarted(t *testing.T) {
	f := newFlow(t, map[string]string{"review": exampleFlow})
	repo := f.repo("web")
	away := filepath.Join(f.clones, "away")
	check(t, os.Rename(repo.Path, away))
	id := f.follow("review", "Check API", repo)
	f.until(id, 0, proto.SessionStatusFailed)
	f = f.crashed()
	check(t, os.Rename(away, repo.Path))
	err := f.m.ResumeOn(f.ctx, id, proto.ResumeRequest{Runner: new("puppet")})
	refused(t, err, core.Conflict, "")
	f.wantStatus(id, proto.SessionStatusFailed)
}

const budgetFlow = `
version: 1
name: On a budget
budget_usd: 0.05
nodes:
  - { id: start, type: start }
  - { id: work, type: agent, prompt: "{{task}}" }
  - { id: review, type: agent, fresh: true, prompt: "Review it." }
  - { id: end, type: end }
edges:
  - { from: start, to: work }
  - { from: work.done, to: review }
  - { from: review.done, to: end }
`

func TestARunOverItsBudgetIsCutInTheMiddleOfANode(t *testing.T) {
	f := newFlow(t, map[string]string{"budget": budgetFlow})
	id := f.follow("budget", "the task")
	lead := f.lead()
	lead.prompt()
	// At the budget is not past it.
	lead.emit(t, costs(0.05))
	lead.say("Working.")
	f.untilStep(id, 0, "item_started")
	f.stepOver(id)
	equal(t, f.run(id).Status, proto.WorkflowStatusRunning)
	lead.wantNoInput(t)

	lead.emit(t, costs(0.0625))
	// The turn is asked to end, and the run is over before it has.
	lead.wantInput(t, agents.Interrupt{})
	run := f.run(id)
	equal(t, run.Status, proto.WorkflowStatusFailed)
	equal(t, run.Reason, new("the budget of $0.05 was passed: the session and its child sessions have cost $0.0625"))
	equal(t, []any{run.BudgetUSD, run.CostUSD}, []any{new(0.05), 0.0625})
	equal(t, nodeOf(t, run, "work").State, proto.NodeRunStateFinished)
	equal(t, nodeOf(t, run, "work").Outcome, new("stopped: the budget was passed"))
	equal(t, nodeOf(t, run, "review").State, proto.NodeRunStateIdle)

	lead.emit(t, agents.TurnEnded{})
	wantSteps(t, lastOf(f.reviewed(id), 5),
		"usage",
		"workflow_node:work:finished",
		"workflow_finished:failed",
		"agent_status:idle",
		"session_status:review",
	)
	f.wantReindexed(id)
}

func TestWhatChildSessionsCostCountsTowardsTheBudget(t *testing.T) {
	f := newFlow(t, map[string]string{"budget": budgetFlow})
	id := f.follow("budget", "the task")
	lead := f.lead()
	lead.prompt()
	lead.emit(t, costs(0.03))
	lead.answer("Done.")
	child := f.play()
	child.emit(t, costs(0.02))
	child.say("said", "Reading.")
	f.untilStep(child.id, 0, "item_completed")
	f.stepOver(id)
	equal(t, f.run(id).Status, proto.WorkflowStatusRunning)

	// The child's own total passes it: 0.03 + 0.03.
	child.emit(t, costs(0.03))
	// The child is stopped, and its work stays on its branch.
	child.obeyStop(t)
	events := f.reviewed(id)
	wantFinish(t, events, proto.WorkflowStatusFailed, "the budget of $0.05 was passed: the session and its child sessions have cost $0.06")
	wantLeft(t, events, "review", [2]string{"-", "stopped: the budget was passed"})
	f.until(child.id, 0, proto.SessionStatusCancelled)
	// Its late report is on record, and nothing of it reaches the lead.
	f.untilStep(id, lastSeq(events), "message_received:report")
	f.stepOver(id)
	lead.wantNoInput(t)
	f.wantStatus(id, proto.SessionStatusReview)
	if cost := f.run(id).CostUSD; cost < 0.0599 || cost > 0.0601 {
		t.Fatalf("the run cost %v", cost)
	}
}

// besideAChild is a run whose lead dispatched a child of its own and ended its turn: the run goes on
// while that child spends.
func besideAChild(t *testing.T, yaml string) (*flow, string, *leadPlayer, *played) {
	t.Helper()
	f := newFlow(t, map[string]string{"beside": yaml})
	f.m.SetToolEndpoint(toolsURL)
	id := f.follow("beside", "the task", f.repo("api"))
	lead := f.lead()
	lead.prompt()
	f.untilStep(id, 0, "agent_spawned")
	ref := core.AgentRef{SessionID: id, AgentID: lead.params.AgentID}
	_, err := f.m.AgentDispatch(f.ctx, ref, "aside", "Do the thing.", nil, ChildSpec{})
	check(t, err)
	child := f.play()
	lead.answer("Did it.")
	return f, id, lead, child
}

const passed = "the budget of $0.05 was passed: the session and its child sessions have cost $0.06"

func TestABudgetPassedAtAGateClosesTheQuestion(t *testing.T) {
	f, id, lead, child := besideAChild(t, strings.Replace(smallFlow, "budget_usd: 5", "budget_usd: 0.05", 1))
	question, seq := f.asked(id)
	child.emit(t, costs(0.06))
	events := f.until(id, seq, proto.SessionStatusReview)
	wantSteps(t, events,
		"question_answered::expired",
		"workflow_node:gate:finished",
		"workflow_finished:failed",
		"session_status:review",
	)
	wantFinish(t, events, proto.WorkflowStatusFailed, passed)
	refused(t, f.answer(id, question.ID, "approve"), core.Conflict, "")
	lead.wantNoInput(t)
}

func TestABudgetPassedDuringACheckKillsTheCommand(t *testing.T) {
	flow := strings.Replace(slowCheck, "  - { id: slow,", "  - { id: work, type: agent, prompt: \"{{task}}\" }\n  - { id: slow,", 1)
	flow = strings.Replace(flow, "  - { from: start, to: slow }", "  - { from: start, to: work }\n  - { from: work.done, to: slow }", 1)
	f, id, lead, child := besideAChild(t, flow)
	pid := checkPid(t, lead.params.Cwd)
	child.emit(t, costs(0.06))
	events := f.reviewed(id)
	equal(t, testkit.Alive(pid), false)
	wantSteps(t, lastOf(events, 4),
		"item_completed",
		"workflow_node:slow:finished",
		"workflow_finished:failed",
		"session_status:review",
	)
	wantFinish(t, events, proto.WorkflowStatusFailed, passed)
	// The session is an ordinary one.
	f.send(id, "go on")
	equal(t, lead.prompt(), "go on")
}

func TestABudgetPassedByARunThatWaitsForASlotEndsItForGood(t *testing.T) {
	f, id, lead, other := queuedAfterGate(t, "budget_usd: 0.05")
	before := f.head(id)
	// A late count of the turn that ended.
	lead.emit(t, costs(0.06))
	wantSteps(t, f.until(id, before, proto.SessionStatusReview), "usage", "workflow_finished:failed", "session_status:review")
	other.answer("Done.")
	f.until(other.params.SessionID, 0, proto.SessionStatusReview)
	f.stepOver(other.params.SessionID)
	f.stepOver(id)
	f.wantStatus(id, proto.SessionStatusReview)
	lead.wantNoInput(t)
	f.send(id, "go on")
	equal(t, lead.prompt(), "go on")
}

// asksInANode is a run whose lead ended its turn on a question of its own.
func asksInANode(t *testing.T) (*flow, string, *leadPlayer, string) {
	t.Helper()
	f := newFlow(t, map[string]string{"budget": budgetFlow})
	f.m.SetToolEndpoint(toolsURL)
	id := f.follow("budget", "the task")
	lead := f.lead()
	lead.prompt()
	f.untilStep(id, 0, "agent_spawned")
	asked, err := f.m.AgentAskUser(f.ctx, core.AgentRef{SessionID: id, AgentID: lead.params.AgentID}, "Blue?", nil)
	check(t, err)
	lead.answer("Waiting for the color.")
	f.until(id, 0, proto.SessionStatusWaiting)
	f.stepOver(id)
	return f, id, lead, asked
}

func TestATurnThatEndsOnTheLeadsOwnQuestionDoesNotEndItsNode(t *testing.T) {
	f, id, lead, asked := asksInANode(t)
	equal(t, nodeOf(t, f.run(id), "work").State, proto.NodeRunStateActive)
	check(t, f.answer(id, asked, "teal"))
	equal(t, strings.Contains(lead.prompt(), "teal"), true)
	lead.answer("Painted.")
	f.play().report("Fine.")
	events := f.reviewed(id)
	wantLeft(t, events, "work", [2]string{"done", "Painted."})
	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
}

func TestABudgetPassedWhileTheLeadsQuestionIsOpenEndsTheRunAndKeepsTheQuestion(t *testing.T) {
	f, id, lead, asked := asksInANode(t)
	before := f.head(id)
	lead.emit(t, costs(0.06))
	wantSteps(t, f.until(id, before, proto.SessionStatusReview),
		"usage", "workflow_node:work:finished", "workflow_finished:failed", "session_status:review")
	equal(t, len(f.openQuestions()), 1)
	check(t, f.answer(id, asked, "teal"))
	equal(t, strings.Contains(lead.prompt(), "teal"), true)
}
