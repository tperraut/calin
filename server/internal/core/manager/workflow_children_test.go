package manager

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/proto"
	"calin/internal/workflow"
)

const freshFlow = `
version: 1
name: Fresh review
nodes:
  - { id: start, type: start }
  - { id: implement, type: agent, prompt: "{{task}}" }
  - { id: review, type: agent, fresh: true, prompt: "Review the branch.", verdicts: [approve, changes] }
  - { id: polish, type: agent, prompt: "The review said: {{nodes.review.summary}}" }
  - { id: ok, type: end }
  - { id: redo, type: end, status: failed }
edges:
  - { from: start, to: implement }
  - { from: implement.done, to: review }
  - { from: review.approve, to: polish }
  - { from: review.changes, to: redo }
  - { from: polish.done, to: ok }
`

const (
	stoppedChild   = "This child session was stopped before it finished. It did not report."
	restartedChild = "This child session failed: server restarted. It did not report."
)

// report makes a child's agent say text and end its turn.
func (p *played) report(text string) {
	p.f.t.Helper()
	p.say("report", text)
	p.emit(p.f.t, agents.TurnEnded{})
}

// freshReview is a run at its fresh agent, whose own turn is under way.
func freshReview(t *testing.T) (*flow, string, *leadPlayer, *played) {
	t.Helper()
	f := newFlow(t, map[string]string{"fresh": freshFlow})
	id := f.follow("fresh", "Add a flag")
	lead := f.lead()
	lead.prompt()
	lead.answer("Added.")
	return f, id, lead, f.play()
}

func (f *flow) branchOf(id, repo string) string {
	f.t.Helper()
	return *f.repoNamed(id, repo).Branch
}

func TestAFreshAgentRunsInAChildSessionWhoseReportIsTheNodesResult(t *testing.T) {
	f := newFlow(t, map[string]string{"fresh": freshFlow})
	id := f.follow("fresh", "Add a flag", f.repo("api"))
	lead := f.lead()
	lead.prompt()
	worktree := lead.params.Cwd
	writeFile(t, worktree, "flag.txt", "on\n")
	runGit(t, worktree, "add", "-A")
	runGit(t, worktree, "commit", "-q", "-m", "Add the flag")
	commit := runGit(t, worktree, "rev-parse", "HEAD")
	lead.answer("Added the flag.")

	// The review is a child session: forked from the lead's commit, told the node's prompt as its
	// brief.
	child := f.play()
	brief := "\n\nReview the branch.\n\n" + workflow.VerdictInstruction([]string{"approve", "changes"})
	equal(t, strings.HasSuffix(child.params.Prompt, brief), true)
	session := f.get(child.id).Session
	equal(t, session.ParentSessionID, &id)
	equal(t, session.Title, "review")
	equal(t, session.Workflow, (*string)(nil))
	equal(t, runGit(t, f.repoNamed(child.id, "api").Path, "rev-parse", "HEAD"), commit)
	branch := f.branchOf(child.id, "api")
	f.wantStatus(id, proto.SessionStatusRunning)

	child.report("Reads well.\nVERDICT: approve")
	// The lead gets the next node's prompt, never a turn for the report, and is told first where the
	// child's work is.
	equal(t, lead.prompt(), "[Calin] The workflow step `review` ran in child sessions, each on branches of its own:\n"+
		"- review: api on branch `"+branch+"`\n"+
		"Bring a branch in with `git merge <branch>` from your worktree of that repository.\n\n"+
		"The review said: Reads well.\nVERDICT: approve")
	lead.answer("Polished.")
	events := f.reviewed(id)
	lead.wantNoInput(t)

	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
	wantLeft(t, events, "review", [2]string{"approve", "approve"})
	reviewed := fromStep(t, events, "workflow_node:review:started", 6)
	wantSteps(t, reviewed,
		"workflow_node:review:started",
		"message_sent:dispatch",
		"message_received:report",
		"workflow_node:review:finished:approve",
		"workflow_node:polish:started",
		"item_completed",
	)
	equal(t, reviewed[1].ParentID, &reviewed[0].ID)
	// The transcript keeps the node's own prompt, without the note.
	equal(t, reviewed[5].Body.(*proto.EventItemCompleted).Item.Content,
		proto.ItemContent(&proto.ContentText{Text: "The review said: Reads well.\nVERDICT: approve"}))
	// Two turns of the lead, one per node of its own.
	turns := slices.DeleteFunc(labels(events), func(label string) bool { return label != "agent_status:idle" })
	equal(t, len(turns), 2)
	f.wantReindexed(id)
}

