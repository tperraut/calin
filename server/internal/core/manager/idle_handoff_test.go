package manager

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

const taskChanged = "The task changed. Send your message again."

// handingOff is a server that hands a rested lead over by that policy.
func handingOff(policy IdleHandoff) options {
	return options{config: func(config *Config) { config.IdleHandoff = &policy }}
}

// handingOffAtOnce is one that starts afresh after any rest, however short.
func handingOffAtOnce() options {
	policy := DefaultIdleHandoff()
	policy.ObserveOnly, policy.MinIdle = false, 0
	return handingOff(policy)
}

func (f *fixture) askByDefault() {
	f.t.Helper()
	wanted := f.m.Settings()
	wanted.TaskPreferences = &proto.TaskPreferences{IdleHandoff: new(proto.IdleModeAsk)}
	f.configure(wanted)
}

func idleContext(tokens uint64) *proto.EventContextUsage {
	return &proto.EventContextUsage{
		UsedTokens: tokens, MaxTokens: 200_000, Categories: []proto.ContextCategory{}, Details: []proto.ContextDetail{},
	}
}

func idleConversation(id string) agents.NativeSession {
	return agents.NativeSession{ID: id, Model: new("large")}
}

func idleText(id, said string) *proto.EventItemCompleted {
	return &proto.EventItemCompleted{Item: proto.Item{
		ID: id, Status: proto.ItemStatusCompleted, Content: &proto.ContentText{Text: said},
	}}
}

// rested is the agent of a new session in review, whose conversation is worth a hand-off.
func (f *fixture) rested(repos ...proto.AttachRepoRequest) (string, *puppetAgent) {
	f.t.Helper()
	wanted := requestIn(proto.PermissionModeAsk, "Fix the parser without dependencies", "puppet")
	wanted.Repos = repos
	wanted.Model, wanted.Effort = new("large"), new(proto.EffortHigh)
	id := f.create(wanted).Session.ID
	agent := f.agent()
	agent.emit(f.t, idleConversation("original"))
	for _, dir := range append([]string{agent.params.Cwd}, agent.params.AddDirs...) {
		writeFile(f.t, dir, "parser.rs", "work in progress")
	}
	agent.event(f.t, idleText("summary", "Updated parser and tested Unicode"), idleContext(100_000))
	agent.emit(f.t, agents.TurnEnded{})
	f.until(id, 0, proto.SessionStatusReview)
	return id, agent
}

// sendReplacing sends a message that makes the server stop the agent first.
func (f *fixture) sendReplacing(id, text string, old *puppetAgent) {
	f.t.Helper()
	sending := async(func() error { return f.message(id, text) })
	old.obeyStop(f.t)
	check(f.t, finish(f.t, sending))
}

// saysAtRest emits an event of the agent's and waits until it is on record.
func (f *fixture) saysAtRest(id string, agent *puppetAgent, said agents.Output) {
	f.t.Helper()
	after := f.get(id).Session.HeadSeq
	agent.emit(f.t, said)
	f.events(id, after, func(*proto.Event) bool { return true })
}

func (f *fixture) idleReturns(id string) []*proto.EventIdleReturn {
	f.t.Helper()
	return bodiesOf[*proto.EventIdleReturn](f.log(id))
}

// wantReturn checks what the log says of the first message after a rest. A checkpoint of that many
// bytes, unless it is nil, started a fresh conversation.
func (f *fixture) wantReturn(id string, tokens uint64, checkpointBytes *uint32, reason *proto.IdleResumeReason) {
	f.t.Helper()
	events := f.log(id)
	isType := func(name string) func(*proto.Event) bool {
		return func(event *proto.Event) bool { return typeName(event) == name }
	}
	idle := slices.IndexFunc(events, isLabel("agent_status:idle"))
	decided := slices.IndexFunc(events, isType("idle_return"))
	if idle < 0 || decided < 0 {
		f.t.Fatalf("no return from idle in\n%s", strings.Join(labels(events), "\n"))
	}
	var message *proto.Event
	for _, event := range events {
		if isType("user_message")(event) {
			message = event
		}
	}
	equal(f.t, events[decided].ParentID, &message.ID)
	equal(f.t, events[decided].Body, proto.EventBody(&proto.EventIdleReturn{
		Reason:          reason,
		IdleMS:          new(message.TS - events[idle].TS),
		UsedTokens:      &tokens,
		Eligible:        checkpointBytes != nil,
		Fresh:           checkpointBytes != nil,
		CheckpointBytes: checkpointBytes,
	}))
}

