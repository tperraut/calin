package manager

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

func TestANewSessionRunsOneTurnAndWaitsForReview(t *testing.T) {
	f := newFixture(t)
	prompt := "Fix the login bug\nIt fails on Fridays."
	created := f.create(request(prompt, ""))
	// Creation answers as soon as the prompt is on record: the agent comes later.
	session := created.Session
	equal(t, session.Status, proto.SessionStatusQueued)
	equal(t, session.HeadSeq, uint64(2))
	equal(t, session.Title, "Fix the login bug")
	equal(t, session.Prompt, prompt)
	equal(t, session.Runner, "mock")
	equal(t, session.PermissionMode, proto.PermissionModeAutonomous)
	equal(t, session.Branch, (*string)(nil))
	equal(t, session.RootSessionID, session.ID)
	equal(t, len(created.Agents)+len(created.Repos), 0)

	events := f.until(session.ID, 0, proto.SessionStatusReview)
	detail := f.get(session.ID)
	// The lead, and the one subagent the mock's turn starts.
	equal(t, len(detail.Agents), 2)
	lead, subagent := detail.Agents[0], detail.Agents[1]
	equal(t, lead.Role, "lead")
	equal(t, lead.Kind, proto.AgentKindProcess)
	equal(t, lead.Runner, "mock")
	equal(t, lead.Model, new("mock-1"))
	equal(t, lead.SessionID, session.ID)
	equal(t, subagent.Kind, proto.AgentKindSubagent)
	equal(t, subagent.ParentAgentID, &lead.ID)
	equal(t, subagent.Status, proto.AgentStatusDone)
	all := labels(events)
	equal(t, all[:5], []string{"session_status:queued", "user_message:" + prompt, "session_status:running", "agent_spawned", "agent_session"})
	equal(t, all[len(all)-2:], []string{"agent_status:idle", "session_status:review"})
	// Without a repo there is nothing to prepare.
	equal(t, slices.Contains(all, "session_status:preparing"), false)
	turn := events[4 : len(events)-2]
	if len(turn) <= 10 {
		t.Fatalf("a turn of %d events", len(turn))
	}
	bySubagent := 0
	for _, event := range turn {
		switch typeName(event) {
		case "agent_session", "item_started", "item_delta", "item_completed", "plan_updated",
			"usage", "context_usage", "tool_output_measured", "limits":
			// The prompt caused the turn.
			equal(t, event.ParentID, &events[1].ID)
			if samePtr(event.AgentID, &subagent.ID) {
				bySubagent++
			} else {
				equal(t, event.AgentID, &lead.ID)
			}
		case "file_changed":
			equal(t, event.AgentID, &lead.ID)
		case "agent_spawned":
			equal(t, event.AgentID, (*string)(nil))
		case "agent_status":
			equal(t, event.AgentID, &subagent.ID)
		default:
			t.Fatalf("unexpected %s inside the turn", label(event))
		}
	}
	if bySubagent <= 3 {
		t.Fatal("the subagent's own items are its events")
	}
	for i, event := range events {
		equal(t, event.Seq, uint64(i+1))
	}
	// The user and the orchestrator are not agents.
	for _, at := range []int{0, 1, 2, 3, len(events) - 1} {
		equal(t, events[at].AgentID, (*string)(nil))
	}
	equal(t, events[len(events)-2].AgentID, &lead.ID)

	equal(t, detail.Session.Status, proto.SessionStatusReview)
	equal(t, detail.Session.HeadSeq, uint64(len(events)))
	equal(t, lead.Status, proto.AgentStatusIdle)
	equal(t, []uint64{lead.TokensIn, lead.TokensOut}, []uint64{1200, 350})
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, sessions, []proto.Session{detail.Session})
}

func (f *fixture) configure(wanted proto.Settings) {
	f.t.Helper()
	_, err := f.m.UpdateSettings(f.ctx, wanted)
	check(f.t, err)
}

func TestASessionThatNamesNoRunnerOrModelTakesTheSettingsDefaults(t *testing.T) {
	f := newFixture(t)
	f.configure(proto.Settings{DefaultRunner: new("puppet"), DefaultModels: map[string]string{"puppet": "big"}})
	created := f.create(request("go", "")).Session
	equal(t, created.Runner, "puppet")
	equal(t, created.Model, new("big"))
	team, err := f.m.Team(f.ctx, created.ID)
	check(t, err)
	equal(t, team[0].SelectedModel, new("big"))
	equal(t, f.agent().params.Model, new("big"))

	// What the request names wins; a default runner the server lacks is passed over.
	created = f.create(request("go", "mock")).Session
	equal(t, created.Runner, "mock")
	equal(t, []*string{created.Model, created.SelectedModel}, []*string{nil, nil})
	f.configure(proto.Settings{DefaultRunner: new("gone")})
	equal(t, f.create(request("go", "")).Session.Runner, "mock")
}

