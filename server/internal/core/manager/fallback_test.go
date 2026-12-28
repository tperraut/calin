package manager

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

const farReset = int64(4_102_444_800_000)

func ranOutOfFiveHours() agents.LimitReached {
	return agents.LimitReached{Window: new("five_hour"), ResetsAt: new(farReset)}
}

// linesOfCalin are the manager's own lines in the transcript.
func linesOfCalin(events []*proto.Event) []string {
	var lines []string
	for _, event := range events {
		if completed, ok := event.Body.(*proto.EventItemCompleted); ok && event.AgentID == nil {
			if text, ok := completed.Item.Content.(*proto.ContentText); ok {
				lines = append(lines, text.Text)
			}
		}
	}
	return lines
}

func (f *fixture) fallBackOn(order ...proto.RunnerModel) {
	f.t.Helper()
	settings := f.m.Settings()
	settings.Fallback = proto.Fallback{Enabled: true, Order: order}
	f.configure(settings)
}

func TestALeadThatRunsOutHandsItsTurnToTheFirstUsablePair(t *testing.T) {
	f := newFixture(t)
	f.fallBackOn(
		proto.RunnerModel{Runner: "puppet", Model: new("other")},
		proto.RunnerModel{Runner: "nosuch"},
		proto.RunnerModel{Runner: "mock", Model: new("mock-2")},
	)
	id, lead := f.puppet("Make a flag")
	equal(t, lead.params.Prompt, "Make a flag")
	lead.event(t, &proto.EventItemCompleted{Item: saidItem("said", "Starting.")})
	lead.emit(t, ranOutOfFiveHours(), agents.TurnEnded{})
	lead.obeyStop(t)

	events := f.until(id, 0, proto.SessionStatusReview)
	equal(t, linesOfCalin(events), []string{"`puppet` reached its 5-hour limit; continued on `mock` · `mock-2`."})
	detail := f.get(id)
	equal(t, detail.Session.Runner, "mock")
	equal(t, detail.Session.Model, new("mock-2"))
	equal(t, detail.Agents[0].Status, proto.AgentStatusDone)
	// The spent window is on the board for the next session to skip.
	for _, board := range f.m.Limits() {
		if board.Runner == "puppet" {
			equal(t, board.Windows[0].Refused, true)
			equal(t, board.Windows[0].ResetsAt, new(farReset))
			return
		}
	}
	t.Fatal("the board does not know the spent runner")
}

func TestWithNoFallbackLeftTheSessionWaitsAndResumesTheSameTurn(t *testing.T) {
	f := newFixture(t)
	// Fallback on, but the only pair is the spent runner.
	f.fallBackOn(proto.RunnerModel{Runner: "puppet"})
	// Automatic resume off: the user's word is what resumes it.
	wanted := request("Make a flag", "puppet")
	wanted.AutoResume = new(false)
	id := f.create(wanted).Session.ID
	lead := f.agent()
	// Not waiting: a resume is refused.
	refused(t, f.m.Resume(f.ctx, id), core.Conflict, "")
	lead.emit(t, ranOutOfFiveHours(), agents.TurnEnded{})
	waiting := f.until(id, 0, proto.SessionStatusWaiting)
	equal(t, waiting[len(waiting)-1].Body, proto.EventBody(&proto.EventSessionStatus{Status: proto.SessionStatusWaiting, Reason: new("limit")}))
	equal(t, linesOfCalin(waiting), []string{
		"`puppet` reached its 5-hour limit. No fallback is free, so the session waits: resume it once the limit has reset.",
	})
	// The lead rests, alive; the user's word runs the same turn again.
	check(t, f.m.Resume(f.ctx, id))
	lead.wantInput(t, agents.UserMessage("Make a flag"))
	for _, window := range f.m.Limits()[0].Windows {
		equal(t, window.Refused, false)
	}
	lead.emit(t, agents.TurnEnded{})
	f.until(id, lastSeq(waiting), proto.SessionStatusReview)
}

func TestResumingAFailedSessionOnAnotherRunnerHandsItTheTaskInTheSameWorktree(t *testing.T) {
	f := start(t, t.TempDir(), options{puppetID: "other"})
	repo := f.register(t.TempDir(), "api")
	wanted := request("Make a flag", livePuppet)
	wanted.Model = new("large")
	wanted.Repos = []proto.AttachRepoRequest{attach(repo)}
	id := f.create(wanted).Session.ID
	first := f.agent()
	first.emit(t, agents.NativeSession{ID: "conversation-1"}, exitedWith("lost"))
	failed := f.until(id, 0, proto.SessionStatusFailed)

	check(t, f.m.ResumeOn(f.ctx, id, proto.ResumeRequest{Runner: new("other"), Model: new("small")}))
	next := f.agent()
	equal(t, next.params.Resume, (*string)(nil))
	equal(t, next.params.AgentID != first.params.AgentID, true)
	equal(t, next.params.Cwd, first.params.Cwd)
	equal(t, next.params.Model, new("small"))
	equal(t, next.params.Prompt, handoff("Make a flag", "live · large", nil, "Continue where you stopped."))
	next.emit(t, agents.TurnEnded{})
	rest := f.until(id, lastSeq(failed), proto.SessionStatusReview)
	equal(t, linesOfCalin(rest), []string{"Handed over to `other` · `small`: resumed by the user."})
	detail := f.get(id)
	equal(t, detail.Session.Runner, "other")
	equal(t, detail.Session.Model, new("small"))
	equal(t, []string{detail.Agents[0].Runner, detail.Agents[1].Runner}, []string{livePuppet, "other"})
}

