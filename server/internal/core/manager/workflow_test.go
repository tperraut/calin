package manager

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
	"calin/internal/workflow"
)

// flow is a machine whose home repo holds workflows.
type flow struct {
	*fixture
	clones, home string
}

func newFlow(t *testing.T, files map[string]string) *flow {
	t.Helper()
	return newFlowWith(t, options{}, "", files)
}

// newFlowWith is a flow whose home repo declares repos, unless declared is empty.
func newFlowWith(t *testing.T, with options, declared string, files map[string]string) *flow {
	t.Helper()
	f := &flow{fixture: start(t, t.TempDir(), with), clones: t.TempDir()}
	f.home = gitRepo(t, f.clones, "home")
	for name, yaml := range files {
		writeFile(t, f.home, ".calin/workflows/"+name+".yaml", yaml)
	}
	if declared != "" {
		writeFile(t, f.home, ".calin/repos.yaml", declared)
	}
	f.configure(proto.Settings{HomeRepo: &f.home})
	return f
}

// repo is a registered clone that runs no hook of this machine's.
func (f *flow) repo(name string) proto.Repo {
	f.t.Helper()
	repo := f.register(f.clones, name)
	runGit(f.t, repo.Path, "config", "commit.gpgsign", "false")
	runGit(f.t, repo.Path, "config", "core.hooksPath", "/dev/null")
	return repo
}

// follow is a session of the puppet runner on that workflow.
func (f *flow) follow(id, prompt string, repos ...proto.Repo) string {
	f.t.Helper()
	wanted := onWorkflow(id, prompt)
	for _, repo := range repos {
		wanted.Repos = append(wanted.Repos, attach(repo))
	}
	created := f.create(wanted).Session
	equal(f.t, created.Workflow, &id)
	return created.ID
}

func onWorkflow(id, prompt string) proto.CreateSessionRequest {
	wanted := request(prompt, "puppet")
	wanted.Workflow = &id
	return wanted
}

// crashed is the next process after this one died.
func (f *flow) crashed() *flow {
	f.t.Helper()
	f.crash()
	return &flow{start(f.t, f.dir, options{}), f.clones, f.home}
}

func (f *flow) run(id string) *proto.WorkflowRun {
	f.t.Helper()
	run, err := f.m.WorkflowRun(f.ctx, id)
	check(f.t, err)
	return run
}

// reviewed is the session's log once its run is over and it rests in `review`.
func (f *flow) reviewed(id string) []*proto.Event {
	f.t.Helper()
	return f.until(id, 0, proto.SessionStatusReview)
}

func (f *flow) untilStep(id string, after uint64, wanted string) []*proto.Event {
	f.t.Helper()
	return f.events(id, after, func(event *proto.Event) bool { return stepLabel(event) == wanted })
}

// asked is the question the session waits on, and where the wait began.
func (f *flow) asked(id string) (proto.Question, uint64) {
	f.t.Helper()
	events := f.until(id, 0, proto.SessionStatusWaiting)
	questions := bodiesOf[*proto.EventQuestionAsked](events)
	if len(questions) == 0 {
		f.t.Fatal("no question was asked")
	}
	return questions[len(questions)-1].Question, lastSeq(events)
}

// wantReindexed checks that the index rebuilt from a copy of the logs gives the same run.
func (f *flow) wantReindexed(id string) {
	f.t.Helper()
	live, err := f.m.store.WorkflowRun(f.ctx, id)
	check(f.t, err)
	store := reindexed(f.t, f.dir)
	rebuilt, err := store.WorkflowRun(f.ctx, id)
	check(f.t, err)
	equal(f.t, rebuilt, live)
	detail, err := store.Session(f.ctx, id)
	check(f.t, err)
	equal(f.t, detail.Session.Workflow, f.get(id).Session.Workflow)
}

// leadPlayer is the lead agent as the test plays it.
type leadPlayer struct {
	*puppetAgent
	f     *flow
	items int
}

func (f *flow) lead() *leadPlayer { return &leadPlayer{f: f} }

// prompt is what the lead is handed for its next turn: the prompt it starts with, then one message
// per turn.
func (l *leadPlayer) prompt() string {
	l.f.t.Helper()
	if l.puppetAgent == nil {
		l.puppetAgent = l.f.agent()
		return l.params.Prompt
	}
	given := l.input(l.f.t)
	text, ok := given.(agents.UserMessage)
	if !ok {
		l.f.t.Fatalf("expected a message for the lead, got %#v", given)
	}
	return string(text)
}

func (l *leadPlayer) say(text string) {
	l.f.t.Helper()
	l.items++
	id := "said-" + strconv.Itoa(l.items)
	l.event(l.f.t, &proto.EventItemStarted{Item: textItem(id)}, &proto.EventItemCompleted{Item: saidItem(id, text)})
}

// answer says text and ends the turn.
func (l *leadPlayer) answer(text string) {
	l.f.t.Helper()
	l.say(text)
	l.emit(l.f.t, agents.TurnEnded{})
}