func TestASessionThatNamesNoPermissionModeTakesTheSettingsDefault(t *testing.T) {
	f := newFixture(t)
	unnamed := request("go", "puppet")
	unnamed.PermissionMode = nil
	// Unset, the default is autonomous.
	equal(t, f.create(unnamed).Session.PermissionMode, proto.PermissionModeAutonomous)
	equal(t, f.agent().params.PermissionMode, proto.PermissionModeAutonomous)

	f.configure(proto.Settings{DefaultPermissionMode: new(proto.PermissionModeAsk)})
	equal(t, f.create(unnamed).Session.PermissionMode, proto.PermissionModeAsk)
	// What the request names wins.
	named := requestIn(proto.PermissionModeAcceptEdits, "go", "")
	equal(t, f.create(named).Session.PermissionMode, proto.PermissionModeAcceptEdits)
}

func startedItems(events []*proto.Event) []string {
	var ids []string
	for _, body := range bodiesOf[*proto.EventItemStarted](events) {
		ids = append(ids, body.Item.ID)
	}
	return ids
}

func TestAMessageInReviewRunsAnotherTurn(t *testing.T) {
	f := newFixture(t)
	id := f.session("first", "")
	first := f.until(id, 0, proto.SessionStatusReview)
	f.send(id, "and now the docs")
	second := f.until(id, uint64(len(first)), proto.SessionStatusReview)
	all := labels(second)
	equal(t, all[:3], []string{"user_message:and now the docs", "session_status:running", "agent_status:running"})
	equal(t, all[len(all)-2:], []string{"agent_status:idle", "session_status:review"})
	// No second lead: the one spawn of the turn is the mock's subagent.
	spawned := bodiesOf[*proto.EventAgentSpawned](second)
	equal(t, len(spawned), 1)
	equal(t, spawned[0].Agent.Kind, proto.AgentKindSubagent)
	equal(t, second[0].Seq, uint64(len(first)+1))

	ids := slices.Concat(startedItems(first), startedItems(second))
	equal(t, len(ids), 16)
	slices.Sort(ids)
	equal(t, len(slices.Compact(ids)), 16)

	detail := f.get(id)
	// The lead and the subagent of each turn; the totals stay on the lead.
	equal(t, len(detail.Agents), 3)
	equal(t, detail.Agents[0].TokensIn, uint64(2400))
	equal(t, detail.Agents[1].TokensIn+detail.Agents[2].TokensIn, uint64(0))
	equal(t, detail.Session.Status, proto.SessionStatusReview)
}

func TestAMessageSentWhileRunningWaitsForTheCurrentTurn(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("first")
	equal(t, agent.params.Prompt, "first")
	equal(t, agent.params.SessionID, id)
	equal(t, agent.params.Resume, (*string)(nil))
	equal(t, agent.params.StartSeq, uint64(3))

	agent.emit(t, startItem("i1"))
	// The driver takes commands and output in either order: wait for the item.
	f.events(id, 0, isLabel("item_started"))
	f.send(id, "second")
	// The agent is busy: it has not been told yet.
	agent.wantNoInput(t)
	equal(t, f.get(id).Session.Status, proto.SessionStatusRunning)

	agent.emit(t, agents.TurnEnded{})
	agent.wantInput(t, agents.UserMessage("second"))
	agent.emit(t, startItem("i2"), agents.TurnEnded{})

	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events,
		"session_status:queued",
		"user_message:first",
		"session_status:running",
		"agent_spawned",
		"item_started",
		"user_message:second",
		// This agent cannot take it mid-turn.
		"input_queued:turnend",
		// One turn ends and the next begins: the timeline reads both.
		"agent_status:idle",
		"agent_status:running",
		"input_handed",
		"item_started",
		"agent_status:idle",
		"session_status:review",
	)
	// Each turn's events point at the message that caused it.
	for at, cause := range map[int]int{4: 1, 7: 1, 8: 5, 10: 5} {
		equal(t, events[at].ParentID, &events[cause].ID)
	}
}

