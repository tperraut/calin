package manager

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

const (
	pullOpen   = proto.PullRequestStateOpen
	pullMerged = proto.PullRequestStateMerged
	pullClosed = proto.PullRequestStateClosed
)

// deliverer is a task whose lead ended its first turn, and a repo GitHub speaks of.
type deliverer struct {
	*fixture
	repo proto.Repo
	id   string
	lead *puppetAgent
	// merged is when each pull request was: a later read tells the same.
	merged map[uint32]*int64
}

func newDeliverer(t *testing.T) *deliverer {
	t.Helper()
	f := newFixture(t)
	d := &deliverer{merged: map[uint32]*int64{}, fixture: f, repo: f.register(t.TempDir(), "api")}
	d.id, d.lead = f.puppet("Fix the parser")
	d.lead.emit(t, agents.NativeSession{ID: "talk"}, agents.TurnEnded{})
	f.until(d.id, 0, proto.SessionStatusReview)
	return d
}

func (d *deliverer) link(id string, number uint32, origin proto.LinkOrigin) {
	d.t.Helper()
	link := proto.WorkLink{SessionID: id, RepoID: d.repo.ID, Kind: proto.WorkKindPullRequest, Number: number, Title: "Fix it", URL: listedPull(number, pullOpen).URL, Origin: origin, LinkedAt: nowMS()}
	before, err := d.m.recordLink(d.ctx, link, nil, nil)
	check(d.t, err)
	equal(d.t, before, (*proto.WorkLink)(nil))
}

// github is a read that says that of a pull request.
func (d *deliverer) github(number uint32, state proto.PullRequestState) {
	d.t.Helper()
	pull := listedPull(number, state)
	pull.UpdatedAt = nowMS()
	if state == pullMerged {
		pull.MergedAt = &pull.UpdatedAt
		if merged := d.merged[number]; merged != nil {
			pull.MergedAt = merged
		}
		d.merged[number] = pull.MergedAt
	}
	_, err := d.m.receivePulls(d.ctx, d.repo.ID, []proto.WorkPullRequest{pull}, nil)
	check(d.t, err)
}

// settled is the task's status once its driver looked at all that happened so far.
func (d *deliverer) settled(id string) proto.SessionStatus {
	d.t.Helper()
	d.m.finishDelivered(d.ctx, "")
	d.stepOver(id)
	return d.get(id).Session.Status
}

func (d *deliverer) wantReview() {
	d.t.Helper()
	equal(d.t, d.settled(d.id), proto.SessionStatusReview)
}

// done waits until the task is `done` by itself and its agent, when one runs, was let go.
func (d *deliverer) done() {
	d.t.Helper()
	d.doneAgain(1)
}

// doneAgain is done for that many times so far.
func (d *deliverer) doneAgain(times int) {
	d.t.Helper()
	d.events(d.id, 0, func(event *proto.Event) bool {
		if isStatus(proto.SessionStatusDone)(event) {
			times--
		}
		return times == 0
	})
	if d.lead != nil {
		d.lead.obeyStop(d.t)
		d.lead = nil
	}
	eventually(d.t, "the driver ended", func() bool { return !d.m.hasDriver(d.id) })
}

// followUp is a message to the task and the turn it starts.
func (d *deliverer) followUp(text string) {
	d.t.Helper()
	head := d.get(d.id).Session.HeadSeq
	d.send(d.id, text)
	d.lead = d.agent()
	d.until(d.id, head, proto.SessionStatusRunning)
}

func (d *deliverer) endTurn() {
	d.t.Helper()
	head := d.get(d.id).Session.HeadSeq
	d.lead.emit(d.t, agents.TurnEnded{})
	d.until(d.id, head, proto.SessionStatusReview)
}

func (d *deliverer) archive(archived bool) {
	d.t.Helper()
	check(d.t, d.m.SetArchived(d.ctx, d.id, archived))
	if archived && d.lead != nil {
		d.lead.obeyStop(d.t)
		d.lead = nil
	}
}

func (d *deliverer) reload() {
	d.t.Helper()
	d.fixture = d.restart(options{})
	d.lead = nil
}

func (d *deliverer) steps(steps ...proto.Step) {
	d.t.Helper()
	check(d.t, d.m.AgentSetSteps(d.ctx, core.AgentRef{SessionID: d.id, AgentID: d.get(d.id).Agents[0].ID}, steps))
}