// leaves is for a lead that is told to stop, and goes.
func (l *leadPlayer) leaves() {
	l.f.t.Helper()
	l.obeyStop(l.f.t)
	l.puppetAgent = nil
}

// stepLabel is label, with the port a node left through and the workflow a run started on.
func stepLabel(event *proto.Event) string {
	if node, ok := event.Body.(*proto.EventWorkflowNode); ok && node.Port != nil {
		return label(event) + ":" + *node.Port
	}
	if run, ok := event.Body.(*proto.EventWorkflowStarted); ok {
		return label(event) + ":" + run.WorkflowID
	}
	return label(event)
}

func stepLabels(events []*proto.Event) []string {
	all := make([]string, len(events))
	for i, event := range events {
		all[i] = stepLabel(event)
	}
	return all
}

func wantSteps(t *testing.T, events []*proto.Event, want ...string) {
	t.Helper()
	if got := stepLabels(events); !slices.Equal(got, want) {
		t.Fatalf("got\n\t%s\nwant\n\t%s", strings.Join(got, "\n\t"), strings.Join(want, "\n\t"))
	}
}

// lastOf are the last n events.
func lastOf(events []*proto.Event, n int) []*proto.Event { return events[max(0, len(events)-n):] }

// fromStep are the n events from the first with that label on.
func fromStep(t *testing.T, events []*proto.Event, wanted string, n int) []*proto.Event {
	t.Helper()
	at := slices.Index(stepLabels(events), wanted)
	if at < 0 || at+n > len(events) {
		t.Fatalf("no %d events from %s in\n\t%s", n, wanted, strings.Join(stepLabels(events), "\n\t"))
	}
	return events[at : at+n]
}

func nodeOf(t *testing.T, run *proto.WorkflowRun, id string) proto.WorkflowNodeRun {
	t.Helper()
	for _, node := range run.Nodes {
		if node.ID == id {
			return node
		}
	}
	t.Fatalf("no node %s", id)
	return proto.WorkflowNodeRun{}
}

// left is the port and the line each `finished` event of a node says, in order; `-` for none.
func left(events []*proto.Event, node string) [][2]string {
	var all [][2]string
	for _, body := range bodiesOf[*proto.EventWorkflowNode](events) {
		if body.NodeID == node && body.Phase == proto.NodePhaseFinished {
			all = append(all, [2]string{orDash(body.Port), orDash(body.Outcome)})
		}
	}
	return all
}

func orDash(value *string) string {
	if value == nil {
		return "-"
	}
	return *value
}

func wantLeft(t *testing.T, events []*proto.Event, node string, want ...[2]string) {
	t.Helper()
	equal(t, left(events, node), want)
}

func wantFinish(t *testing.T, events []*proto.Event, status proto.WorkflowStatus, reason string) {
	t.Helper()
	finished := bodiesOf[*proto.EventWorkflowFinished](events)
	want := &proto.EventWorkflowFinished{Status: status}
	if reason != "" {
		want.Reason = &reason
	}
	equal(t, finished, []*proto.EventWorkflowFinished{want})
}

// ranCheck is a check command on record.
type ranCheck struct {
	title  string
	status proto.ItemStatus
	output string
}

// checksIn are the tool items the orchestrator ran for check nodes, in order.
func checksIn(t *testing.T, events []*proto.Event) []ranCheck {
	t.Helper()
	var ran []ranCheck
	for _, event := range events {
		completed, ok := event.Body.(*proto.EventItemCompleted)
		if !ok {
			continue
		}
		tool, ok := completed.Item.Content.(*proto.ContentTool)
		if !ok || tool.Name != "check" {
			continue
		}
		equal(t, event.AgentID, (*string)(nil))
		equal(t, tool.ToolKind, proto.ToolKindExecute)
		ran = append(ran, ranCheck{tool.Title, completed.Item.Status, orEmpty(tool.Output)})
	}
	return ran
}

// The spec's example, adapted: the review is a turn of the lead, the check passes once `fixed.txt`
// exists, and a rejected gate leads to a rework.
const exampleFlow = `
version: 1
name: Implement, test, review
nodes:
  - { id: start, type: start }
  - { id: implement, type: agent, prompt: "{{task}}" }
  - { id: tests, type: check, command: "test -f fixed.txt || { echo fixed.txt is missing; exit 3; }" }
  - { id: retry, type: loop, max: 2 }
  - id: fix
    type: agent
    prompt: |
      The checks failed (attempt {{nodes.retry.iteration}} of {{nodes.retry.max}}, exit {{nodes.tests.exit_code}}):
      {{nodes.tests.output}}
  - { id: review, type: agent, prompt: "Review the changes of {{session.title}}.", verdicts: [approve, changes] }
  - { id: gate, type: gate, message: "Open pull requests for {{session.branch}}?" }
  - { id: rework, type: agent, prompt: "The reviewer said: {{nodes.gate.comment}}" }
  - { id: ok, type: end }
  - { id: gave-up, type: end, status: failed }
edges:
  - { from: start, to: implement }
  - { from: implement.done, to: tests }
  - { from: tests.pass, to: review }
  - { from: tests.fail, to: retry }
  - { from: retry.repeat, to: fix }
  - { from: retry.exhausted, to: gave-up }
  - { from: fix.done, to: tests }
  - { from: review.approve, to: gate }
  - { from: review.changes, to: retry }
  - { from: gate.approve, to: ok }
  - { from: gate.reject, to: rework }
  - { from: rework.done, to: ok }
`