func TestStopWhileRunningEndsTheAgentAndCancelsTheSession(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("work")
	agent.emit(t, startItem("i1"))
	stopping := async(func() error { return f.m.Stop(f.ctx, id) })
	agent.obeyStop(t)
	check(t, finish(t, stopping))

	events := f.until(id, 0, proto.SessionStatusCancelled)
	wantLabels(t, events[4:], "item_started", "agent_status:stopped", "session_status:cancelled")
	detail := f.get(id)
	equal(t, detail.Session.Status, proto.SessionStatusCancelled)
	equal(t, detail.Agents[0].Status, proto.AgentStatusStopped)

	// Stopping twice is refused; a message would continue the session.
	refused(t, f.m.Stop(f.ctx, id), core.Conflict, "the session is cancelled")
	refused(t, f.m.Interrupt(f.ctx, id), core.Conflict, "there is no turn to interrupt: the session's status is cancelled")
	equal(t, f.get(id).Session.HeadSeq, uint64(7))
}

func TestStopInReviewCancelsTheSession(t *testing.T) {
	f := newFixture(t)
	id := f.session("work", "")
	events := f.until(id, 0, proto.SessionStatusReview)
	check(t, f.m.Stop(f.ctx, id))
	rest := f.until(id, uint64(len(events)), proto.SessionStatusCancelled)
	wantLabels(t, rest, "agent_status:stopped", "session_status:cancelled")
}

// slow is a server whose mock takes a minute per chunk: a turn cannot end by itself during a test.
func slow(t *testing.T) *fixture {
	return start(t, t.TempDir(), options{noPuppets: true, mockDelay: time.Minute})
}

func TestStopMidTurnOfASlowAgentIsPrompt(t *testing.T) {
	f := slow(t)
	id := f.session("slow", "")
	check(t, finish(t, async(func() error { return f.m.Stop(f.ctx, id) })))
	events := f.until(id, 0, proto.SessionStatusCancelled)
	wantLabels(t, events[3:], "agent_spawned", "agent_session", "agent_status:stopped", "session_status:cancelled")
}

func TestInterruptMidTurnOfASlowAgentIsPromptAndLeavesTheSessionInReview(t *testing.T) {
	f := slow(t)
	id := f.session("slow", "")
	f.until(id, 0, proto.SessionStatusRunning)
	check(t, finish(t, async(func() error { return f.m.Interrupt(f.ctx, id) })))
	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events[3:], "agent_spawned", "agent_session", "agent_status:idle", "session_status:review")
	// The agent is still there for the next message.
	check(t, f.m.Stop(f.ctx, id))
}

func TestARunnerThatExitsWithAnErrorFailsTheSession(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("work")
	agent.emit(t, agents.Exited{Error: new("boom")})
	events := f.until(id, 0, proto.SessionStatusFailed)
	wantLabels(t, events[4:], "error:boom", "agent_status:failed", "session_status:failed")
	equal(t, events[len(events)-1].Body, proto.EventBody(&proto.EventSessionStatus{Status: proto.SessionStatusFailed, Reason: new("boom")}))
	equal(t, f.get(id).Agents[0].Status, proto.AgentStatusFailed)
	// There is nothing left to stop; a message would continue the session.
	refused(t, f.m.Stop(f.ctx, id), core.Conflict, "")
	refused(t, f.m.Interrupt(f.ctx, id), core.Conflict, "")
}

func TestAnAgentThatVanishesFailsTheSession(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("work")
	agent.vanish()
	events := f.until(id, 0, proto.SessionStatusFailed)
	wantLabels(t, events[4:], "error:the agent ended without a result", "agent_status:failed", "session_status:failed")
}

func TestARunnerThatCannotStartFailsTheSession(t *testing.T) {
	f := newFixture(t)
	id := f.session("work", "broken")
	events := f.until(id, 0, proto.SessionStatusFailed)
	detail := f.get(id)
	equal(t, detail.Session.Status, proto.SessionStatusFailed)
	equal(t, len(detail.Agents), 0)
	wantLabels(t, events,
		"session_status:queued",
		"user_message:work",
		"session_status:running",
		"error:the agent could not be started: no such binary",
		"session_status:failed",
	)
	check(t, f.m.ResumeOn(f.ctx, id, proto.ResumeRequest{Runner: new("broken")}))
	repeated := f.until(id, detail.Session.HeadSeq, proto.SessionStatusFailed)
	wantLabels(t, repeated, labels(events[2:])...)
}

func TestAMessageForAnAgentThatTakesNoInputFailsTheSession(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("work")
	agent.emit(t, agents.TurnEnded{})
	before := f.until(id, 0, proto.SessionStatusReview)
	agent.deafen()
	sending := async(func() error { return f.message(id, "again") })
	f.until(id, uint64(len(before)), proto.SessionStatusRunning)
	agent.vanish()
	check(t, finish(t, sending))
	events := f.until(id, uint64(len(before)), proto.SessionStatusFailed)
	wantLabels(t, events,
		"user_message:again",
		"session_status:running",
		"error:the agent is no longer running",
		"agent_status:failed",
		"session_status:failed",
	)
}