func wantParts(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Fatalf("%q is missing from\n%s", part, text)
		}
	}
}

func wantNoParts(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if strings.Contains(text, part) {
			t.Fatalf("%q must not be in\n%s", part, text)
		}
	}
}

func TestSavedTaskPreferencesSurviveRestart(t *testing.T) {
	f := newFixture(t)
	wanted := f.m.Settings()
	wanted.TaskPreferences = &proto.TaskPreferences{IdleHandoff: new(proto.IdleModeAsk), CheckOutput: new(false)}
	f.configure(wanted)
	f = f.restart(options{})
	equal(t, f.m.Settings().TaskPreferences, wanted.TaskPreferences)
}

func TestAskLeavesUploadsStagedUntilASingleConfirmedSend(t *testing.T) {
	f := start(t, t.TempDir(), handingOffAtOnce())
	id, original := f.rested()
	f.askByDefault()
	shot, err := f.m.StageAttachment("test.png", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"))
	check(t, err)
	uploads := []string{shot.ID}
	before := f.log(id)
	offer, err := f.m.SendMessage(f.ctx, id, "check again", uploads, &proto.IdleCheck{})
	check(t, err)
	equal(t, offer, &proto.IdleOffer{AfterSeq: before[len(before)-1].Seq})
	equal(t, f.log(id), before)
	kept, err := f.m.Attachments(f.ctx, id)
	check(t, err)
	equal(t, len(kept), 0)
	f.wantNoStart()

	fresh := &proto.IdleFresh{Seq: offer.AfterSeq}
	sending := async(func() error {
		again, err := f.m.SendMessage(f.ctx, id, "check again", uploads, fresh)
		if again != nil {
			return errors.New("asked again")
		}
		return err
	})
	original.obeyStop(t)
	check(t, finish(t, sending))
	next := f.agent()
	equal(t, next.params.Resume, (*string)(nil))
	equal(t, strings.Count(next.params.Prompt, "check again"), 1)
	kept, err = f.m.Attachments(f.ctx, id)
	check(t, err)
	equal(t, len(kept), 1)
	_, err = f.m.SendMessage(f.ctx, id, "check again", nil, fresh)
	refused(t, err, core.Conflict, taskChanged)
}

func TestAskResumesForOlderClientsExplicitResumeAndIneligibleInput(t *testing.T) {
	f := start(t, t.TempDir(), handingOffAtOnce())
	f.askByDefault()
	for _, sent := range []struct {
		text   string
		choice proto.IdleChoice
		tokens uint64
	}{
		{text: "continue"},
		{text: "/resume continue", choice: &proto.IdleCheck{}},
		{text: "continue", choice: &proto.IdleCheck{}, tokens: 500},
	} {
		id, old := f.rested()
		if sent.tokens > 0 {
			f.saysAtRest(id, old, agents.Event{Body: idleContext(sent.tokens)})
		}
		offer, err := f.m.SendMessage(f.ctx, id, sent.text, nil, sent.choice)
		check(t, err)
		equal(t, offer, (*proto.IdleOffer)(nil))
		old.wantInput(t, agents.UserMessage("continue"))
	}
}

func TestStaleChoiceDoesNotConsumeADraft(t *testing.T) {
	f := start(t, t.TempDir(), handingOffAtOnce())
	id, old := f.rested()
	f.askByDefault()
	offer, err := f.m.SendMessage(f.ctx, id, "continue", nil, &proto.IdleCheck{})
	check(t, err)
	f.saysAtRest(id, old, agents.Event{Body: idleContext(2)})
	before := f.get(id).Session.HeadSeq
	equal(t, before, offer.AfterSeq+1)
	_, err = f.m.SendMessage(f.ctx, id, "continue", nil, &proto.IdleFresh{Seq: offer.AfterSeq})
	refused(t, err, core.Conflict, taskChanged)
	equal(t, f.get(id).Session.HeadSeq, before)
}

func TestTaskOffSurvivesRestartAndWinsOverSavedAndLaunchDefaults(t *testing.T) {
	f := start(t, t.TempDir(), handingOffAtOnce())
	wanted := request("Review the parser", "puppet")
	wanted.TaskPreferences = &proto.TaskPreferences{IdleHandoff: new(proto.IdleModeOff)}
	id := f.create(wanted).Session.ID
	old := f.agent()
	old.emit(t, idleConversation("first"))
	old.event(t, idleText("result", "Checked"), idleContext(123_456))
	old.emit(t, agents.TurnEnded{})
	f.until(id, 0, proto.SessionStatusReview)

	f = f.restart(handingOffAtOnce())
	f.askByDefault()
	offer, err := f.m.SendMessage(f.ctx, id, "go", nil, &proto.IdleCheck{})
	check(t, err)
	equal(t, offer, (*proto.IdleOffer)(nil))
	equal(t, f.agent().params.Resume, new("first"))
	equal(t, len(f.idleReturns(id)), 0)
}

func TestRestartAfterReviewUsesAFreshLeadOnceInBothWorktrees(t *testing.T) {
	f := newFixture(t)
	clones := t.TempDir()
	api, web := f.register(clones, "api"), f.register(clones, "web")
	id, old := f.rested(attach(api), attach(web))
	first := old.params
	f.shutdown()
	f = start(t, f.dir, handingOffAtOnce())
	equal(t, f.get(id).Session.Status, proto.SessionStatusReview)
	shot, err := f.m.StageAttachment("test.png", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"))
	check(t, err)
	_, err = f.m.SendMessage(f.ctx, id, "Check the result", []string{shot.ID}, nil)
	check(t, err)
	replacement := f.agent()
	next := replacement.params
	equal(t, next.Resume, (*string)(nil))
	equal(t, next.AgentID != first.AgentID, true)
	equal(t, next.Cwd, first.Cwd)
	equal(t, next.AddDirs, first.AddDirs)
	equal(t, len(next.AddDirs), 2)
	for _, dir := range []string{next.Cwd, next.AddDirs[0]} {
		content, err := os.ReadFile(filepath.Join(dir, "parser.rs"))
		check(t, err)
		equal(t, string(content), "work in progress")
		wantParts(t, *next.SystemPrompt, dir)
	}
	wantParts(t, next.Prompt, "parser.rs", "api", "web", "without dependencies", "tested Unicode")
	equal(t, next.Model, first.Model)
	equal(t, next.Effort, first.Effort)
	equal(t, next.PermissionMode, first.PermissionMode)
	equal(t, strings.Count(next.Prompt, "Check the result"), 1)
	equal(t, strings.Count(next.Prompt, shot.ID), 1)
	replacement.emit(t, idleConversation("replacement"), agents.TurnEnded{})
	f.until(id, next.StartSeq, proto.SessionStatusReview)

	// The log alone says which conversation goes on.
	f.shutdown()
	check(t, os.Remove(core.NewHome(f.dir).DBPath()))
	f = start(t, f.dir, handingOffAtOnce())
	f.send(id, "continue after restart")
	again := f.agent().params
	equal(t, again.Resume, new("replacement"))
	equal(t, again.Prompt, "continue after restart")
	equal(t, again.AgentID, next.AgentID)
	fresh := slices.DeleteFunc(f.idleReturns(id), func(returned *proto.EventIdleReturn) bool { return !returned.Fresh })
	equal(t, len(fresh), 1)
}

func TestProcessFailureOrCrashBeforeAcknowledgementPreservesTheOriginalResume(t *testing.T) {
	for _, crash := range []bool{true, false} {
		f := start(t, t.TempDir(), handingOffAtOnce())
		id, old := f.rested()
		f.sendReplacing(id, "check once", old)
		next := f.agent()
		equal(t, next.params.Resume, (*string)(nil))
		if !crash {
			next.emit(t, exitedWith("start failed"))
			f.until(id, next.params.StartSeq, proto.SessionStatusFailed)
		}
		f = f.restart(handingOffAtOnce())
		equal(t, f.get(id).Session.Status, proto.SessionStatusFailed)
		f.wantNoStart()
		f.send(id, "recover")
		retry := f.agent().params
		equal(t, retry.AgentID, old.params.AgentID)
		equal(t, retry.Resume, new("original"))
		equal(t, retry.Prompt, "recover")
	}
}

func TestStaleOrEstimatedContextAndAChangedModelKeepTheLiveConversation(t *testing.T) {
	f := start(t, t.TempDir(), handingOffAtOnce())
	estimated := idleContext(150_000)
	estimated.Estimated = true
	for _, said := range []agents.Output{
		agents.Event{Body: estimated},
		agents.Event{Body: idleContext(99_999)},
		agents.Event{Body: &proto.EventCompaction{Action: proto.CompactionActionObserved}},
		idleConversation("changed"),
		agents.NativeSession{ID: "original", Model: new("small")},
	} {
		id, agent := f.rested()
		f.saysAtRest(id, agent, said)
		f.send(id, "stay")
		agent.wantInput(t, agents.UserMessage("stay"))
		f.wantNoStart()
		// Its slot is for the next one.
		agent.vanish()
	}
}

func TestAContextUpdateWhileStoppingInvalidatesTheCheckpoint(t *testing.T) {
	f := start(t, t.TempDir(), handingOffAtOnce())
	id, agent := f.rested()
	sending := async(func() error { return f.message(id, "continue") })
	agent.wantInput(t, agents.Stop{})
	agent.event(t, idleContext(5))
	agent.emit(t, agents.Exited{})
	check(t, finish(t, sending))
	next := f.agent()
	equal(t, next.params.Resume, new("original"))
	equal(t, next.params.Prompt, "continue")
}

func TestWaitingForASlotNeverTurnsAQueuedMessageIntoAHandoff(t *testing.T) {
	f := start(t, t.TempDir(), handingOffAtOnce())
	f.configure(proto.Settings{MaxParallel: new(uint32(1))})
	id, agent := f.rested()
	_, busy := f.puppet("occupy slot")
	f.send(id, "wait")
	equal(t, f.get(id).Session.Status, proto.SessionStatusQueued)
	busy.emit(t, agents.TurnEnded{})
	agent.wantInput(t, agents.UserMessage("wait"))
	f.wantNoStart()
}

func TestMatchedMockTasksFinishTheFollowUpAndRereadOnBothPaths(t *testing.T) {
	for _, observeOnly := range []bool{true, false} {
		with := handingOff(IdleHandoff{ObserveOnly: observeOnly, MinTokens: 1})
		with.dryRun = true
		f := start(t, t.TempDir(), with)
		last, leads, kept := "/resume Read the result again", 2, proto.IdleResumeReasonResumeRequested
		if observeOnly {
			last, leads, kept = "Read the result again", 1, proto.IdleResumeReasonObserveOnly
		}
		id := f.session("Check the parser", "")
		turn := f.until(id, 0, proto.SessionStatusReview)
		for _, text := range []string{"Check the format", last} {
			f.send(id, text)
			turn = f.until(id, turn[len(turn)-1].Seq, proto.SessionStatusReview)
		}

		returns := f.idleReturns(id)
		equal(t, len(returns), 2)
		for at, returned := range returns {
			equal(t, returned.Eligible, true)
			equal(t, returned.CheckpointBytes != nil, true)
			// Only the first follow-up of the server that acts starts afresh.
			fresh := !observeOnly && at == 0
			equal(t, returned.Fresh, fresh)
			if fresh {
				equal(t, returned.Reason, (*proto.IdleResumeReason)(nil))
			} else {
				equal(t, returned.Reason, &kept)
			}
		}

		read, err := f.m.Usage(f.ctx, nil, nil, proto.UsageBySession, store.UsageFilter{})
		check(t, err)
		used := read.Analytics.Current
		equal(t, []uint64{used.Tasks, used.Sessions, used.FailedSessions}, []uint64{1, 1, 0})
		equal(t, []uint64{used.TokensIn, used.TokensOut}, []uint64{3600, 1050})
		equal(t, []*uint64{used.CacheRead, used.CacheWrite}, []*uint64{new(uint64(2400)), new(uint64(300))})
		processes := slices.DeleteFunc(f.get(id).Agents, func(agent proto.Agent) bool { return agent.Kind != proto.AgentKindProcess })
		equal(t, len(processes), leads)
	}
}

// fickle is a puppet runner that can stop starting agents.
type fickle struct {
	puppet
	refuses *atomic.Bool
}

func (r fickle) Start(ctx context.Context, params agents.StartParams) (*agents.Handle, error) {
	if r.refuses.Load() {
		return nil, errors.New("the test is over")
	}
	return r.puppet.Start(ctx, params)
}

func TestFailedSpawnCannotReplaceThePreviousLead(t *testing.T) {
	with := handingOffAtOnce()
	runner := fickle{puppet{id: "puppet", starts: make(chan *puppetAgent, 1)}, &atomic.Bool{}}
	with.runners = []agents.Runner{runner}
	f := start(t, t.TempDir(), with)
	f.starts = runner.starts
	id, old := f.rested()
	runner.refuses.Store(true)
	f.sendReplacing(id, "check once", old)
	detail := f.get(id)
	equal(t, detail.Session.Status, proto.SessionStatusFailed)
	equal(t, len(detail.Agents), 1)
	equal(t, detail.Agents[0].NativeSessionID, new("original"))
}

func TestASelectionBeforeDispatchKeepsTheNativeConversation(t *testing.T) {
	f := start(t, t.TempDir(), handingOffAtOnce())
	id, old := f.rested()
	check(t, f.m.SetModel(f.ctx, id, new("small")))
	f.sendReplacing(id, "continue", old)
	next := f.agent().params
	equal(t, next.Model, new("small"))
	equal(t, next.Resume, new("original"))
	equal(t, next.Prompt, "continue")
}

func TestACleanTurnWithoutANewReadingNeverInheritsThePreviousOne(t *testing.T) {
	f := start(t, t.TempDir(), handingOffAtOnce())
	id, old := f.rested()
	after := f.get(id).Session.HeadSeq
	f.send(id, "/resume stay")
	old.wantInput(t, agents.UserMessage("stay"))
	old.event(t, idleText("next", "One more change"))
	old.emit(t, agents.TurnEnded{})
	f.until(id, after, proto.SessionStatusReview)
	f.send(id, "more")
	old.wantInput(t, agents.UserMessage("more"))
}

func TestWorkingChildKeepsTheLeadsConversationOpen(t *testing.T) {
	f := start(t, t.TempDir(), handingOffAtOnce())
	id, old := f.rested()
	root := core.AgentRef{SessionID: id, AgentID: old.params.AgentID}
	_, err := f.m.AgentDispatch(f.ctx, root, "review", "Review the fix", nil, ChildSpec{})
	check(t, err)
	f.agent()
	f.send(id, "stay")
	old.wantInput(t, agents.UserMessage("stay"))
}

func TestProgressFollowedByAFailedToolOrInterruptIsNotAResult(t *testing.T) {
	policy := DefaultIdleHandoff()
	policy.MinIdle = 0
	f := start(t, t.TempDir(), handingOff(policy))
	for _, interrupted := range []bool{false, true} {
		id, agent := f.puppet("Fix the parser")
		agent.emit(t, idleConversation("original"))
		agent.event(t, idleText("progress", "Starting checks"), idleContext(120_000))
		reason := proto.IdleResumeReasonMissingResult
		if interrupted {
			reason = proto.IdleResumeReasonInterrupted
			f.events(id, 0, isLabel("context_usage"))
			check(t, f.m.Interrupt(f.ctx, id))
			agent.wantInput(t, agents.Interrupt{})
		} else {
			agent.event(t, completedTool("make check", proto.ToolKindExecute, proto.ItemStatusFailed))
		}
		agent.emit(t, agents.TurnEnded{})
		f.until(id, 0, proto.SessionStatusReview)
		f.send(id, "continue")
		f.wantReturn(id, 120_000, nil, &reason)
		wantReadWithoutReason(t, f.idleReturns(id)[0])
	}
}

// wantReadWithoutReason checks that a log from before `reason` existed still reads.
func wantReadWithoutReason(t *testing.T, returned *proto.EventIdleReturn) {
	t.Helper()
	written, err := json.Marshal(proto.EventBody(returned))
	check(t, err)
	var members map[string]jsontext.Value
	check(t, json.Unmarshal(written, &members))
	equal(t, string(members["reason"]), shown(returned.Reason))
	maps.DeleteFunc(members, func(name string, _ jsontext.Value) bool { return name == "reason" })
	older, err := json.Marshal(members)
	check(t, err)
	read, err := proto.Unmarshal[proto.EventBody](older)
	check(t, err)
	want := *returned
	want.Reason = nil
	equal(t, read, proto.EventBody(&want))
}

func TestAGapBeforeIdleReplaysTheMissingUsageForRecentInput(t *testing.T) {
	f := start(t, t.TempDir(), handingOff(DefaultIdleHandoff()))
	id, agent := f.puppet("Fix the parser")
	agent.emit(t, idleConversation("original"))
	f.events(id, 0, isLabel("agent_session"))
	// Behind the driver's back: it did not see this one go by.
	_, err := f.m.store.Append(f.ctx, id, store.EventDraft{Body: idleContext(120_000), AgentID: &agent.params.AgentID})
	check(t, err)
	agent.emit(t, agents.TurnEnded{})
	f.until(id, 0, proto.SessionStatusReview)
	f.send(id, "go")
	f.wantReturn(id, 120_000, nil, new(proto.IdleResumeReasonRecent))
}

func TestRecentInputRecordsTheLiveReadingWithoutReopeningTheLog(t *testing.T) {
	f := start(t, t.TempDir(), handingOff(DefaultIdleHandoff()))
	id, old := f.rested()
	f.saysAtRest(id, old, agents.Event{Body: idleContext(123_456)})
	log := core.NewHome(f.dir).LogPath(id)
	moved := filepath.Join(f.dir, "open-log")
	check(t, os.Rename(log, moved))
	f.send(id, "go")
	check(t, os.Rename(moved, log))
	old.wantInput(t, agents.UserMessage("go"))
	f.wantReturn(id, 123_456, nil, new(proto.IdleResumeReasonRecent))
}

func TestOnlyTheLastReadingAfterIdleCountsAndTheEventTimesMeasureTheGap(t *testing.T) {
	f := start(t, t.TempDir(), handingOffAtOnce())
	id, old := f.rested()
	f.saysAtRest(id, old, agents.Event{Body: idleContext(100_001)})
	f.sendReplacing(id, "go", old)
	next := f.agent().params
	f.wantReturn(id, 100_001, new(uint32(len(next.Prompt)-len("go"))), nil)
}

func TestBothThresholdsAreInclusive(t *testing.T) {
	policy := DefaultIdleHandoff()
	for _, ms := range []int64{0, 3_599_999, 3_600_000, 3_600_001} {
		for _, used := range []uint64{50, 99_999, 100_000, 100_001} {
			equal(t, policy.refuses(&ms, &used) == nil, ms >= 3_600_000 && used >= 100_000)
		}
	}
	long, full := new(int64(4_000_000)), new(uint64(110_000))
	equal(t, policy.refuses(long, nil), new(proto.IdleResumeReasonMissingContext))
	equal(t, policy.refuses(nil, full), new(proto.IdleResumeReasonStale))
	equal(t, policy.refuses(long, new(uint64(1))), new(proto.IdleResumeReasonSmallContext))
}

func TestASubagentAtWorkInTheBackgroundKeepsTheLeadsConversationOpen(t *testing.T) {
	f := start(t, t.TempDir(), handingOffAtOnce())
	id, old := f.rested()
	f.saysAtRest(id, old, agents.SubagentStart{Key: "s1", Role: "general-purpose", Description: "look around"})
	f.send(id, "stay")
	old.wantInput(t, agents.UserMessage("stay"))
	f.wantNoStart()
	equal(t, len(f.idleReturns(id)), 0)
}