const exampleCheck = "test -f fixed.txt || { echo fixed.txt is missing; exit 3; }"

func example(t *testing.T) (*flow, string, *leadPlayer) {
	t.Helper()
	f := newFlow(t, map[string]string{"example": exampleFlow})
	id := f.follow("example", "Add a flag")
	return f, id, f.lead()
}

func TestARunGoesFromNodeToNodeAndEndsInReview(t *testing.T) {
	f, id, lead := example(t)
	equal(t, lead.prompt(), "Add a flag")
	f.wantStatus(id, proto.SessionStatusRunning)
	writeFile(t, lead.params.Cwd, "fixed.txt", "yes")
	lead.answer("Added the flag.")
	equal(t, lead.prompt(), "Review the changes of Add a flag.\n\n"+workflow.VerdictInstruction([]string{"approve", "changes"}))
	lead.answer("Looks right.\nVERDICT: approve")

	question, _ := f.asked(id)
	equal(t, question.Text, "Open pull requests for "+git.SessionBranchName("Add a flag", id)+"?")
	equal(t, question.Gate, true)
	equal(t, question.Options, []string{"approve", "reject"})
	waiting := f.until(id, 0, proto.SessionStatusWaiting)
	equal(t, waiting[len(waiting)-1].Body, proto.EventBody(&proto.EventSessionStatus{Status: proto.SessionStatusWaiting, Reason: new("gate")}))
	run := f.run(id)
	equal(t, run.Status, proto.WorkflowStatusRunning)
	equal(t, nodeOf(t, run, "gate").State, proto.NodeRunStateActive)
	equal(t, nodeOf(t, run, "review").Outcome, new("approve"))
	f.wantReindexed(id)

	check(t, f.answer(id, question.ID, "approve"))
	events := f.reviewed(id)
	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
	// The gate led straight to the end: the session never ran again.
	wantSteps(t, lastOf(events, 6),
		"question_answered:approve:user",
		"workflow_node:gate:finished:approve",
		"workflow_node:ok:started",
		"workflow_node:ok:finished",
		"workflow_finished:success",
		"session_status:review",
	)
	// The user's own prompt is the only user message: the prompts of the nodes are the workflow's.
	equal(t, len(bodiesOf[*proto.EventUserMessage](events)), 1)
	equal(t, checksIn(t, events), []ranCheck{{exampleCheck, proto.ItemStatusCompleted, ""}})

	run = f.run(id)
	equal(t, []string{run.WorkflowID, run.Name}, []string{"example", "Implement, test, review"})
	equal(t, run.Status, proto.WorkflowStatusSuccess)
	equal(t, []any{run.Reason, run.BudgetUSD, run.CostUSD}, []any{(*string)(nil), (*float64)(nil), 0.0})
	equal(t, run.Taken, []proto.WorkflowEdge{
		{From: "start", Port: "next", To: "implement"},
		{From: "implement", Port: "done", To: "tests"},
		{From: "tests", Port: "pass", To: "review"},
		{From: "review", Port: "approve", To: "gate"},
		{From: "gate", Port: "approve", To: "ok"},
	})
	for i, node := range run.Nodes {
		equal(t, node.ID, run.Graph.Nodes[i].ID)
		state, runs := proto.NodeRunStateFinished, uint32(1)
		if slices.Contains([]string{"retry", "fix", "rework", "gave-up"}, node.ID) {
			state, runs = proto.NodeRunStateIdle, 0
		}
		equal(t, []any{node.ID, node.State, node.Runs}, []any{node.ID, state, runs})
	}
	equal(t, len(run.Nodes), len(run.Graph.Nodes))
	equal(t, nodeOf(t, run, "implement").LastPort, new("done"))
	equal(t, nodeOf(t, run, "implement").Outcome, new("Added the flag."))
	equal(t, nodeOf(t, run, "tests").Outcome, new("passed"))
	equal(t, nodeOf(t, run, "gate").Outcome, new("approve"))
	equal(t, nodeOf(t, run, "ok").LastPort, (*string)(nil))
	// A loop nobody entered still says its limit.
	equal(t, nodeOf(t, run, "retry").Iteration, new(uint32(0)))
	equal(t, nodeOf(t, run, "retry").Max, new(uint32(2)))
	equal(t, nodeOf(t, run, "tests").Iteration, (*uint32)(nil))
	f.wantReindexed(id)

	f.wantStatus(id, proto.SessionStatusReview)
	equal(t, f.get(id).Session.Workflow, new("example"))
	listed, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, listed[0].Workflow, new("example"))
}