func TestASecondRunOutHoldsTheTurnAndNotTheHandoffAroundIt(t *testing.T) {
	f := start(t, t.TempDir(), options{puppetID: "other"})
	f.fallBackOn(proto.RunnerModel{Runner: "other"})
	wanted := request("Make a flag", livePuppet)
	wanted.AutoResume = new(false)
	id := f.create(wanted).Session.ID
	first := f.agent()
	first.emit(t, agents.InputTaken{})
	first.event(t, &proto.EventItemCompleted{Item: saidItem("said", "The parser is half done.")})
	first.emit(t, ranOutOfFiveHours(), agents.TurnEnded{})
	first.obeyStop(t)
	second := f.agent()
	equal(t, second.params.Prompt, handoff("Make a flag", "live", new("The parser is half done."), "Make a flag"))
	second.emit(t, ranOutOfFiveHours(), agents.TurnEnded{})
	waiting := f.until(id, 0, proto.SessionStatusWaiting)
	equal(t, linesOfCalin(waiting), []string{
		"`live` reached its 5-hour limit; continued on `other`.",
		"`other` reached its 5-hour limit. No fallback is free, so the session waits: resume it once the limit has reset.",
	})
	check(t, f.m.Resume(f.ctx, id))
	second.wantInput(t, agents.UserMessage("Make a flag"))
	second.emit(t, agents.TurnEnded{})
	f.until(id, lastSeq(waiting), proto.SessionStatusReview)
}

func TestResumingOnAnotherModelKeepsTheConversation(t *testing.T) {
	f := newFixture(t)
	wanted := request("Make a flag", "puppet")
	wanted.AutoResume = new(false)
	id := f.create(wanted).Session.ID
	first := f.agent()
	first.emit(t, agents.NativeSession{ID: "conversation-1"}, ranOutOfFiveHours(), agents.TurnEnded{})
	waiting := f.until(id, 0, proto.SessionStatusWaiting)

	refused(t, f.m.ResumeOn(f.ctx, id, proto.ResumeRequest{Runner: new("nosuch")}), core.Conflict, "")
	refused(t, f.m.ResumeOn(f.ctx, id, proto.ResumeRequest{Runner: new("puppet"), Model: new("-bad")}), core.Invalid, "")
	resumed := make(chan error, 1)
	go func() {
		resumed <- f.m.ResumeOn(f.ctx, id, proto.ResumeRequest{Runner: new("puppet"), Model: new("small")})
	}()
	first.obeyStop(t)
	check(t, <-resumed)
	next := f.agent()
	equal(t, next.params.Resume, new("conversation-1"))
	equal(t, next.params.AgentID, first.params.AgentID)
	equal(t, next.params.Model, new("small"))
	next.emit(t, agents.TurnEnded{})
	rest := f.until(id, lastSeq(waiting), proto.SessionStatusReview)
	equal(t, linesOfCalin(rest), []string{"Handed over to `puppet` · `small`: resumed by the user."})
}

func TestQuickAndNoWorkflowAreASessionWithoutARun(t *testing.T) {
	f := newFixture(t)
	for _, workflow := range []*string{nil, new("quick"), new("  ")} {
		wanted := request("just do it", "")
		wanted.Workflow = workflow
		created := f.create(wanted).Session
		equal(t, created.Workflow, (*string)(nil))
		events := f.until(created.ID, 0, proto.SessionStatusReview)
		equal(t, anyLabel(events, func(label string) bool { return strings.HasPrefix(label, "workflow_") }), false)
		wantLabels(t, events[:3], "session_status:queued", "user_message:just do it", "session_status:running")
		equal(t, f.get(created.ID).Session.Workflow, (*string)(nil))
		_, err := f.m.WorkflowRun(f.ctx, created.ID)
		refused(t, err, core.Missing, "")
		// Nothing about a workflow is in what a reindex reads either.
		data, err := os.ReadFile(filepath.Join(f.dir, "sessions", created.ID, "session.json"))
		check(t, err)
		var meta map[string]any
		check(t, json.Unmarshal(data, &meta))
		equal(t, meta["workflow"], nil)
	}
	_, err := f.m.WorkflowRun(f.ctx, unknownID)
	refused(t, err, core.NotFound, "")
}
