package manager

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

func TestARestartFailsInterruptedSessionsAndKeepsSettledOnes(t *testing.T) {
	f := newFixture(t)
	settled := f.session("settled", "")
	before := f.until(settled, 0, proto.SessionStatusReview)
	interrupted, agent := f.puppet("interrupted")
	agent.emit(t, startItem("i1"))
	f.events(interrupted, 0, isLabel("item_started"))
	f = f.restart(options{})

	detail := f.get(interrupted)
	equal(t, detail.Session.Status, proto.SessionStatusFailed)
	equal(t, detail.Agents[0].Status, proto.AgentStatusFailed)
	events := f.until(interrupted, 0, proto.SessionStatusFailed)
	wantLabels(t, events[4:], "item_started", "agent_status:failed", "session_status:failed")
	equal(t, events[6].Body, proto.EventBody(&proto.EventSessionStatus{Status: proto.SessionStatusFailed, Reason: new("server restarted")}))

	// The settled session is as it was and can go on with the same agent.
	detail = f.get(settled)
	equal(t, detail.Session.Status, proto.SessionStatusReview)
	equal(t, detail.Session.HeadSeq, uint64(len(before)))
	f.send(settled, "continue")
	resumed := f.until(settled, uint64(len(before)), proto.SessionStatusReview)
	wantLabels(t, resumed[:3], "user_message:continue", "session_status:running", "agent_status:running")
	items := slices.Concat(startedItems(before), startedItems(resumed))
	slices.Sort(items)
	equal(t, len(items), 16)
	equal(t, len(slices.Compact(items)), 16)
	// One lead, and the subagent of each of its two turns.
	leads := 0
	all := f.get(settled).Agents
	for _, one := range all {
		if one.Kind == proto.AgentKindProcess {
			leads++
		}
	}
	equal(t, []int{len(all), leads}, []int{3, 1})
	f.wantNoStart()
}

func TestShutdownEndsTheAgentsAndRecordsNothing(t *testing.T) {
	f := newFixture(t)
	idle := f.session("idle", "")
	f.until(idle, 0, proto.SessionStatusReview)
	busy, agent := f.puppet("busy")
	f.events(busy, 0, isLabel("agent_spawned"))
	before, err := f.m.List(f.ctx)
	check(t, err)

	f.m.Shutdown()
	// The agent's handle is closed: its runner has ended.
	equal(t, agent.handle.Send(agents.Interrupt{}), agents.ErrGone)
	after, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, after, before)
	equal(t, f.get(busy).Session.Status, proto.SessionStatusRunning)
}

func TestInterruptEndsTheTurnAndRunsTheWaitingMessageAtOnce(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("first")
	agent.emit(t, startItem("i1"))
	f.events(id, 0, isLabel("item_started"))
	f.send(id, "queued")
	check(t, f.m.Interrupt(f.ctx, id))
	agent.wantInput(t, agents.Interrupt{})
	// The turn is over when the agent says so, not before.
	equal(t, f.get(id).Session.Status, proto.SessionStatusRunning)
	agent.emit(t, agents.TurnEnded{})
	// What waited runs at once: the user does not have to write again.
	agent.wantInput(t, agents.UserMessage("queued"))
	agent.emit(t, agents.TurnEnded{})
	events := f.until(id, 0, proto.SessionStatusReview)
	wantLabels(t, events[4:],
		"item_started",
		"user_message:queued",
		"input_queued:turnend",
		// The interrupted turn ends, the waiting message's turn begins.
		"agent_status:idle",
		"agent_status:running",
		"input_handed",
		"agent_status:idle",
		"session_status:review")
	agent.wantNoInput(t)
	refused(t, f.m.Interrupt(f.ctx, id), core.Conflict, "")
}

func TestACancelledOrFailedSessionContinuesItsConversationOnAMessage(t *testing.T) {
	f := newFixture(t)
	id, first := f.puppet("first")
	equal(t, first.params.Resume, (*string)(nil))
	first.emit(t, agents.NativeSession{ID: "conversation-1", Model: new("model-a")}, agents.TurnEnded{})
	events := f.until(id, 0, proto.SessionStatusReview)
	equal(t, events[4].Body, proto.EventBody(&proto.EventAgentSession{NativeSessionID: "conversation-1", Model: new("model-a")}))
	equal(t, events[4].AgentID, &first.params.AgentID)

	// Stopped: cancelled, and the agent is gone.
	stopping := async(func() error { return f.m.Stop(f.ctx, id) })
	first.obeyStop(t)
	check(t, finish(t, stopping))
	head := f.get(id).Session.HeadSeq

	f.send(id, "carry on")
	second := f.agent()
	equal(t, second.params.Resume, new("conversation-1"))
	equal(t, second.params.AgentID, first.params.AgentID)
	equal(t, second.params.Prompt, "carry on")
	equal(t, second.params.Cwd, first.params.Cwd)
	equal(t, second.params.StartSeq > first.params.StartSeq, true)
	second.emit(t, agents.Exited{Error: new("boom")})
	rest := f.until(id, head, proto.SessionStatusFailed)
	wantLabels(t, rest, "user_message:carry on", "session_status:running", "agent_status:running", "error:boom", "agent_status:failed", "session_status:failed")

	// Failed: the same again, and the runner may move to a new conversation.
	head += uint64(len(rest))
	f.send(id, "once more")
	third := f.agent()
	equal(t, third.params.Resume, new("conversation-1"))
	equal(t, third.params.AgentID, first.params.AgentID)
	equal(t, third.params.Prompt, "once more")
	third.emit(t, agents.NativeSession{ID: "conversation-2"}, agents.TurnEnded{})
	rest = f.until(id, head, proto.SessionStatusReview)
	wantLabels(t, rest, "user_message:once more", "session_status:running", "agent_status:running", "agent_session", "agent_status:idle", "session_status:review")
	detail := f.get(id)
	equal(t, len(detail.Agents), 1)
	equal(t, detail.Agents[0].NativeSessionID, new("conversation-2"))
	// A report without a model keeps the one known.
	equal(t, detail.Agents[0].Model, new("model-a"))

	// The id is in the log: it survives the process and even the index.
	f.shutdown()
	check(t, os.Remove(filepath.Join(f.dir, "calin.db")))
	f = start(t, f.dir, options{})
	equal(t, f.get(id), detail)
	f.send(id, "after the restart")
	fourth := f.agent()
	equal(t, fourth.params.Resume, new("conversation-2"))
	equal(t, fourth.params.AgentID, first.params.AgentID)
	equal(t, fourth.params.Cwd, first.params.Cwd)
}

func TestASessionWhoseRunnerNeverStartedGetsThePromptWithTheFirstMessage(t *testing.T) {
	f := newFixture(t)
	id := f.session("the prompt", "broken")
	events := f.until(id, 0, proto.SessionStatusFailed)
	// Still broken: the session fails again, and says why again.
	f.send(id, "retry")
	rest := f.until(id, uint64(len(events)), proto.SessionStatusFailed)
	wantLabels(t, rest, "user_message:retry", "session_status:running", "error:the agent could not be started: no such binary", "session_status:failed")
}