func TestAFailingCheckLoopsThroughTheFixUntilItPasses(t *testing.T) {
	f, id, lead := example(t)
	lead.prompt()
	lead.answer("Added the flag, untested.")
	// The fix is told what the check said, and which attempt this is.
	equal(t, lead.prompt(), "The checks failed (attempt 1 of 2, exit 3):\nfixed.txt is missing\n\n")
	writeFile(t, lead.params.Cwd, "fixed.txt", "yes")
	lead.answer("Fixed.")
	wantPrefix(t, lead.prompt(), "Review the changes")
	lead.answer("VERDICT: approve")
	question, _ := f.asked(id)
	check(t, f.answer(id, question.ID, "approve"))
	events := f.reviewed(id)

	equal(t, checksIn(t, events), []ranCheck{
		{exampleCheck, proto.ItemStatusFailed, "fixed.txt is missing\n"},
		{exampleCheck, proto.ItemStatusCompleted, ""},
	})
	run := f.run(id)
	equal(t, run.Status, proto.WorkflowStatusSuccess)
	tests := nodeOf(t, run, "tests")
	equal(t, []any{tests.Runs, tests.LastPort}, []any{uint32(2), new("pass")})
	equal(t, nodeOf(t, run, "retry"), proto.WorkflowNodeRun{
		ID: "retry", State: proto.NodeRunStateFinished, Runs: 1, LastPort: new("repeat"),
		Outcome: new("iteration 1 of 2"), Iteration: new(uint32(1)), Max: new(uint32(2)),
	})
	equal(t, run.Taken[1:6], []proto.WorkflowEdge{
		{From: "implement", Port: "done", To: "tests"},
		{From: "tests", Port: "fail", To: "retry"},
		{From: "retry", Port: "repeat", To: "fix"},
		{From: "fix", Port: "done", To: "tests"},
		{From: "tests", Port: "pass", To: "review"},
	})
	// What the first check said is on its node's event too.
	wantLeft(t, events, "tests", [2]string{"fail", core.Excerpt("failed (exit status 3): `" + exampleCheck + "`")}, [2]string{"pass", "passed"})
	f.wantReindexed(id)
}

func wantPrefix(t *testing.T, got, prefix string) {
	t.Helper()
	if !strings.HasPrefix(got, prefix) {
		t.Fatalf("%q does not start with %q", got, prefix)
	}
}

func TestALoopThatIsExhaustedEndsTheRunFailedAndTheSessionInReview(t *testing.T) {
	f, id, lead := example(t)
	lead.prompt()
	lead.answer("Did not fix it.")
	for _, attempt := range []string{"1", "2"} {
		wantPrefix(t, lead.prompt(), "The checks failed (attempt "+attempt+" of 2, exit 3):")
		lead.answer("Still not.")
	}
	events := f.reviewed(id)
	wantFinish(t, events, proto.WorkflowStatusFailed, "reached end node `gave-up`")
	wantSteps(t, lastOf(events, 8),
		"item_completed",
		"workflow_node:tests:finished:fail",
		"workflow_node:retry:started",
		"workflow_node:retry:finished:exhausted",
		"workflow_node:gave-up:started",
		"workflow_node:gave-up:finished",
		"workflow_finished:failed",
		"session_status:review",
	)
	// Never `failed`: that is for an agent that crashed.
	detail := f.get(id)
	equal(t, detail.Session.Status, proto.SessionStatusReview)
	equal(t, detail.Agents[0].Status, proto.AgentStatusIdle)

	run := f.run(id)
	equal(t, run.Status, proto.WorkflowStatusFailed)
	equal(t, run.Reason, new("reached end node `gave-up`"))
	// Entered three times, repeated twice: the count stops at the limit.
	equal(t, nodeOf(t, run, "retry"), proto.WorkflowNodeRun{
		ID: "retry", State: proto.NodeRunStateFinished, Runs: 3, LastPort: new("exhausted"),
		Outcome: new("exhausted after 2"), Iteration: new(uint32(2)), Max: new(uint32(2)),
	})
	equal(t, nodeOf(t, run, "tests").Runs, uint32(3))
	equal(t, nodeOf(t, run, "fix").Runs, uint32(2))
	equal(t, nodeOf(t, run, "gave-up").State, proto.NodeRunStateFinished)
	equal(t, run.Taken[len(run.Taken)-1], proto.WorkflowEdge{From: "retry", Port: "exhausted", To: "gave-up"})
	f.wantReindexed(id)

	// The session is an ordinary one now: a message starts a plain turn.
	f.send(id, "try again")
	equal(t, lead.prompt(), "try again")
	lead.answer("Tried.")
	after := f.until(id, lastSeq(events), proto.SessionStatusReview)
	equal(t, anyLabel(after, func(label string) bool { return strings.HasPrefix(label, "workflow_") }), false)
	equal(t, f.run(id), run)
}