func lastStatusIn(events []*proto.Event) *proto.EventSessionStatus {
	moves := bodiesOf[*proto.EventSessionStatus](events)
	return moves[len(moves)-1]
}

func (d *deliverer) pull(number uint32) proto.WorkRef {
	return itemRef(d.repo, proto.WorkKindPullRequest, number)
}

func TestATaskIsDoneOnceItsPullRequestsAreMergedAndItsAgentIsLetGo(t *testing.T) {
	d := newDeliverer(t)
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.link(d.id, 2, proto.LinkOriginBranch)
	d.wantReview() // GitHub was not asked yet.
	d.github(1, pullMerged)
	d.wantReview() // The other one is unread.
	d.github(2, pullOpen)
	d.wantReview()
	d.github(2, proto.PullRequestStateDraft)
	d.wantReview()
	d.github(2, pullClosed) // Closed without a merge does not hold it back.
	d.done()
	events := d.log(d.id)
	equal(t, lastStatusIn(events).Merged, &[]proto.WorkRef{d.pull(1)})
	equal(t, labels(events[len(events)-2:]), []string{"session_status:done", "agent_status:done"})
	equal(t, *d.get(d.id).Session.Attention, proto.AttentionDone)
}

func TestATaskWithoutAMergedPullRequestIsNotDone(t *testing.T) {
	d := newDeliverer(t)
	d.wantReview()
	d.link(d.id, 1, proto.LinkOriginUser)
	d.github(1, pullClosed)
	d.wantReview()
	d.link(d.id, 2, proto.LinkOriginImpact)
	d.github(2, pullMerged)
	d.wantReview()
	d.link(d.id, 3, proto.LinkOriginUser)
	d.github(3, pullMerged)
	d.done()
}

func TestAnOpenPullRequestOfAnImpactReportHoldsNothingBack(t *testing.T) {
	d := newDeliverer(t)
	d.link(d.id, 1, proto.LinkOriginImpact)
	d.link(d.id, 2, proto.LinkOriginOpened)
	d.github(1, pullOpen)
	d.github(2, pullMerged)
	d.done()
}

func TestRemovingTheLinkOfAnOpenPullRequestLetsTheTaskBeDone(t *testing.T) {
	d := newDeliverer(t)
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.link(d.id, 2, proto.LinkOriginUser)
	d.github(1, pullMerged)
	d.github(2, pullOpen)
	d.wantReview()
	check(t, d.m.Unlink(d.ctx, d.id, d.pull(2)))
	d.done()
}

func TestATaskIsDoneOnlyOnceItsStepsAndTheirToDosAre(t *testing.T) {
	d := newDeliverer(t)
	manual := &proto.StepTodoManual{ID: "try", Text: "Try it"}
	step := func(state proto.StepState, agentDone bool) proto.Step {
		return proto.Step{Title: "Fix", State: state, Todos: []proto.StepTodo{manual, &proto.StepTodoAgent{ID: "test", Text: "Test it", Done: agentDone}}}
	}
	d.steps(step(proto.StepStateRunning, true))
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.github(1, pullMerged)
	tick := func(done bool) {
		t.Helper()
		check(t, d.m.SetTodo(d.ctx, d.id, proto.SetTodoRequest{Step: "Fix", ID: "try", Done: done}))
	}
	tick(true)
	d.wantReview() // The step still runs.
	d.steps(step(proto.StepStateDone, false))
	d.wantReview() // The agent's to-do is open.
	tick(false)
	d.steps(step(proto.StepStateDone, true))
	d.wantReview() // The user's to-do is open.
	tick(true)
	d.done()
	// A done task still takes a tick, and stays done.
	tick(false)
	equal(t, d.settled(d.id), proto.SessionStatusDone)
}

func TestAStepSetDoneLetsTheTaskBeDone(t *testing.T) {
	d := newDeliverer(t)
	d.steps(proto.Step{Title: "Fix", State: proto.StepStateRunning})
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.github(1, pullMerged)
	d.wantReview()
	d.steps(proto.Step{Title: "Fix", State: proto.StepStateDone})
	d.done()
}