func TestAFreshAgentThatFailsTakesTheFailedPort(t *testing.T) {
	f, id, lead, child := freshReview(t)
	child.say("said", "VERDICT: approve")
	child.emit(t, agents.Exited{Error: new("out of memory")})

	events := f.reviewed(id)
	// Its verdict does not count: the child failed.
	wantFinish(t, events, proto.WorkflowStatusFailed, "node `review` left through `failed`, which has no outgoing edge")
	wantLeft(t, events, "review", [2]string{"failed", "This child session failed: out of memory."})
	f.wantStatus(child.id, proto.SessionStatusFailed)
	f.wantStatus(id, proto.SessionStatusReview)
	lead.wantNoInput(t)
}

func TestAFreshAgentThatIsStoppedTakesTheFailedPortWithWhatHappened(t *testing.T) {
	f, id, lead, child := freshReview(t)
	f.stopObeyed(child.id, child)

	events := f.reviewed(id)
	wantLeft(t, events, "review", [2]string{"failed", stoppedChild})
	wantFinish(t, events, proto.WorkflowStatusFailed, "node `review` left through `failed`, which has no outgoing edge")
	// One report on each side, and the lead gets no turn for it.
	sent := sentIn(f.log(child.id))
	equal(t, len(sent), 1)
	equal(t, sent[0].message.Body, stoppedChild)
	equal(t, len(receivedIn(events)), 1)
	lead.wantNoInput(t)
}

const parallelFlow = `
version: 1
name: Split the work
nodes:
  - { id: start, type: start }
  - id: split
    type: parallel
    branches:
      - { id: docs, prompt: "Write the docs for {{task}}." }
      - { id: tests, prompt: "Write the tests for {{task}}.", repos: [api] }
  - { id: merge, type: agent, prompt: "Merge:\n{{nodes.split.summary}}" }
  - { id: ok, type: end }
  - { id: lost, type: agent, prompt: "A branch failed:\n{{nodes.split.summary}}" }
edges:
  - { from: start, to: split }
  - { from: split.done, to: merge }
  - { from: split.failed, to: lost }
  - { from: merge.done, to: ok }
  - { from: lost.done, to: ok }
`

// branches are the two children of `split`, whichever started first.
func (f *flow) branches() (docs, tests *played) {
	f.t.Helper()
	one, other := f.play(), f.play()
	if strings.Contains(one.params.Prompt, "Write the docs") {
		return one, other
	}
	return other, one
}