func TestAVerdictPicksThePortAndAnAnswerWithoutOneFailsTheNode(t *testing.T) {
	f, id, lead := example(t)
	lead.prompt()
	writeFile(t, lead.params.Cwd, "fixed.txt", "yes")
	lead.answer("Added.")
	lead.prompt()
	// The last verdict line counts, whatever was said before it.
	lead.answer("VERDICT: approve\nOn second thought:\nverdict: changes")
	// `changes` leads back through the loop to the fix.
	wantPrefix(t, lead.prompt(), "The checks failed (attempt 1 of 2, exit 0):")
	lead.answer("Changed.")
	wantPrefix(t, lead.prompt(), "Review the changes")
	lead.answer("I approve of this.")

	events := f.reviewed(id)
	// `failed` is wired to nothing, and is a failure port.
	wantFinish(t, events, proto.WorkflowStatusFailed, "node `review` left through `failed`, which has no outgoing edge")
	f.wantStatus(id, proto.SessionStatusReview)
	wantLeft(t, events, "review", [2]string{"changes", "changes"}, [2]string{"failed", "no verdict in the answer"})
	run := f.run(id)
	equal(t, nodeOf(t, run, "review").Runs, uint32(2))
	equal(t, nodeOf(t, run, "review").LastPort, new("failed"))
	equal(t, slices.Contains(run.Taken, proto.WorkflowEdge{From: "review", Port: "changes", To: "retry"}), true)
	equal(t, nodeOf(t, run, "gate").State, proto.NodeRunStateIdle)
	f.wantReindexed(id)
}

func TestAGateTakesApproveOrRejectAndItsCommentReachesLaterPrompts(t *testing.T) {
	f, id, lead := example(t)
	lead.prompt()
	writeFile(t, lead.params.Cwd, "fixed.txt", "yes")
	lead.answer("Added.")
	lead.prompt()
	lead.answer("VERDICT: approve")
	question, _ := f.asked(id)

	// Anything but the two answers is refused, and the gate stays open.
	for _, answer := range []string{"maybe", "Approve", "approve it"} {
		err := f.m.AnswerQuestion(f.ctx, id, question.ID, answer, new("why not"))
		refused(t, err, core.Invalid, "a gate is answered with `approve` or `reject`, not with `"+answer+"`")
	}
	f.wantStatus(id, proto.SessionStatusWaiting)
	equal(t, len(f.openQuestions()), 1)

	check(t, f.m.AnswerQuestion(f.ctx, id, question.ID, "reject", new("  Not yet: rename the flag.\nThen ship.  ")))
	equal(t, lead.prompt(), "The reviewer said: Not yet: rename the flag.\nThen ship.")
	refused(t, f.answer(id, question.ID, "approve"), core.Conflict, "")
	lead.answer("Renamed.")

	events := f.reviewed(id)
	// `reject` was wired, so the run went on and ended well.
	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
	wantLeft(t, events, "gate", [2]string{"reject", "reject: Not yet: rename the flag."})
	equal(t, f.run(id).Taken[4:], []proto.WorkflowEdge{
		{From: "gate", Port: "reject", To: "rework"},
		{From: "rework", Port: "done", To: "ok"},
	})
	// Answering took the session from `waiting` back to `running`.
	wantSteps(t, fromStep(t, events, "question_answered:reject:user", 4),
		"question_answered:reject:user",
		"workflow_node:gate:finished:reject",
		"session_status:running",
		"workflow_node:rework:started",
	)
}

func TestAnAskNodeWaitsForTheUserAndHandsTheAnswerOn(t *testing.T) {
	f := newFlow(t, map[string]string{"ask": `
version: 1
name: Ask first
nodes:
  - { id: start, type: start }
  - { id: color, type: ask, question: "Which color for {{task}}?", options: [blue, green] }
  - { id: paint, type: agent, prompt: "Paint it {{nodes.color.answer}}." }
  - { id: done, type: end }
edges:
  - { from: start, to: color }
  - { from: color, to: paint }
  - { from: paint.done, to: done }
`})
	id := f.follow("ask", "the shed")
	question, _ := f.asked(id)
	equal(t, question.Text, "Which color for the shed?")
	equal(t, question.Options, []string{"blue", "green"})
	equal(t, question.Gate, false)
	events := f.log(id)
	wantSteps(t, events,
		"session_status:queued",
		"user_message:the shed",
		"session_status:running",
		"workflow_started:ask",
		"workflow_node:start:started",
		"workflow_node:start:finished:next",
		"workflow_node:color:started",
		"question_asked:Which color for the shed?",
		"session_status:waiting",
	)
	equal(t, events[8].Body, proto.EventBody(&proto.EventSessionStatus{Status: proto.SessionStatusWaiting, Reason: new("question")}))
	// The workflow asks, not an agent: there is none yet.
	equal(t, events[7].AgentID, (*string)(nil))
	equal(t, len(f.get(id).Agents), 0)

	// Free text is an answer like any other; a comment is not for an ask.
	check(t, f.m.AnswerQuestion(f.ctx, id, question.ID, "teal", new("ignored")))
	lead := f.lead()
	equal(t, lead.prompt(), "Paint it teal.")
	lead.answer("Painted.")
	events = f.reviewed(id)
	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
	wantLeft(t, events, "color", [2]string{"answered", "teal"})
	f.wantReindexed(id)
}