func TestATaskIsNotDoneWhileItsLeadWorksOrAsks(t *testing.T) {
	d := newDeliverer(t)
	d.link(d.id, 1, proto.LinkOriginOpened)
	head := d.get(d.id).Session.HeadSeq
	d.send(d.id, "one more thing")
	d.until(d.id, head, proto.SessionStatusRunning)
	d.github(1, pullMerged)
	equal(t, d.settled(d.id), proto.SessionStatusRunning)
	question, err := d.m.AgentAskUser(d.ctx, core.AgentRef{SessionID: d.id, AgentID: d.get(d.id).Agents[0].ID}, "Sure?", nil)
	check(t, err)
	d.lead.emit(t, agents.TurnEnded{})
	d.events(d.id, head, isLabel("agent_status:idle"))
	equal(t, d.settled(d.id), proto.SessionStatusWaiting)
	check(t, d.m.AnswerQuestion(d.ctx, d.id, question, "yes", nil))
	d.until(d.id, head+4, proto.SessionStatusRunning)
	equal(t, d.settled(d.id), proto.SessionStatusRunning)
	d.lead.emit(t, agents.TurnEnded{})
	d.until(d.id, 0, proto.SessionStatusDone)
}

func TestATaskIsNotDoneWhileItsBackgroundWorkRuns(t *testing.T) {
	d := newDeliverer(t)
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.saysAtRest(d.id, d.lead, agents.SubagentStart{Key: "s1", Role: "general-purpose", Description: "look around"})
	d.github(1, pullMerged)
	d.wantReview()
	d.lead.emit(t, agents.SubagentEnded{Key: "s1", OK: true})
	d.done()
}

func TestTheSessionsBelowATaskCountAndHoldItBack(t *testing.T) {
	f := newTree(t)
	d := &deliverer{merged: map[uint32]*int64{}, fixture: f.fixture, repo: f.register(t.TempDir(), "other"), id: f.root.id, lead: f.root.puppetAgent}
	child := f.dispatch("Fix the parser")
	d.link(child.id, 1, proto.LinkOriginOpened)
	f.root.endLastTurn()
	d.github(1, pullMerged)
	d.wantReview() // Its child works.
	child.endLastTurn()
	wantParts(t, f.root.message(), "Fix the parser") // The report starts a turn.
	equal(t, d.settled(d.id), proto.SessionStatusRunning)
	d.lead.emit(t, agents.TurnEnded{})
	d.done()
	equal(t, d.settled(child.id), proto.SessionStatusReview)
	equal(t, lastStatusIn(d.log(d.id)).Merged, &[]proto.WorkRef{d.pull(1)})
}

func TestAReportOnItsWayUpTheTeamHoldsTheTaskBack(t *testing.T) {
	f := newTree(t)
	d := &deliverer{merged: map[uint32]*int64{}, fixture: f.fixture, repo: f.register(t.TempDir(), "other"), id: f.root.id, lead: f.root.puppetAgent}
	planner := f.dispatchIn(f.root.ref, "Plan", "planner")
	coder := f.dispatchIn(planner.ref, "Code", "coder")
	d.link(coder.id, 1, proto.LinkOriginOpened)
	d.github(1, pullMerged)
	f.root.endLastTurn()
	planner.endLastTurn()
	wantParts(t, f.root.message(), "Plan")
	f.root.endLastTurn()
	d.wantReview()
	coder.endLastTurn()
	wantParts(t, planner.message(), "Code")
	planner.endLastTurn()
	wantParts(t, f.root.message(), "Plan")
	equal(t, d.settled(d.id), proto.SessionStatusRunning)
	d.lead.emit(t, agents.TurnEnded{})
	d.done()
}

func TestAReportFromAChildAtRestHoldsTheTaskBack(t *testing.T) {
	f := newTree(t)
	d := &deliverer{merged: map[uint32]*int64{}, fixture: f.fixture, repo: f.register(t.TempDir(), "other"), id: f.root.id, lead: f.root.puppetAgent}
	child := f.dispatch("Code")
	child.endLastTurn()
	f.root.hearsReport()
	d.link(d.id, 1, proto.LinkOriginOpened)

	// Git is slow to say where the child's branch stands.
	gate := t.TempDir()
	slow := deliveryScript(t, gate, "monitor", "touch "+gate+"/asked; while [ ! -e "+gate+"/go ]; do sleep 0.01; done; exit 1")
	runGit(t, f.repoNamed(child.id, "api").Path, "config", "core.fsmonitor", slow)
	told := make(chan error, 1)
	go func() { told <- f.m.AgentReport(f.ctx, child.ref, "One more thing was left.") }()
	eventually(t, "git is asked", func() bool { return exists(gate + "/asked") })
	d.github(1, pullMerged)
	status := d.settled(d.id)
	writeFile(t, gate, "go", "")
	check(t, <-told)
	equal(t, status, proto.SessionStatusReview)

	wantParts(t, f.root.message(), "One more thing was left.")
	d.lead.emit(t, agents.TurnEnded{})
	d.done()
}

