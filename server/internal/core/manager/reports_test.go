package manager

import (
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

func (f *fixture) report(from *played, summary string) {
	f.t.Helper()
	check(f.t, f.m.AgentReport(f.ctx, from.ref, summary))
}

func branchOf(t *testing.T, dir string) string {
	t.Helper()
	return runGit(t, dir, "rev-parse", "--abbrev-ref", "HEAD")
}

func TestAChildReportsEachTimeItComesToRestAndTheParentTakesATurnOnIt(t *testing.T) {
	f := newTree(t)
	root := f.root
	child := f.dispatch("Write the docs")
	root.endLastTurn()
	dispatchID := sentIn(f.log(root.id))[0].message.ID

	// The child commits its work, says what it did, and ends its turn.
	dir := f.repoNamed(child.id, "api").Path
	commitFile(t, dir, "docs.md", "docs")
	branch := branchOf(t, dir)
	child.say("t1", "All done here.")
	// Only a child has somebody to report to.
	refused(t, f.m.AgentReport(f.ctx, root.ref, "to whom?"), core.Conflict, "")
	refused(t, f.m.AgentReport(f.ctx, child.ref, "  "), core.Invalid, "")
	f.report(child, "Added the docs page.\nTests pass.")
	f.untilLabel(child.id, 0, "item_completed")
	rootBefore, childBefore := f.head(root.id), f.head(child.id)
	child.emit(t, agents.TurnEnded{})

	handed := root.message()
	startsWith(t, handed, "[Calin] Report from child session \"Write the docs\" (review)\n\nAdded the docs page.\nTests pass.\n")
	endsWith(t, handed, "- api: branch `"+branch+"`, 1 commit ahead of its base. Bring it in with `git merge "+branch+"` from your worktree of api.\n")

	childEvents := f.untilLabel(child.id, childBefore, "message_sent:report")
	// The commit was made through the shell: the turn's end finds it.
	wantLabels(t, childEvents, "agent_status:idle", "file_changed:create", "session_status:review", "message_sent:report")
	equal(t, childEvents[1].ParentID, &childEvents[0].ID)
	equal(t, childEvents[1].Body.(*proto.EventFileChanged).Path, "docs.md")
	sent := sentIn(childEvents)[0]
	equal(t, sent.event.AgentID, &child.ref.AgentID)
	equal(t, sent.message, proto.AgentMessage{
		ID: sent.message.ID, Kind: proto.MessageKindReport, Body: "Added the docs page.\nTests pass.",
		InReplyTo: &dispatchID, TS: sent.message.TS,
		FromSessionID: child.id, FromAgentID: &child.ref.AgentID, ToSessionID: root.id, ToAgentID: &root.ref.AgentID,
	})

	// The parent was idle in review: the report starts its next turn, and no user message is made up
	// for it.
	rootEvents := f.untilLabel(root.id, rootBefore, "agent_status:running")
	wantLabels(t, rootEvents, "message_received:report", "session_status:running", "agent_status:running")
	got := receivedIn(rootEvents)[0]
	equal(t, got.message, sent.message)
	equal(t, got.event.ParentID, &sent.event.ID)
	equal(t, rootEvents[2].ParentID, &got.event.ID)
	f.wantStatus(root.id, proto.SessionStatusRunning)
	root.endTurn()

	// The child goes on, and reports again when it rests again: this time with its last words, since
	// it called no `report`.
	rootBefore = f.head(root.id)
	f.send(child.id, "one more thing")
	equal(t, child.message(), "one more thing")
	commitFile(t, dir, "more.md", "more")
	child.say("t2", "Second pass done.")
	child.emit(t, agents.TurnEnded{})
	handed = root.message()
	startsWith(t, handed, "[Calin] Report from child session \"Write the docs\" (review)\n\nSecond pass done.\n")
	contains(t, handed, "2 commits ahead of its base")
	reports := receivedIn(f.untilLabel(root.id, rootBefore, "agent_status:running"))
	equal(t, len(reports), 1)
	equal(t, reports[0].message.Body, "Second pass done.")
	equal(t, reports[0].message.ID != sent.message.ID, true)
	root.endTurn()
	f.wantReportsDrawn(child)
}

func TestAReportFromAChildAtRestReachesItsParentOnce(t *testing.T) {
	f := newTree(t)
	root := f.root
	child := f.dispatch("Fix the findings")
	root.endLastTurn()
	dir := f.repoNamed(child.id, "api").Path
	branch := branchOf(t, dir)

	child.say("t1", "The checks run in the background.")
	child.endLastTurn()
	contains(t, root.message(), "The checks run in the background.")
	root.endLastTurn()

	// Its background command ends: the agent goes on by itself, with no turn Calin began.
	commitFile(t, dir, "fix.md", "fixed")
	rootBefore, childBefore := f.head(root.id), f.head(child.id)
	f.report(child, "All findings are fixed.")
	wantLabels(t, f.untilLabel(child.id, childBefore, "message_sent:report"), "message_sent:report")
	handed := root.message()
	startsWith(t, handed, "[Calin] Report from child session \"Fix the findings\" (review)\n\nAll findings are fixed.\n")
	contains(t, handed, "- api: branch `"+branch+"`, 1 commit ahead of its base.")
	equal(t, len(receivedIn(f.untilLabel(root.id, rootBefore, "agent_status:running"))), 1)
	root.endLastTurn()

	child.say("t2", "Nothing else to do.")
	child.emit(t, agents.TurnEnded{})
	f.stepOver(child.id)
	f.stepOver(root.id)
	root.wantNoInput(t)
	equal(t, len(receivedIn(f.log(root.id))), 2)

	f.send(child.id, "one more thing")
	child.message()
	child.say("t3", "Done with that too.")
	child.endLastTurn()
	contains(t, root.message(), "Done with that too.")
}

func TestWhatAnArchivedChildReportsWakesNobody(t *testing.T) {
	f := newTree(t)
	child := f.dispatch("Leave a command behind")
	child.emit(t, agents.SubagentStart{Key: "s1", Role: agents.CommandRole, Description: "sleep 600"})
	child.endLastTurn()
	f.root.hearsReport()
	check(t, f.m.SetArchived(f.ctx, child.id, true))
	f.stepOver(child.id)
	before := f.head(f.root.id)

	refused(t, f.m.AgentReport(f.ctx, child.ref, "The command ended."), core.Conflict, "")
	f.stepOver(f.root.id)
	f.root.wantNoInput(t)
	equal(t, f.head(f.root.id), before)

	check(t, f.m.SetArchived(f.ctx, child.id, false))
	f.send(child.id, "go on")
	child.message()
	child.say("t1", "A new result.")
	child.endLastTurn()
	contains(t, f.root.message(), "A new result.")
}

// wantReportsDrawn checks that the graph and the timeline tell of a child that was dispatched and
// reported twice.
func (f *tree) wantReportsDrawn(child *played) {
	t := f.t
	t.Helper()
	lead, childLead := f.root.ref.AgentID, child.ref.AgentID
	graph := f.graph(child.id)
	equal(t, graph.RootSessionID, f.root.id)
	equal(t, edgeCount(graph, "dispatched:agent:"+lead+":agent:"+childLead), uint32(1))
	equal(t, edgeCount(graph, "report:agent:"+childLead+":agent:"+lead), uint32(2))
	node := nodeByID(t, graph, "agent:"+childLead)
	equal(t, node.ParentID, new("agent:"+lead))
	equal(t, node.SessionStatus, new(proto.SessionStatusReview))
	equal(t, node.Label, "Write the docs")
	repos := 0
	for _, node := range graph.Nodes {
		if node.RepoID != nil {
			repos++
		}
	}
	equal(t, repos, 1)
	timeline := f.timeline(f.root.id)
	equal(t, lanesOf(timeline), []string{lead, childLead})
	equal(t, arrowsOf(timeline), []proto.EdgeKind{proto.EdgeKindDispatched, proto.EdgeKindReport, proto.EdgeKindReport})
	// Three turns of the parent: the prompt and the two reports.
	var turns []string
	for _, span := range timeline.Lanes[0].Spans {
		turns = append(turns, span.Title)
	}
	equal(t, turns, []string{"start", "Added the docs page.", "Second pass done."})
}

func TestAFailedChildReportsAndABusyParentGetsItAfterItsTurn(t *testing.T) {
	f := newTree(t)
	root := f.root
	child := f.dispatch("Risky")
	rootBefore := f.head(root.id)
	child.say("t1", "Half of it works.")
	child.emit(t, exitedWith("the agent crashed"))
	childEvents := f.untilLabel(child.id, 0, "message_sent:report")
	wantLabels(t, childEvents[len(childEvents)-4:],
		"error:the agent crashed", "agent_status:failed", "session_status:failed", "message_sent:report")
	equal(t, sentIn(childEvents)[0].message.Body,
		"This child session failed: the agent crashed.\n\nBefore that, it said:\n\nHalf of it works.")

	// The parent is in the middle of its turn: the report is on record, and waits.
	wantLabels(t, f.untilLabel(root.id, rootBefore, "message_received:report"), "message_received:report")
	f.stepOver(root.id)
	root.wantNoInput(t)
	f.wantStatus(root.id, proto.SessionStatusRunning)

	rootBefore = f.head(root.id)
	root.emit(t, agents.TurnEnded{})
	handed := root.message()
	startsWith(t, handed, "[Calin] Report from child session \"Risky\" (failed)\n\n")
	contains(t, handed, "This child session failed: the agent crashed.", "no commits ahead of its base, so there is nothing to merge")
	// One turn ended and the next began, without the session leaving `running`.
	rootEvents := f.untilLabel(root.id, rootBefore, "agent_status:running")
	wantLabels(t, rootEvents, "agent_status:idle", "agent_status:running")
	equal(t, rootEvents[1].ParentID, &receivedIn(f.log(root.id))[0].event.ID)
}

func TestAReportForAParentThatIsOverIsRecordedAndStartsNothing(t *testing.T) {
	f := newTree(t)
	root := f.root
	child := f.dispatch("Late")
	// The parent's agent dies. Its child is not stopped by that.
	root.emit(t, exitedWith("gone"))
	f.until(root.id, 0, proto.SessionStatusFailed)
	f.wantStatus(child.id, proto.SessionStatusRunning)

	f.stepOver(root.id)
	rootBefore := f.head(root.id)
	child.say("t1", "Finished anyway.")
	child.emit(t, agents.TurnEnded{})
	rootEvents := f.untilLabel(root.id, rootBefore, "message_received:report")
	wantLabels(t, rootEvents, "message_received:report")
	equal(t, receivedIn(rootEvents)[0].message.Body, "Finished anyway.")
	// Nothing follows: no turn, no agent.
	f.stepOver(root.id)
	equal(t, f.head(root.id), rootBefore+1)
	f.wantStatus(root.id, proto.SessionStatusFailed)
	f.wantNoStart()
}

func TestAChildTheUserStopsTellsItsParentOnceAndOneAtRestSaysNothingMore(t *testing.T) {
	f := newTree(t)
	root := f.root
	child, rested := f.dispatch("Stoppable"), f.dispatch("Rested")
	root.endLastTurn()
	dir := f.repoNamed(child.id, "api").Path
	commitFile(t, dir, "half.md", "half of it")
	branch := branchOf(t, dir)

	// Stopped by the user in the middle of its turn: the parent is told what happened, with where the
	// partial work is.
	rootBefore := f.head(root.id)
	f.stopObeyed(child.id, child)
	handed := root.message()
	startsWith(t, handed, "[Calin] Report from child session \"Stoppable\" (cancelled)\n\n"+
		"This child session was stopped before it finished. It did not report.\n")
	contains(t, handed, "- api: branch `"+branch+"`, 1 commit ahead of its base.")
	childEvents := f.log(child.id)
	wantLabels(t, childEvents[len(childEvents)-2:], "session_status:cancelled", "message_sent:report")
	equal(t, len(sentIn(childEvents)), 1)
	wantLabels(t, f.untilLabel(root.id, rootBefore, "agent_status:running"),
		"message_received:report", "session_status:running", "agent_status:running")
	root.endTurn()

	// A child that already reported from its rest says nothing more when it is stopped there.
	rested.emit(t, agents.TurnEnded{})
	root.message()
	root.endLastTurn()
	f.stepOver(rested.id)
	rootBefore, restedBefore := f.head(root.id), f.head(rested.id)
	f.stopObeyed(rested.id, rested)
	f.stepOver(rested.id)
	wantLabels(t, f.log(rested.id)[restedBefore:], "agent_status:stopped", "session_status:cancelled")
	// A report would have been posted to the parent before the stop was answered.
	f.stepOver(root.id)
	equal(t, f.head(root.id), rootBefore)
	root.wantNoInput(t)
	equal(t, len(receivedIn(f.log(root.id))), 2)
}

func TestAChildARestartFailsReportsAndItsParentGetsItWhenContinued(t *testing.T) {
	started := newTree(t)
	child := started.dispatch("Long job")
	rootID := started.root.id
	branch := *started.repoNamed(child.id, "api").Branch
	// The parent waits in review for the report; the child is at work.
	started.root.endLastTurn()
	rootBefore, childBefore := started.head(rootID), started.head(child.id)

	f := started.restart(options{})
	tail := f.log(child.id)[childBefore:]
	wantLabels(t, tail, "agent_status:failed", "session_status:failed", "message_sent:report")
	sent := sentIn(tail)[0]
	equal(t, sent.event.ParentID, &tail[1].ID)
	equal(t, sent.message.Body, "This child session failed: server restarted. It did not report.")
	equal(t, sent.message.Kind, proto.MessageKindReport)
	equal(t, sent.message.ToSessionID, rootID)
	// The parent was not cut short; the report is on record and waits.
	rootTail := f.log(rootID)[rootBefore:]
	wantLabels(t, rootTail, "message_received:report")
	equal(t, receivedIn(rootTail)[0].message, sent.message)
	equal(t, rootTail[0].ParentID, &sent.event.ID)
	f.wantStatus(rootID, proto.SessionStatusReview)
	f.wantNoStart()

	// Continued, its agent is handed the report before the message, once.
	f.send(rootID, "What now?")
	root := f.play()
	startsWith(t, root.params.Prompt, "[Calin] Report from child session \"Long job\" (failed)\n\n"+
		"This child session failed: server restarted. It did not report.\n")
	contains(t, root.params.Prompt, "- api: branch `"+branch+"`, no commits ahead")
	endsWith(t, root.params.Prompt, "\n\nWhat now?")
	root.endTurn()
	f.send(rootID, "And then?")
	equal(t, root.message(), "And then?")
}

func TestRetryAfterRestartGivesAChildItsOriginalBriefAndReportsAgain(t *testing.T) {
	f, child, brief, before := restartFailedChild(t, func(f *fixture, id string) error {
		return f.m.ResumeOn(f.ctx, id, proto.ResumeRequest{Runner: new("broken")})
	})
	endsWith(t, child.params.Prompt, "Check the health endpoint.")
	events := f.untilLabel(child.id, 0, "agent_spawned")
	equal(t, events[len(events)-1].ParentID, &brief.ID)
	f.wantHealthyReport(child, before)
}

func TestAFollowUpAfterAFailedStartPreservesTheChildBrief(t *testing.T) {
	f, child, _, before := restartFailedChild(t, func(f *fixture, id string) error {
		return f.message(id, "Also check the timeout.")
	})
	endsWith(t, child.params.Prompt, "Check the health endpoint.\n\nAlso check the timeout.")
	f.wantHealthyReport(child, before)
}

// restartFailedChild is a server on which the runner of a child that could not be started works, the
// child's agent once goOn went on with it, the event of the child's brief, and how many events its
// parent had before the restart.
func restartFailedChild(t *testing.T, goOn func(f *fixture, id string) error) (*fixture, *played, *proto.Event, uint64) {
	t.Helper()
	tree := newTree(t)
	dispatched, err := tree.m.AgentDispatch(tree.ctx, tree.root.ref, "Check API", "Check the health endpoint.", nil, ChildSpec{Runner: new("broken")})
	check(t, err)
	id := dispatched.Session.ID
	brief := receivedIn(tree.untilLabel(id, 0, "message_sent:report"))[0]
	cwd := tree.repoNamed(id, "api").Path
	equal(t, len(tree.get(id).Agents), 0)
	tree.untilLabel(tree.root.id, 0, "message_received:report")
	before := tree.head(tree.root.id)

	starts := make(chan *puppetAgent, 1)
	f := tree.restartTree(options{noPuppets: true, runners: []agents.Runner{puppet{id: "broken", starts: starts}}})
	f.starts = starts
	check(t, goOn(f, id))
	child := f.play()
	equal(t, child.id, id)
	equal(t, child.params.Cwd, cwd)
	equal(t, &child.ref.AgentID, brief.message.ToAgentID)
	startsWith(t, child.params.Prompt, `[Calin] Brief from the session that dispatched you ("start").`)
	return f, child, brief.event, before
}

// wantHealthyReport ends the child's turn on a word that its parent gets as its next report after
// before.
func (f *fixture) wantHealthyReport(child *played, before uint64) {
	t := f.t
	t.Helper()
	rootID := *f.get(child.id).Session.ParentSessionID
	child.say("result", "Healthy")
	child.endTurn()
	reports := receivedIn(f.untilLabel(rootID, before, "message_received:report"))
	equal(t, reports[0].message.Body, "Healthy")
}

func TestReportsGoUpOneLevelAtATime(t *testing.T) {
	f := newTree(t)
	root := f.root
	planner := f.dispatchIn(root.ref, "Plan the docs", "planner")
	coder := f.dispatchIn(planner.ref, "Write the page", "coder")
	root.endTurn()

	// The planner rests first: its report goes to the root.
	planner.endTurn()
	startsWith(t, root.message(), "[Calin] Report from child session \"Plan the docs\" (review)")
	root.endTurn()

	// The coder's report reaches the planner and not the root.
	f.report(coder, "Wrote the page.")
	coder.endTurn()
	startsWith(t, planner.message(), "[Calin] Report from child session \"Write the page\" (review)\n\nWrote the page.\n")
	f.stepOver(root.id)
	root.wantNoInput(t)

	// The planner answers it, and its own report reaches the root.
	f.report(planner, "The page is in.")
	planner.endTurn()
	startsWith(t, root.message(), "[Calin] Report from child session \"Plan the docs\" (review)\n\nThe page is in.\n")

	senders := func(id string) string {
		var from []string
		for _, got := range receivedIn(f.log(id)) {
			from = append(from, got.message.FromSessionID)
		}
		return strings.Join(from, " ")
	}
	equal(t, senders(root.id), planner.id+" "+planner.id)
	equal(t, senders(planner.id), root.id+" "+coder.id)
	coder.wantNoInput(t)
}

func TestAReportReadDuringATurnIsNotToldAgainAfterThatTurnIsCutShort(t *testing.T) {
	f := newFixture(t)
	rootID, agent := f.callingTurn()
	root := core.AgentRef{SessionID: rootID, AgentID: agent.params.AgentID}
	tell := func(title string) {
		dispatched, err := f.m.AgentDispatch(f.ctx, root, title, "Do the thing.", nil, ChildSpec{Runner: new("puppet")})
		check(t, err)
		equal(t, dispatched.Session.ParentSessionID, &rootID)
		f.agent().emit(t, agents.TurnEnded{})
		contains(t, string(agent.input(t).(agents.UserMessage)), title)
	}
	tell("read child")
	agent.emit(t, agents.InputTaken{}, callStarted("t2"))
	f.untilLabel(rootID, 0, "input_handed")
	// Written to the agent, which says nothing of having read it before the server ends.
	tell("unread child")

	f = f.restart(options{})
	f.until(rootID, 0, proto.SessionStatusFailed)
	f.send(rootID, "go on")
	next := f.agent()
	contains(t, next.params.Prompt, "unread child", "go on")
	containsNone(t, next.params.Prompt, `"read child"`)
}

func TestAReportItsParentHasReadIsNotToldAgainToTheNextAgent(t *testing.T) {
	for name, waits := range map[string]bool{"at rest": false, "waiting on the user": true} {
		t.Run(name, func(t *testing.T) {
			f := newTree(t)
			root := f.root
			child := f.dispatch("Check")
			if waits {
				f.question(root, "Which size?")
			}
			root.endTurn()
			f.report(child, "Already read.")
			child.emit(t, agents.TurnEnded{})
			contains(t, root.message(), "Already read.")
			root.endTurn()

			next := f.restart(options{})
			next.send(root.id, "go on")
			containsNone(t, next.agent().params.Prompt, "Already read.")
		})
	}
}

func TestAReportStaysUnreadWhenASubagentStartedAfterIt(t *testing.T) {
	f := newTree(t)
	root := f.root
	child := f.dispatch("Check")
	before := f.head(root.id)
	child.say("t1", "Not read yet.")
	child.emit(t, agents.TurnEnded{})
	f.untilLabel(root.id, before, "message_received:report")
	root.emit(t, agents.SubagentStart{Key: "s1", Role: "general-purpose", Description: "look around"})
	f.untilLabel(root.id, before, "agent_spawned")

	next := f.restart(options{})
	next.until(root.id, 0, proto.SessionStatusFailed)
	next.send(root.id, "go on")
	contains(t, next.agent().params.Prompt, "Not read yet.", "go on")
}

func TestAReportTellsOfTheBranchesOfTheChildAndOfWhatTheyDoNotHold(t *testing.T) {
	f := newTree(t)
	child := f.dispatch("Check")
	f.root.endLastTurn()
	_, err := f.attachTo(child.id, attachIn(f.register(f.clones, "docs"), proto.RepoModeLive))
	check(t, err)
	api := f.repoNamed(child.id, "api")
	writeFile(t, api.Path, "draft.md", "draft")
	child.emit(t, agents.TurnEnded{})
	endsWith(t, f.root.message(), "\nBranches of the child session:\n- api: branch `"+*api.Branch+"`, no commits ahead of its base, so there is nothing to merge."+
		" Its worktree also holds uncommitted changes, which a merge does not bring.\n")
}