const smallFlow = `
version: 1
name: Small
budget_usd: 5
nodes:
  - { id: start, type: start }
  - { id: work, type: agent, prompt: "Do this: {{task}}" }
  - { id: tests, type: check, command: "echo checked" }
  - { id: gate, type: gate, message: "Ship it?" }
  - { id: end, type: end }
edges:
  - { from: start, to: work }
  - { from: work.done, to: tests }
  - { from: tests.pass, to: gate }
  - { from: gate.approve, to: end }
`

func costs(usd float64) agents.Event {
	return agents.Event{Body: &proto.EventUsage{CostUSD: usd, TokensIn: 100, TokensOut: 10}}
}

func TestASmallRunLeavesExactlyTheseEventsAndThisPictureAtEachStep(t *testing.T) {
	f := newFlow(t, map[string]string{"small": smallFlow})
	id := f.follow("small", "the task")
	lead := f.lead()
	equal(t, lead.prompt(), "Do this: the task")

	// Step 1: the first node is at work.
	events := f.untilStep(id, 0, "agent_spawned")
	wantSteps(t, events,
		"session_status:queued",
		"user_message:the task",
		"session_status:running",
		"workflow_started:small",
		"workflow_node:start:started",
		"workflow_node:start:finished:next",
		"workflow_node:work:started",
		"item_completed",
		"agent_spawned",
	)
	started := bodiesOf[*proto.EventWorkflowStarted](events)[0]
	equal(t, []any{started.WorkflowID, started.Name, started.BudgetUSD}, []any{"small", "Small", new(5.0)})
	equal(t, []int{len(started.Graph.Nodes), len(started.Graph.Edges)}, []int{5, 4})
	// The run hangs under the user's message. The node says the line it starts on; the whole prompt
	// follows as text nobody said, caused by the node, and the turn hangs under it.
	equal(t, events[3].ParentID, &events[1].ID)
	equal(t, events[6].Body, proto.EventBody(&proto.EventWorkflowNode{NodeID: "work", Phase: proto.NodePhaseStarted, Outcome: new("Do this: the task")}))
	equal(t, events[6].ParentID, &events[3].ID)
	prompt := events[7].Body.(*proto.EventItemCompleted).Item
	equal(t, prompt.Status, proto.ItemStatusCompleted)
	equal(t, prompt.Content, proto.ItemContent(&proto.ContentText{Text: "Do this: the task"}))
	equal(t, events[7].AgentID, (*string)(nil))
	equal(t, events[7].ParentID, &events[6].ID)
	equal(t, events[8].ParentID, &events[6].ID)

	run := f.run(id)
	equal(t, run.Status, proto.WorkflowStatusRunning)
	equal(t, run.BudgetUSD, new(5.0))
	equal(t, run.Taken, []proto.WorkflowEdge{{From: "start", Port: "next", To: "work"}})
	states := make([]proto.NodeRunState, len(run.Nodes))
	for i, node := range run.Nodes {
		states[i] = node.State
	}
	equal(t, states, []proto.NodeRunState{
		proto.NodeRunStateFinished, proto.NodeRunStateActive, proto.NodeRunStateIdle, proto.NodeRunStateIdle, proto.NodeRunStateIdle,
	})
	equal(t, nodeOf(t, run, "work").Runs, uint32(1))
	equal(t, nodeOf(t, run, "work").LastPort, (*string)(nil))
	f.wantReindexed(id)

	// Step 2: the agent answers, the check runs, the gate opens.
	lead.emit(t, costs(0.25))
	lead.answer("Did it.")
	question, _ := f.asked(id)
	events = f.log(id)
	wantSteps(t, events[9:],
		"usage",
		"item_started",
		"item_completed",
		"agent_status:idle",
		"workflow_node:work:finished:done",
		"workflow_node:tests:started",
		"item_started",
		"item_completed",
		"workflow_node:tests:finished:pass",
		"workflow_node:gate:started",
		"question_asked:Ship it?",
		"session_status:waiting",
	)
	for _, at := range []int{15, 16, 17} {
		equal(t, events[at].ParentID, &events[14].ID)
	}
	equal(t, checksIn(t, events), []ranCheck{{"echo checked", proto.ItemStatusCompleted, "checked\n"}})
	run = f.run(id)
	equal(t, run.Status, proto.WorkflowStatusRunning)
	equal(t, run.CostUSD, 0.25)
	equal(t, nodeOf(t, run, "gate").State, proto.NodeRunStateActive)
	equal(t, nodeOf(t, run, "work").Outcome, new("Did it."))
	equal(t, len(run.Taken), 3)
	f.wantReindexed(id)

	// Step 3: approved, and over.
	check(t, f.m.AnswerQuestion(f.ctx, id, question.ID, "approve", new("go")))
	f.reviewed(id)
	events = f.log(id)
	wantSteps(t, events[21:],
		"question_answered:approve:user",
		"workflow_node:gate:finished:approve",
		"workflow_node:end:started",
		"workflow_node:end:finished",
		"workflow_finished:success",
		"session_status:review",
	)
	wantLeft(t, events, "gate", [2]string{"approve", "approve: go"})
	run = f.run(id)
	equal(t, run.Status, proto.WorkflowStatusSuccess)
	for _, node := range run.Nodes {
		equal(t, node.State, proto.NodeRunStateFinished)
	}
	equal(t, len(run.Taken), 4)
	f.wantReindexed(id)
}