func TestAFollowUpOnADoneTaskEndsInReviewUntilItMergesANewPullRequest(t *testing.T) {
	d := newDeliverer(t)
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.github(1, pullMerged)
	d.done()

	d.followUp("and the lexer")
	equal(t, orEmpty(d.lead.params.Resume), "talk")
	equal(t, lastStatusIn(d.log(d.id)).Merged, &[]proto.WorkRef{d.pull(1)})
	d.endTurn()
	d.wantReview()
	d.github(1, pullMerged) // Somebody commented on it since.
	d.wantReview()

	d.link(d.id, 2, proto.LinkOriginOpened)
	d.wantReview()
	d.github(2, pullOpen)
	d.wantReview()
	tick()
	d.github(2, pullMerged)
	d.doneAgain(2)
	equal(t, lastStatusIn(d.log(d.id)).Merged, &[]proto.WorkRef{d.pull(1), d.pull(2)})
}

// tick lets GitHub's clock move past what the log says last.
func tick() { time.Sleep(3 * time.Millisecond) }

func TestAPullRequestMergedWhileTheTaskIsDoneIsNoNews(t *testing.T) {
	d := newDeliverer(t)
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.github(1, pullMerged)
	d.done()
	d.link(d.id, 2, proto.LinkOriginBranch)
	d.github(2, pullMerged)
	equal(t, d.settled(d.id), proto.SessionStatusDone)
	d.followUp("one more thing")
	d.endTurn()
	d.wantReview()
}

func TestArchivingMakesASessionDoneFromEveryStatusItIsArchivedIn(t *testing.T) {
	d := newDeliverer(t)
	failed := d.session("x", "broken")
	d.until(failed, 0, proto.SessionStatusFailed)
	stopped, agent := d.puppet("y")
	stop := async(func() error { return d.m.Stop(d.ctx, stopped) })
	agent.obeyStop(t)
	check(t, finish(t, stop))
	for _, id := range []string{failed, stopped} {
		check(t, d.m.SetArchived(d.ctx, id, true))
		equal(t, d.get(id).Session.Status, proto.SessionStatusDone)
		refused(t, d.message(id, "go on"), core.Conflict, "the session is archived: unarchive it first")
		check(t, d.m.SetArchived(d.ctx, id, false))
		equal(t, d.get(id).Session.Status, proto.SessionStatusReview)
	}
	d.archive(true)
	d.archive(false)
	events := d.log(d.id)
	wantLabels(t, events[len(events)-5:], "session_archived:true", "session_status:done", "agent_status:done", "session_archived:false", "session_status:review")
	d.followUp("go on")
	equal(t, orEmpty(d.lead.params.Resume), "talk")
}

func TestArchivingLetsTheAgentGoOnceItsBackgroundWorkEnds(t *testing.T) {
	d := newDeliverer(t)
	d.saysAtRest(d.id, d.lead, agents.SubagentStart{Key: "s1", Role: agents.CommandRole, Description: "sleep 600"})
	check(t, d.m.SetArchived(d.ctx, d.id, true))
	session := d.get(d.id).Session
	equal(t, []any{session.Status, *session.Attention}, []any{proto.SessionStatusDone, proto.AttentionWorking})
	d.lead.wantNoInput(t)
	d.lead.emit(t, agents.SubagentEnded{Key: "s1", OK: true})
	d.lead.obeyStop(t)
	eventually(t, "the driver ended", func() bool { return !d.m.hasDriver(d.id) })
	session = d.get(d.id).Session
	equal(t, []any{session.Status, *session.Attention}, []any{proto.SessionStatusDone, proto.AttentionDone})
}

func TestASessionUnarchivedWithItsBackgroundWorkKeepsItsAgent(t *testing.T) {
	d := newDeliverer(t)
	d.saysAtRest(d.id, d.lead, agents.SubagentStart{Key: "s1", Role: agents.CommandRole, Description: "sleep 600"})
	check(t, d.m.SetArchived(d.ctx, d.id, true))
	check(t, d.m.SetArchived(d.ctx, d.id, false))
	d.saysAtRest(d.id, d.lead, agents.SubagentEnded{Key: "s1", OK: true})
	d.stepOver(d.id)
	d.lead.wantNoInput(t)
}