func TestAParallelNodeWaitsForEveryChildAndJoinsTheirReports(t *testing.T) {
	f := newFlow(t, map[string]string{"parallel": parallelFlow})
	id := f.follow("parallel", "the flag", f.repo("api"), f.repo("web"))

	// No lead yet: the run starts with the children, whose agents start as their repos get ready.
	docs, tests := f.branches()
	equal(t, strings.HasSuffix(docs.params.Prompt, "Write the docs for the flag."), true)
	equal(t, strings.HasSuffix(tests.params.Prompt, "Write the tests for the flag."), true)
	equal(t, f.get(docs.id).Session.Title, "split: docs")
	equal(t, f.get(tests.id).Session.Title, "split: tests")
	// Every `write` repo by default, the named ones otherwise.
	equal(t, repoNames(f.get(docs.id)), []string{"api", "web"})
	equal(t, repoNames(f.get(tests.id)), []string{"api"})
	equal(t, len(f.get(id).Agents), 0)

	// One report is not enough.
	tests.report("Tests written.")
	f.untilStep(id, 0, "message_received:report")
	equal(t, nodeOf(t, f.run(id), "split").State, proto.NodeRunStateActive)
	f.wantStatus(id, proto.SessionStatusRunning)
	docs.report("Docs written.\n")

	lead := f.lead()
	// Each report under its branch id, in the order of the file.
	equal(t, lead.prompt(), fmt.Sprintf("[Calin] The workflow step `split` ran in child sessions, each on branches of its own:\n"+
		"- docs: api on branch `%s`, web on branch `%s`\n"+
		"- tests: api on branch `%s`\n"+
		"Bring a branch in with `git merge <branch>` from your worktree of that repository.\n\n"+
		"Merge:\n## docs\n\nDocs written.\n\n## tests\n\nTests written.",
		f.branchOf(docs.id, "api"), f.branchOf(docs.id, "web"), f.branchOf(tests.id, "api")))
	lead.answer("Merged.")
	events := f.reviewed(id)
	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
	wantLeft(t, events, "split", [2]string{"done", "2 branches done"})
	split := fromStep(t, events, "workflow_node:split:started", 6)
	wantSteps(t, split,
		"workflow_node:split:started",
		"message_sent:dispatch",
		"message_sent:dispatch",
		"message_received:report",
		"message_received:report",
		"workflow_node:split:finished:done",
	)
	// The dispatches are made in the name of the lead that starts later.
	equal(t, split[1].Body.(*proto.EventMessageSent).Message.FromAgentID, &f.get(id).Agents[0].ID)
	f.wantReindexed(id)

	// A child that reports again later is on record, and starts nothing.
	f.send(docs.id, "one more thing")
	equal(t, docs.message(), "one more thing")
	docs.report("Done as well.")
	f.untilStep(id, lastSeq(events), "message_received:report")
	f.stepOver(id)
	lead.wantNoInput(t)
	f.wantStatus(id, proto.SessionStatusReview)
}

func repoNames(detail *proto.SessionDetail) []string {
	names := make([]string, len(detail.Repos))
	for i, repo := range detail.Repos {
		names[i] = repo.Name
	}
	return names
}

func TestAParallelNodeFailsWhenOneChildFailsOrIsStopped(t *testing.T) {
	f := newFlow(t, map[string]string{"parallel": parallelFlow})
	id := f.follow("parallel", "the flag", f.repo("api"))
	docs, tests := f.branches()
	docs.report("Docs written.")
	// A stopped child never reports; the node is told all the same.
	f.stopObeyed(tests.id, tests)

	lead := f.lead()
	lost := lead.prompt()
	equal(t, strings.HasSuffix(lost, "A branch failed:\n## docs\n\nDocs written.\n\n## tests\n\n"+stoppedChild), true)
	equal(t, strings.Contains(lost, "- tests (failed): api on branch"), true)
	lead.answer("Noted.")
	events := f.reviewed(id)
	wantLeft(t, events, "split", [2]string{"failed", "failed: tests: " + stoppedChild})
	// `failed` was wired, and what it led to ended well.
	wantFinish(t, events, proto.WorkflowStatusSuccess, "")
}

func TestABranchThatCannotBeDispatchedFailsTheNodeAndStopsTheOthers(t *testing.T) {
	f := newFlow(t, map[string]string{"parallel": strings.Replace(parallelFlow, "repos: [api]", "repos: [gone]", 1)})
	id := f.follow("parallel", "the flag", f.repo("api"))
	var docs *played
	lead := f.lead()
	// The child that did start is stopped, maybe before its agent is there.
	for lead.puppetAgent == nil {
		agent := f.agent()
		if agent.params.SessionID == id {
			lead.puppetAgent = agent
		} else {
			docs = &played{puppetAgent: agent, f: f.fixture, id: agent.params.SessionID}
			docs.obeyStop(t)
		}
	}
	why := left(f.log(id), "split")
	equal(t, len(why), 1)
	equal(t, why[0][0], "failed")
	wantPrefix(t, why[0][1], "could not dispatch tests: ")
	equal(t, strings.Contains(lead.params.Prompt, "A branch failed:\ncould not dispatch tests: "), true)
	children, err := f.m.List(f.ctx)
	check(t, err)
	for _, child := range children {
		if child.ID != id {
			f.until(child.ID, 0, proto.SessionStatusCancelled)
		}
	}
	lead.answer("Noted.")
	wantFinish(t, f.reviewed(id), proto.WorkflowStatusSuccess, "")
}