func TestAStepOnAnotherModelRestartsTheLeadAndOneOnAnotherRunnerHandsOver(t *testing.T) {
	f := newFlow(t, map[string]string{"handover": `
version: 1
name: Build, then review elsewhere
nodes:
  - { id: start, type: start }
  - { id: build, type: agent, prompt: "Build it." }
  - { id: bigger, type: agent, prompt: "Polish it.", model: big }
  - { id: review, type: agent, prompt: "Review it.", runner: mock, model: mock-2 }
  - { id: ok, type: end }
edges:
  - { from: start, to: build }
  - { from: build.done, to: bigger }
  - { from: bigger.done, to: review }
  - { from: review.done, to: ok }
`})
	id := f.follow("handover", "Make a flag")
	lead := f.lead()
	lead.prompt()
	lead.answer("Built the flag.")

	// Same runner, another model: the lead starts again with it.
	lead.leaves()
	equal(t, lead.prompt(), "Polish it.")
	equal(t, lead.params.Model, new("big"))
	equal(t, f.get(id).Session.SelectedModel, new("big"))
	lead.answer("Polished.")

	// Another runner: the puppet lead is closed and the mock takes over.
	lead.leaves()
	events := f.reviewed(id)
	handed := slices.DeleteFunc(linesOfCalin(events), func(line string) bool { return !strings.HasPrefix(line, "Handed over") })
	equal(t, handed, []string{
		"Handed over to `puppet` · `big`: workflow step `bigger`.",
		"Handed over to `mock` · `mock-2`: workflow step `review`.",
	})
	var leads [][2]string
	for _, spawned := range bodiesOf[*proto.EventAgentSpawned](events) {
		if spawned.Agent.Role == "lead" {
			leads = append(leads, [2]string{spawned.Agent.Runner, orDash(spawned.Agent.Model)})
		}
	}
	equal(t, leads, [][2]string{{"puppet", "-"}, {"mock", "mock-2"}})
	detail := f.get(id)
	equal(t, detail.Session.Runner, "mock")
	equal(t, detail.Session.Model, new("mock-2"))
	equal(t, detail.Session.SelectedModel, new("mock-2"))
	equal(t, detail.Agents[0].Status, proto.AgentStatusDone)
	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
}

func TestAWorkflowStepThatRunsOutGoesOnWithTheNewLead(t *testing.T) {
	f := newFlow(t, map[string]string{"limited": `
version: 1
name: Build
nodes:
  - { id: start, type: start }
  - { id: build, type: agent, prompt: "Build it." }
  - { id: ok, type: end }
edges:
  - { from: start, to: build }
  - { from: build.done, to: ok }
`})
	f.fallBackOn(proto.RunnerModel{Runner: "mock"})
	id := f.follow("limited", "Make a flag")
	lead := f.lead()
	equal(t, lead.prompt(), "Build it.")
	lead.emit(t, ranOutOfFiveHours(), agents.TurnEnded{})
	lead.leaves()
	events := f.reviewed(id)
	equal(t, slices.Contains(linesOfCalin(events), "`puppet` reached its 5-hour limit; continued on `mock`."), true)
	// The node took the new lead's answer, not the cut turn's.
	took := left(events, "build")
	equal(t, len(took), 1)
	equal(t, took[0][0], "done")
	wantPrefix(t, took[0][1], "Done.")
	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
}