func TestAnAgentThatFailsInTheBackgroundOfAnArchivedSessionLeavesItDone(t *testing.T) {
	d := newDeliverer(t)
	d.saysAtRest(d.id, d.lead, agents.SubagentStart{Key: "s1", Role: agents.CommandRole, Description: "sleep 600"})
	check(t, d.m.SetArchived(d.ctx, d.id, true))
	d.lead.emit(t, exitedWith("gone"))
	eventually(t, "the driver ended", func() bool { return !d.m.hasDriver(d.id) })
	equal(t, d.get(d.id).Session.Status, proto.SessionStatusDone)
}

func TestARestartEndsTheBackgroundWorkOfAnArchivedSession(t *testing.T) {
	d := newDeliverer(t)
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.saysAtRest(d.id, d.lead, agents.SubagentStart{Key: "s1", Role: agents.CommandRole, Description: "sleep 600"})
	check(t, d.m.SetArchived(d.ctx, d.id, true))
	d.reload()
	wantNoneRunning(t, d.get(d.id))
	check(t, d.m.SetArchived(d.ctx, d.id, false))
	equal(t, *d.get(d.id).Session.Attention, proto.AttentionReview)
	d.link(d.id, 2, proto.LinkOriginOpened)
	d.github(1, pullMerged)
	tick()
	d.github(2, pullMerged)
	d.events(d.id, d.get(d.id).Session.HeadSeq-1, isStatus(proto.SessionStatusDone))
}

func TestTheBackgroundWorkOfAnArchivedChildHoldsItsTaskBack(t *testing.T) {
	f := newTree(t)
	d := &deliverer{merged: map[uint32]*int64{}, fixture: f.fixture, repo: f.register(t.TempDir(), "other"), id: f.root.id, lead: f.root.puppetAgent}
	child := f.dispatch("Fix the parser")
	f.root.endLastTurn()
	child.emit(t, agents.SubagentStart{Key: "s1", Role: agents.CommandRole, Description: "sleep 600"})
	child.endLastTurn()
	wantParts(t, f.root.message(), "Fix the parser")
	f.root.endLastTurn()
	check(t, d.m.SetArchived(d.ctx, child.id, true))
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.github(1, pullMerged)
	d.wantReview()
	child.emit(t, agents.SubagentEnded{Key: "s1", OK: true})
	child.obeyStop(t)
	d.done()
}

func TestAnUnarchivedTaskIsNotThrownBackToDone(t *testing.T) {
	for name, act := range map[string]func(*deliverer){
		"merged before": func(d *deliverer) {
			d.steps(proto.Step{Title: "Fix", State: proto.StepStateRunning})
			d.github(1, pullMerged)
			d.archive(true)
		},
		"unread then": func(d *deliverer) { d.archive(true) },
		"merged while archived": func(d *deliverer) {
			d.github(1, pullOpen)
			d.archive(true)
			d.github(1, pullMerged)
		},
		"merged while archived, unread since a restart": func(d *deliverer) {
			d.github(1, pullOpen)
			d.archive(true)
			d.reload()
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDeliverer(t)
			d.link(d.id, 1, proto.LinkOriginOpened)
			act(d)
			if d.merged[1] == nil {
				d.merged[1] = new(nowMS())
			}
			tick()
			d.archive(false)
			// Its first read since, or one after somebody edited it.
			tick()
			d.github(1, pullMerged)
			d.steps()
			d.wantReview()
		})
	}
}

func TestAnUnarchivedTaskIsDoneOnceItsOpenPullRequestIsMerged(t *testing.T) {
	d := newDeliverer(t)
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.github(1, pullOpen)
	d.archive(true)
	d.archive(false)
	tick()
	d.github(1, pullMerged)
	d.events(d.id, d.get(d.id).Session.HeadSeq-1, isStatus(proto.SessionStatusDone))
}

func TestAFollowUpAfterALongRestStartsAfreshOnADoneTaskToo(t *testing.T) {
	f := start(t, t.TempDir(), handingOffAtOnce())
	d := &deliverer{merged: map[uint32]*int64{}, fixture: f, repo: f.register(t.TempDir(), "api")}
	d.id, d.lead = f.rested()
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.github(1, pullMerged)
	d.done()
	d.send(d.id, "and the lexer")
	fresh := d.agent()
	equal(t, fresh.params.Resume, (*string)(nil))
	contains(t, fresh.params.Prompt, "Updated parser and tested Unicode")
	equal(t, d.idleReturns(d.id)[0].Fresh, true)
}