// wantRestartedChild checks a child's own end after a restart: failed, then its report.
func (f *flow) wantRestartedChild(id string) {
	f.t.Helper()
	events := f.untilStep(id, 0, "message_sent:report")
	wantSteps(f.t, lastOf(events, 2), "session_status:failed", "message_sent:report")
	sent := sentIn(events)
	equal(f.t, len(sent), 1)
	equal(f.t, sent[0].message.Body, restartedChild)
}

func TestAFreshAgentCutShortByARestartReportsAndTheLeadHearsOfItLater(t *testing.T) {
	f, id, _, child := freshReview(t)
	f.untilStep(child.id, 0, "agent_spawned")
	before := f.head(id)
	f = f.crashed()

	f.wantRestartedChild(child.id)
	events := f.until(id, before, proto.SessionStatusFailed)
	// The report is on record first; the run is not resumed, so the node ends where the restart cut
	// it.
	wantSteps(t, events,
		"message_received:report",
		"workflow_node:review:finished",
		"workflow_finished:failed",
		"agent_status:failed",
		"session_status:failed",
	)
	equal(t, receivedIn(events)[0].message.Body, restartedChild)
	equal(t, nodeOf(t, f.run(id), "review").Outcome, new("stopped: server restarted"))

	// Continued, the lead is told before anything else, and only once.
	f.send(id, "go on")
	lead := f.lead()
	equal(t, lead.prompt(), "[Calin] Report from child session \"review\" (failed)\n\n"+restartedChild+"\n\n\ngo on")
	lead.answer("Went on.")
	f.reviewed(id)
	f.send(id, "more")
	equal(t, lead.prompt(), "more")
}

func TestAParallelBranchCutShortByARestartReportsAndTheLeadHearsOfBoth(t *testing.T) {
	f := newFlow(t, map[string]string{"parallel": parallelFlow})
	id := f.follow("parallel", "the flag", f.repo("api"))
	docs, tests := f.branches()
	tests.report("Tests written.")
	f.untilStep(id, 0, "message_received:report")
	f.untilStep(docs.id, 0, "agent_spawned")
	f.stepOver(tests.id)
	before := f.head(id)
	f = f.crashed()

	// The branch that had reported is left as it was.
	f.wantRestartedChild(docs.id)
	f.wantStatus(tests.id, proto.SessionStatusReview)
	wantSteps(t, f.until(id, before, proto.SessionStatusFailed),
		"message_received:report",
		"workflow_node:split:finished",
		"workflow_finished:failed",
		"session_status:failed",
	)

	// No lead ever ran: when one starts, it hears of both branches.
	f.send(id, "go on")
	prompt := f.lead().prompt()
	wantPrefix(t, prompt, "[Calin] Report from child session \"split: tests\" (review)\n\nTests written.\n")
	equal(t, strings.Contains(prompt, "[Calin] Report from child session \"split: docs\" (failed)\n\n"+restartedChild+"\n"), true)
	equal(t, strings.HasSuffix(prompt, "the flag\n\ngo on"), true)
}

func TestAMessageSentDuringARunThatFailsWaitsForTheUsersNextOne(t *testing.T) {
	f, id, lead, child := freshReview(t)
	// The lead is not started for it: the review is a child's work.
	f.send(id, "how is it going?")
	child.report("VERDICT: changes")
	events := f.reviewed(id)
	wantFinish(t, events, proto.WorkflowStatusFailed, "reached end node `redo`")
	f.stepOver(id)
	// After a run that failed, what waited goes with the user's next message.
	lead.wantNoInput(t)
	f.send(id, "well?")
	equal(t, strings.Contains(lead.prompt(), "how is it going?"), true)
}