func TestAMessageThatWaitedForAnAgentThatTakesNoInputFailsTheSession(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("work")
	agent.emit(t, startItem("i1"))
	before := f.events(id, 0, isLabel("item_started"))
	agent.deafen()
	// It waits for the turn, which then ends.
	f.send(id, "next")
	agent.emit(t, agents.TurnEnded{})
	f.events(id, uint64(len(before)), isLabel("agent_status:running"))
	agent.vanish()
	events := f.until(id, uint64(len(before)), proto.SessionStatusFailed)
	wantLabels(t, events,
		"user_message:next",
		"input_queued:turnend",
		"agent_status:idle",
		"agent_status:running",
		"error:the agent is no longer running",
		"agent_status:failed",
		"session_status:failed",
	)
}

func TestARunnerGoneAfterARestartFailsTheNextTurn(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("work")
	agent.emit(t, agents.TurnEnded{})
	before := f.until(id, 0, proto.SessionStatusReview)

	// This server has no puppet runner.
	f = f.restart(options{noPuppets: true})
	f.send(id, "again")
	events := f.until(id, uint64(len(before)), proto.SessionStatusFailed)
	wantLabels(t, events,
		"user_message:again",
		"session_status:running",
		"error:runner puppet is not available",
		"agent_status:failed",
		"session_status:failed",
	)
}

func TestAWorkingDirectoryThatCannotBeMadeFailsTheTurn(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("work")
	agent.emit(t, agents.Exited{})
	before := f.until(id, 0, proto.SessionStatusReview)
	// Something that is not a folder took the place of the session's own.
	work := core.NewHome(f.dir).WorkDir(id)
	check(t, os.RemoveAll(work))
	check(t, os.WriteFile(work, []byte("not a folder"), 0o644))

	f.send(id, "again")
	all := labels(f.until(id, uint64(len(before)), proto.SessionStatusFailed))
	equal(t, len(all), 4)
	if !strings.HasPrefix(all[2], "error:the working directory cannot be used: ") {
		t.Fatal(all[2])
	}
	all[2] = "error"
	equal(t, all, []string{"user_message:again", "session_status:running", "error", "session_status:failed"})
	f.wantNoStart()
}

func TestAnAgentThatExitsCleanlyLeavesTheSessionInReviewAndCanBeResumed(t *testing.T) {
	f := newFixture(t)
	id, first := f.puppet("one shot")
	equal(t, first.params.Resume, (*string)(nil))
	announced := agents.NativeSession{ID: "conversation-1"}
	// Said again without news, it is not recorded again.
	first.emit(t, announced, announced, agents.Exited{})
	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events[4:], "agent_session", "agent_status:done", "session_status:review")

	f.send(id, "more")
	second := f.agent()
	equal(t, second.params.Resume, new("conversation-1"))
	equal(t, second.params.AgentID, first.params.AgentID)
	equal(t, second.params.StartSeq > first.params.StartSeq, true)
	equal(t, second.params.Prompt, "more")
	equal(t, second.params.AgentID, f.get(id).Agents[0].ID)
	second.emit(t, agents.TurnEnded{})
	rest := f.until(id, uint64(len(events)), proto.SessionStatusReview)
	wantLabels(t, rest, "user_message:more", "session_status:running", "agent_status:running", "agent_status:idle", "session_status:review")
}