func TestTheRuleHoldsAcrossARestart(t *testing.T) {
	d := newDeliverer(t)
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.reload()
	d.wantReview() // Nothing was read since.
	d.github(1, pullMerged)
	d.done()
	d.reload()
	d.followUp("one more thing")
	d.endTurn()
	d.reload()
	d.github(1, pullMerged)
	d.wantReview()
	d.link(d.id, 2, proto.LinkOriginOpened)
	tick()
	d.github(2, pullMerged)
	d.lead = nil
	d.events(d.id, d.get(d.id).Session.HeadSeq-1, isStatus(proto.SessionStatusDone))
}

func TestInDryRunASamplePullRequestThatIsMergedMakesItsTaskDone(t *testing.T) {
	f, api, id := issueSession(t)
	_, err := f.m.Link(f.ctx, id, itemRef(api, proto.WorkKindPullRequest, 5))
	check(t, err)
	d := &deliverer{merged: map[uint32]*int64{}, fixture: f, repo: api, id: id}
	d.wantReview()
	check(t, f.m.Merge(f.ctx, api.ID, 5, proto.MergeRequest{Method: proto.MergeMethodMerge, Confirm: 5, HeadSHA: new(sampleHead(5))}))
	f.until(id, 0, proto.SessionStatusDone)

	// The samples forget the merge with the process, the log does not.
	next := f.restart(options{dryRun: true})
	equal(t, next.get(id).Session.Status, proto.SessionStatusDone)
	merged := next.session("Fix the typo", "")
	next.until(merged, 0, proto.SessionStatusReview)
	d = &deliverer{merged: map[uint32]*int64{}, fixture: next, repo: api, id: merged}
	d.link(merged, 7, proto.LinkOriginOpened)
	next.until(merged, 0, proto.SessionStatusDone)
}

func TestAMessageToADoneTaskWaitsForASlotAndCanBeTakenBack(t *testing.T) {
	d := newDeliverer(t)
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.github(1, pullMerged)
	d.done()
	_, err := d.m.UpdateSettings(d.ctx, proto.Settings{MaxParallel: new(uint32(1))})
	check(t, err)
	_, busy := d.puppet("other work")
	d.send(d.id, "later")
	equal(t, d.get(d.id).Session.Status, proto.SessionStatusQueued)
	var sent string
	for _, event := range d.log(d.id) {
		if label(event) == "user_message:later" {
			sent = event.ID
		}
	}
	_, err = d.m.WithdrawMessage(d.ctx, d.id, sent)
	check(t, err)
	equal(t, d.get(d.id).Session.Status, proto.SessionStatusDone)
	equal(t, lastStatusIn(d.log(d.id)).Merged, &[]proto.WorkRef{d.pull(1)})
	d.send(d.id, "now")
	busy.emit(t, agents.TurnEnded{})
	equal(t, d.agent().params.Prompt, "now")
	refused(t, d.m.SetArchived(d.ctx, d.id, true), core.Conflict, "")
}

func TestADoneTaskCannotBeStoppedAndTakesARepo(t *testing.T) {
	d := newDeliverer(t)
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.github(1, pullMerged)
	d.done()
	refused(t, d.m.Stop(d.ctx, d.id), core.Conflict, "the session is done")
	refused(t, d.m.Interrupt(d.ctx, d.id), core.Conflict, "")
	_, err := d.m.AttachRepo(d.ctx, d.id, attachIn(d.repo, proto.RepoModeRead))
	check(t, err)
	d.archive(true)
	_, err = d.m.AttachRepo(d.ctx, d.id, attachIn(d.register(t.TempDir(), "web"), proto.RepoModeRead))
	refused(t, err, core.Conflict, "the session is archived: unarchive it first")
}

func TestAReportToAnArchivedTaskWakesNobody(t *testing.T) {
	d := newDeliverer(t)
	d.archive(true)
	message := proto.AgentMessage{ID: "m1", Kind: proto.MessageKindNote, FromSessionID: d.id, ToSessionID: d.id, Body: "news"}
	check(t, d.m.tell(d.ctx, d.id, func(d *driver) error { return d.deliver(delivery{message: message, text: "news"}) }))
	d.untilLabel(d.id, 0, "message_received:note")
	equal(t, d.settled(d.id), proto.SessionStatusDone)
	d.wantNoStart()
}