func TestASessionIsOnlyCreatedWithAWorkflowThatExistsAndValidates(t *testing.T) {
	broken := "version: 1\nname: Broken\nnodes:\n  - { id: start, type: start }\nedges: []\n"
	f := newFlow(t, map[string]string{"small": smallFlow, "broken": broken})
	repo := f.repo("api")
	for _, unusable := range []string{"missing", "broken", "Small", "small.yaml"} {
		wanted := onWorkflow(unusable, "do it")
		wanted.Repos = []proto.AttachRepoRequest{attach(repo)}
		_, err := f.m.CreateSession(f.ctx, wanted)
		refused(t, err, core.Invalid, "")
	}
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, len(sessions), 0)
	f.wantNoStart()
	// A refusal does not hold the repo it named.
	check(t, f.m.RemoveRepo(f.ctx, repo.ID))

	// The run keeps the workflow it started with, whatever the file becomes.
	id := f.follow("small", "the task")
	lead := f.lead()
	lead.prompt()
	writeFile(t, f.home, ".calin/workflows/small.yaml", broken)
	lead.answer("Did it.")
	question, _ := f.asked(id)
	equal(t, question.Text, "Ship it?")
	_, err = f.m.CreateSession(f.ctx, onWorkflow("small", "again"))
	refused(t, err, core.Invalid, "")
}

const twoSteps = `
version: 1
name: Two steps
nodes:
  - { id: start, type: start }
  - { id: work, type: agent, prompt: "{{task}}" }
  - { id: gate, type: gate, message: "Go on after {{nodes.work.summary}}?" }
  - { id: more, type: agent, prompt: "Go on from: {{nodes.work.summary}}" }
  - { id: end, type: end }
edges:
  - { from: start, to: work }
  - { from: work.done, to: gate }
  - { from: gate.approve, to: more }
  - { from: more.done, to: end }
`

func TestARunWaitsForASlotLikeAnySessionAndGivesItBackAtAGate(t *testing.T) {
	f := newFlow(t, map[string]string{"steps": twoSteps})
	f.configure(proto.Settings{HomeRepo: &f.home, MaxParallel: new(uint32(1))})
	a := f.follow("steps", "a")
	leadA, leadB := f.lead(), f.lead()
	leadA.prompt()

	// No slot: the run has not started, and nothing of it is on record.
	b := f.follow("steps", "b")
	wantSteps(t, f.log(b), "session_status:queued", "user_message:b")
	_, err := f.m.WorkflowRun(f.ctx, b)
	refused(t, err, core.Missing, "")

	// `a` waits at its gate, which frees its slot for `b`'s run.
	leadA.answer("A is done.")
	question, seq := f.asked(a)
	equal(t, leadB.prompt(), "b")
	wantSteps(t, f.untilStep(b, 2, "workflow_node:work:started"),
		"session_status:running",
		"workflow_started:steps",
		"workflow_node:start:started",
		"workflow_node:start:finished:next",
		"workflow_node:work:started",
	)

	// Approved, but the next node is work and the slot is taken.
	check(t, f.answer(a, question.ID, "approve"))
	queued := f.until(a, seq, proto.SessionStatusQueued)
	wantSteps(t, queued,
		"question_answered:approve:user",
		"workflow_node:gate:finished:approve",
		"session_status:queued",
	)
	leadA.wantNoInput(t)
	run := f.run(a)
	equal(t, run.Status, proto.WorkflowStatusRunning)
	equal(t, nodeOf(t, run, "more").State, proto.NodeRunStateIdle)

	// `b` reaches its own gate, and `a` goes on.
	leadB.answer("B is done.")
	equal(t, leadA.prompt(), "Go on from: A is done.")
	wantSteps(t, f.untilStep(a, lastSeq(queued), "workflow_node:more:started"),
		"session_status:running", "workflow_node:more:started")
	f.wantStatus(b, proto.SessionStatusWaiting)
}

func TestMoneyIsSaidToTheCentOrAsExactlyAsItIsKnown(t *testing.T) {
	for amount, want := range map[float64]string{
		5: "$5.00", 0.5: "$0.50", 0.0125: "$0.0125", 0.025: "$0.025", 12.3456789: "$12.3457",
	} {
		equal(t, dollars(amount), want)
	}
}

func TestAnAgentsAnswerBecomesAPortAndOutputs(t *testing.T) {
	verdicts := []string{"approve", "changes"}
	for _, one := range []struct {
		verdicts      []string
		said          string
		port, outcome string
		outputs       map[string]string
	}{
		{nil, "Did it.\nAll of it.", "done", "Did it.", map[string]string{"summary": "Did it.\nAll of it."}},
		// An agent that said nothing is done all the same.
		{nil, "", "done", "-", map[string]string{"summary": ""}},
		{verdicts, "Fine.\nVERDICT: approve", "approve", "approve", map[string]string{"summary": "Fine.\nVERDICT: approve", "verdict": "approve"}},
		{verdicts, "Fine, I think.", "failed", "no verdict in the answer", map[string]string{"summary": "Fine, I think.", "verdict": ""}},
	} {
		done := agentResult("work", one.verdicts, one.said)
		equal(t, []string{done.result.Port, orDash(done.outcome)}, []string{one.port, one.outcome})
		equal(t, done.result.Outputs, one.outputs)
	}
}