func TestInvalidInputAndUnknownSessionsAreRejected(t *testing.T) {
	f := newFixture(t)
	for _, prompt := range []string{"", "  \n\t "} {
		_, err := f.m.CreateSession(f.ctx, request(prompt, ""))
		refused(t, err, core.Invalid, "the prompt must not be blank")
	}
	_, err := f.m.CreateSession(f.ctx, request("x", "claude"))
	refused(t, err, core.Invalid, "unknown runner claude")
	// An unknown repo, or the same repo twice, before anything is created.
	parent := t.TempDir()
	repo := f.register(parent, "api")
	unknownRepo := proto.AttachRepoRequest{RepoID: unknownID}
	for _, wanted := range [][]proto.AttachRepoRequest{
		{unknownRepo}, {attach(repo), unknownRepo}, {attach(repo), attachIn(repo, proto.RepoModeRead)},
	} {
		invalid := request("x", "")
		invalid.Repos = wanted
		_, err := f.m.CreateSession(f.ctx, invalid)
		refused(t, err, core.Invalid, "")
	}
	sessions, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, len(sessions), 0)
	equal(t, exists(parent+"/api/.git/worktrees"), false)
	// None of the refused sessions holds the repo.
	check(t, f.m.RemoveRepo(f.ctx, repo.ID))

	id := f.session("x", "")
	_, err = f.m.SendMessage(f.ctx, id, "  ", nil, nil)
	refused(t, err, core.Invalid, "the message must not be blank")

	_, err = f.m.Get(f.ctx, unknownID)
	refused(t, err, core.NotFound, "")
	_, err = f.m.SendMessage(f.ctx, unknownID, "hi", nil, nil)
	refused(t, err, core.NotFound, "")
	refused(t, f.m.Stop(f.ctx, unknownID), core.NotFound, "")
	refused(t, f.m.Interrupt(f.ctx, unknownID), core.NotFound, "")
	refused(t, f.m.ResolvePermission(f.ctx, unknownID, "p1", proto.PermissionDecisionAllow, nil), core.NotFound, "")
	_, err = f.m.Files(f.ctx, unknownID)
	refused(t, err, core.NotFound, "")
	_, err = f.m.TerminalDir(f.ctx, unknownID, nil)
	refused(t, err, core.NotFound, "")
}

func TestACommandQueuedForADriverThatCannotGoOnIsRefused(t *testing.T) {
	f := newFixture(t)
	// A driver that cannot load its session ends before it takes any command.
	interrupted := f.m.tell(f.ctx, unknownID, (*driver).interrupt)
	refused(t, interrupted, core.Conflict, "the session is no longer active")
	_, err := f.m.AgentAskUser(f.ctx, core.AgentRef{SessionID: unknownID, AgentID: "a"}, "q", nil)
	refused(t, err, core.Conflict, "the session is no longer active")
}

func TestTitlesComeFromTheRequestOrThePrompt(t *testing.T) {
	f := newFixture(t)
	long := strings.Repeat("word ", 40)
	title := f.create(request(long, "")).Session.Title
	equal(t, len(title), 80)
	equal(t, strings.HasPrefix(long, title), true)

	titled := request("the prompt", "")
	titled.Title = new("  My title ")
	equal(t, f.create(titled).Session.Title, "My title")

	blank := request("the prompt", "")
	blank.Title, blank.Runner = new("   "), new("")
	created := f.create(blank).Session
	equal(t, created.Title, "the prompt")
	equal(t, created.Runner, "mock")
}

func TestDryRunPutsEverySessionOnTheMockRunner(t *testing.T) {
	f := start(t, t.TempDir(), options{dryRun: true})
	for _, runner := range []string{"", "puppet", "claude"} {
		created := f.create(request("x", runner)).Session
		equal(t, created.Runner, "mock")
		f.until(created.ID, 0, proto.SessionStatusReview)
		equal(t, f.get(created.ID).Agents[0].Runner, "mock")
	}
}

func TestMessagesAndStopConflictOnceASessionIsDone(t *testing.T) {
	f := newFixture(t)
	id := f.session("x", "")
	f.until(id, 0, proto.SessionStatusReview)
	f.append(id, &proto.EventSessionStatus{Status: proto.SessionStatusDone})
	head := f.get(id).Session.HeadSeq
	_, err := f.m.SendMessage(f.ctx, id, "one more thing", nil, nil)
	refused(t, err, core.Conflict, "the session is done")
	refused(t, f.m.Stop(f.ctx, id), core.Conflict, "")
	refused(t, f.m.Interrupt(f.ctx, id), core.Conflict, "")
	equal(t, f.get(id).Session.HeadSeq, head)
}

// append writes to a session's log behind its driver's back.
func (f *fixture) append(id string, body proto.EventBody) *proto.Event {
	f.t.Helper()
	event, err := f.m.store.Append(f.ctx, id, store.EventDraft{Body: body})
	check(f.t, err)
	return event
}

func TestUnarchivingADoneSessionReturnsItToReviewCausedByNoInput(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("work")
	agent.emit(t, agents.TurnEnded{})
	f.until(id, 0, proto.SessionStatusReview)
	// Its driver still remembers the input of the last turn.
	check(t, f.m.tell(f.ctx, id, func(d *driver) error { return d.setStatus(proto.SessionStatusDone, nil) }))
	head := f.get(id).Session.HeadSeq
	check(t, f.m.SetArchived(f.ctx, id, true))
	check(t, f.m.SetArchived(f.ctx, id, false))
	events := f.log(id)[head:]
	wantLabels(t, events, "session_archived:true", "session_archived:false", "session_status:review")
	equal(t, events[2].ParentID, (*string)(nil))
}