func TestAMessageThatRacesWithTheMergeIsNeitherLostNorDoubled(t *testing.T) {
	for round := range 25 {
		t.Run(fmt.Sprint(round), func(t *testing.T) {
			d := newDeliverer(t)
			d.link(d.id, 1, proto.LinkOriginOpened)
			var racing sync.WaitGroup
			racing.Go(func() { d.github(1, pullMerged) })
			racing.Go(func() { d.m.finishDelivered(d.ctx, "") })
			racing.Go(func() {
				if err := d.message(d.id, "go on"); err != nil {
					t.Errorf("round %d: %v", round, err)
				}
			})
			// The agent is told the message, or let go first and started again on it.
			lead := d.lead
			if _, released := lead.input(t).(agents.Stop); released {
				lead.emit(t, agents.Exited{})
				lead = d.agent()
				equal(t, lead.params.Prompt, "go on")
			}
			racing.Wait()
			lead.emit(t, agents.TurnEnded{})
			d.events(d.id, 0, func(event *proto.Event) bool { return label(event) == "session_status:done" })
			before := ""
			told := 0
			for _, event := range d.log(d.id) {
				said := label(event)
				if said == "user_message:go on" {
					told++
				}
				if strings.HasPrefix(said, "session_status:") {
					if said == before {
						t.Errorf("round %d: %s twice", round, said)
					}
					before = said
				}
			}
			equal(t, told, 1)
		})
	}
}

// putAwayBefore is a session archived by a server that did not make it `done`.
func (f *fixture) putAwayBefore(id string) {
	f.t.Helper()
	f.append(id, &proto.EventSessionArchived{Archived: true})
	tick()
}

func TestSessionsArchivedBeforeTheRuleAreMadeDoneOnceInTheOrderTheyWere(t *testing.T) {
	d := newDeliverer(t)
	d.lead.emit(t, agents.Exited{})
	failed := d.session("x", "broken")
	d.until(failed, 0, proto.SessionStatusFailed)
	kept := d.session("z", "broken")
	d.until(kept, 0, proto.SessionStatusFailed)
	d.link(failed, 1, proto.LinkOriginOpened)
	d.putAwayBefore(failed)
	d.putAwayBefore(d.id)
	lost := d.session("w", "broken")
	d.until(lost, 0, proto.SessionStatusFailed)
	d.putAwayBefore(lost)
	d.shutdown()
	check(t, os.Truncate(core.NewHome(d.dir).LogPath(lost), 0))

	type row struct {
		updated  int64
		spent    any
		archived bool
	}
	rows := func(s *store.Store) map[string]row {
		t.Helper()
		sessions, err := s.Sessions(d.ctx)
		check(t, err)
		found := map[string]row{}
		for _, session := range sessions {
			if session.ID != lost {
				found[session.ID] = row{session.UpdatedAt, shown(session.ActiveTime), session.Archived}
			}
		}
		return found
	}
	s, err := store.Open(core.NewHome(d.dir))
	check(t, err)
	before := rows(s)
	check(t, s.Close())

	d.reload()
	equal(t, rows(d.m.store), before)
	heads := map[string]uint64{}
	for id, want := range map[string]proto.SessionStatus{failed: proto.SessionStatusDone, d.id: proto.SessionStatusDone, kept: proto.SessionStatusFailed} {
		equal(t, d.get(id).Session.Status, want)
		heads[id] = d.get(id).Session.HeadSeq
	}
	equal(t, lastStatusIn(d.log(failed)).Merged, &[]proto.WorkRef{d.pull(1)})
	d.reload()
	equal(t, rows(d.m.store), before)
	for id, head := range heads {
		equal(t, d.get(id).Session.HeadSeq, head)
	}
	d.wantNoStart()
}

func TestABrokenArchivedSessionDoesNotStopTheStart(t *testing.T) {
	f := newFixture(t)
	var ids []string
	for range 2 {
		id := f.session("x", "broken")
		f.until(id, 0, proto.SessionStatusFailed)
		f.putAwayBefore(id)
		ids = append(ids, id)
	}
	f.shutdown()
	broken := core.NewHome(f.dir).LogPath(ids[0])
	check(t, os.Chmod(broken, 0o444))
	t.Cleanup(func() { _ = os.Chmod(filepath.Clean(broken), 0o644) })
	f = f.restart(options{})
	equal(t, f.get(ids[0]).Session.Status, proto.SessionStatusFailed)
	equal(t, f.get(ids[1]).Session.Status, proto.SessionStatusDone)
}

func TestCommandsThatRaceWithTheMergeLeaveTheTaskInOneStatus(t *testing.T) {
	f := dryFixture(t)
	d := &deliverer{merged: map[uint32]*int64{}, fixture: f, repo: f.register(t.TempDir(), "api"), id: f.session("first", "")}
	f.until(d.id, 0, proto.SessionStatusReview)
	d.link(d.id, 7, proto.LinkOriginOpened)
	for round := range 15 {
		var racing sync.WaitGroup
		for _, command := range []func() error{
			func() error { return f.message(d.id, fmt.Sprint("message ", round)) },
			func() error { return f.m.Stop(f.ctx, d.id) },
			func() error { return f.m.SetArchived(f.ctx, d.id, true) },
			func() error { return f.m.SetArchived(f.ctx, d.id, round%2 == 0) },
			func() error { f.m.finishDelivered(f.ctx, ""); return nil },
			func() error { f.m.store.WorkChanged(d.repo.ID); return nil },
		} {
			racing.Go(func() {
				if err := command(); !answeredInARace(err) {
					t.Errorf("round %d: %v", round, err)
				}
			})
		}
		racing.Wait()
		eventually(t, "it rests", func() bool { return f.get(d.id).Session.Status.IsSettled() })
	}
	check(t, f.m.SetArchived(f.ctx, d.id, true))
	equal(t, f.get(d.id).Session.Status, proto.SessionStatusDone)
	archived, status := false, ""
	for _, event := range f.log(d.id) {
		if put, ok := event.Body.(*proto.EventSessionArchived); ok {
			archived = put.Archived
		}
		if move, ok := event.Body.(*proto.EventSessionStatus); ok {
			if string(move.Status) == status || archived && move.Status != proto.SessionStatusDone {
				t.Errorf("event %d moves it from %s to %s, archived: %t", event.Seq, status, move.Status, archived)
			}
			status = string(move.Status)
		}
	}
	f.wantNothingHeld(d.id)
}

func TestARepoBeingAttachedHoldsTheTaskBackUntilItIsReady(t *testing.T) {
	d := newDeliverer(t)
	gate := filepath.Join(t.TempDir(), "gate")
	d.declareAPI("{ setup: \"until test -f " + gate + "; do sleep 0.01; done\" }")
	attaching := async(func() error {
		_, err := d.m.AttachRepo(d.ctx, d.id, attach(d.repo))
		return err
	})
	d.untilLabel(d.id, 0, "repo_attached:api")
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.github(1, pullMerged)
	d.wantReview()
	writeFile(t, filepath.Dir(gate), "gate", "")
	check(t, finish(t, attaching))
	d.done()
}

func TestATaskIsNeverDoneOverAnOpenPullRequestLinkedMeanwhile(t *testing.T) {
	d := newDeliverer(t)
	d.lead.emit(t, agents.Exited{})
	d.github(1, pullMerged)
	d.github(2, pullOpen)
	for round := range 150 {
		id := d.session("Fix the parser", "mock")
		d.until(id, 0, proto.SessionStatusReview)
		var racing sync.WaitGroup
		racing.Go(func() { d.link(id, 1, proto.LinkOriginOpened) })
		racing.Go(func() {
			time.Sleep(time.Duration(round%30) * 20 * time.Microsecond)
			d.link(id, 2, proto.LinkOriginOpened)
		})
		racing.Wait()
		d.settled(id)
		open := false
		for _, event := range d.log(id) {
			if linked, ok := event.Body.(*proto.EventWorkLinked); ok && linked.Link.Number == 2 {
				open = true
			}
			if open && isStatus(proto.SessionStatusDone)(event) {
				t.Fatalf("round %d: done after an open pull request was linked", round)
			}
		}
	}
}

func TestADecisionTheTeamOvertookIsTakenAgain(t *testing.T) {
	d := newDeliverer(t)
	d.link(d.id, 1, proto.LinkOriginOpened)
	d.github(2, pullOpen)
	check(t, d.m.tell(d.ctx, d.id, func(driver *driver) error {
		judged, err := d.m.readPullLinks(d.ctx)
		check(t, err)
		d.link(d.id, 2, proto.LinkOriginUser)
		if err := driver.recordDone(judged, &proto.EventSessionStatus{Status: proto.SessionStatusDone}, false, store.EventDraft{Team: judged.team(d.id)}); !errors.Is(err, store.ErrTeamMoved) {
			t.Errorf("decided on links that are gone: %v", err)
		}
		return nil
	}))
	d.wantReview()
}
