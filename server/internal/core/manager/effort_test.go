package manager

import (
	"os"
	"path/filepath"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// restartedOn sends a message that needs the agent started again: agent is stopped, and the next
// one is given.
func (f *fixture) restartedOn(id string, agent *puppetAgent) *puppetAgent {
	f.t.Helper()
	sending := async(func() error { return f.message(id, "more") })
	agent.obeyStop(f.t)
	check(f.t, finish(f.t, sending))
	return f.agent()
}

func TestAnEffortChangeStartsTheLeadAgainOnItsConversation(t *testing.T) {
	f := newFixture(t)
	f.configure(proto.Settings{DefaultEfforts: map[string]proto.Effort{"puppet": proto.EffortLow}})
	created := f.create(request("go", "puppet")).Session
	equal(t, created.Effort, new(proto.EffortLow))
	id := created.ID
	first := f.agent()
	equal(t, first.params.Effort, new(proto.EffortLow))
	first.emit(t, agents.NativeSession{ID: "conversation-1"}, agents.TurnEnded{})
	events := f.until(id, 0, proto.SessionStatusReview)
	equal(t, f.get(id).Agents[0].Effort, new(proto.EffortLow))

	check(t, f.m.SetEffort(f.ctx, id, new(proto.EffortXhigh)))
	// The same again records nothing.
	check(t, f.m.SetEffort(f.ctx, id, new(proto.EffortXhigh)))
	detail := f.get(id)
	equal(t, detail.Session.Effort, new(proto.EffortXhigh))
	equal(t, detail.Agents[0].Effort, new(proto.EffortXhigh))
	equal(t, detail.Session.HeadSeq, uint64(len(events)+1))

	second := f.restartedOn(id, first).params
	equal(t, second.Effort, new(proto.EffortXhigh))
	equal(t, second.Resume, new("conversation-1"))
	equal(t, second.AgentID, first.params.AgentID)
	equal(t, second.Prompt, "more")
}

func TestAModelChangeWaitsForTheTurnAndKeepsUsageOnTheModelThatRan(t *testing.T) {
	f := newFixture(t)
	wanted := request("go", "puppet")
	wanted.Model, wanted.Effort = new("opus"), new(proto.EffortHigh)
	id := f.create(wanted).Session.ID
	first := f.agent()
	for range 2 {
		check(t, f.m.SetModel(f.ctx, id, new("sonnet")))
	}
	first.wantNoInput(t)
	first.emit(t, agents.NativeSession{ID: "conv", Model: new("opus-v1")})
	first.event(t, &proto.EventUsage{CostUSD: 1, TokensIn: 100, TokensOut: 20})
	first.emit(t, agents.TurnEnded{})
	events := f.until(id, 0, proto.SessionStatusReview)
	var changes []*proto.Event
	for _, event := range events {
		if _, changed := event.Body.(*proto.EventModelChanged); changed {
			changes = append(changes, event)
		}
	}
	wantLabels(t, changes, "model_changed:sonnet")
	equal(t, changes[0].AgentID, &first.params.AgentID)
	team, err := f.m.Team(f.ctx, id)
	check(t, err)
	equal(t, team[0].SelectedModel, new("sonnet"))
	equal(t, team[0].Model, new("opus-v1"))
	usage, err := f.m.Usage(f.ctx, nil, nil, proto.UsageByModel, store.UsageFilter{})
	check(t, err)
	equal(t, len(usage.Rows), 1)
	equal(t, usage.Rows[0].Key, "opus-v1")

	second := f.restartedOn(id, first)
	equal(t, second.params.Model, new("sonnet"))
	equal(t, second.params.Effort, first.params.Effort)
	equal(t, second.params.Resume, new("conv"))
	equal(t, second.params.AgentID, first.params.AgentID)
	second.emit(t, agents.NativeSession{ID: "conv", Model: new("sonnet-v2")}, agents.TurnEnded{})
	f.until(id, uint64(len(events)), proto.SessionStatusReview)
	detail := f.get(id)
	equal(t, detail.Session.Model, new("sonnet-v2"))
	check(t, f.m.SetModel(f.ctx, id, new("sonnet")))

	// The index is rebuilt from the logs.
	f.shutdown()
	check(t, os.Remove(filepath.Join(f.dir, "calin.db")))
	f = f.restart(options{})
	equal(t, f.get(id), detail)
	f.send(id, "after restart")
	third := f.agent().params
	equal(t, third.Model, new("sonnet"))
	equal(t, third.Resume, new("conv"))
}

func TestAQueuedMessageStartsTheNextTurnOnTheSelectedModel(t *testing.T) {
	f := newFixture(t)
	id, first := f.puppet("go")
	f.send(id, "queued")
	check(t, f.m.SetModel(f.ctx, id, new("sonnet")))
	first.emit(t, agents.TurnEnded{})
	first.obeyStop(t)
	second := f.agent().params
	equal(t, second.AgentID, first.params.AgentID)
	equal(t, second.Prompt, "queued")
	equal(t, second.Model, new("sonnet"))
}

func TestRestoringTheRunnerDefaultSurvivesRestartAndAMockReport(t *testing.T) {
	f := start(t, t.TempDir(), options{dryRun: true})
	wanted := request("go", "")
	wanted.Model = new("mock-2")
	id := f.create(wanted).Session.ID
	events := f.until(id, 0, proto.SessionStatusReview)
	check(t, f.m.SetModel(f.ctx, id, nil))
	f = f.restart(options{dryRun: true})
	f.send(id, "more")
	f.until(id, uint64(len(events)), proto.SessionStatusReview)
	team, err := f.m.Team(f.ctx, id)
	check(t, err)
	equal(t, team[0].SelectedModel, (*string)(nil))
	equal(t, team[0].Model, new("mock-1"))
	check(t, f.m.SetArchived(f.ctx, id, true))
	refused(t, f.m.SetModel(f.ctx, id, new("mock-2")), core.Conflict, "")
}

func TestTheRequestWinsOverTheDefaultAndAnArchivedSessionRefuses(t *testing.T) {
	f := start(t, t.TempDir(), options{dryRun: true})
	f.configure(proto.Settings{DefaultEfforts: map[string]proto.Effort{"mock": proto.EffortLow}})
	wanted := request("go", "")
	wanted.Effort = new(proto.EffortMedium)
	id := f.create(wanted).Session.ID
	f.until(id, 0, proto.SessionStatusReview)
	detail := f.get(id)
	equal(t, detail.Session.Effort, new(proto.EffortMedium))
	equal(t, detail.Agents[0].Effort, new(proto.EffortMedium))
	// The mock takes a change like any runner, and goes on.
	check(t, f.m.SetEffort(f.ctx, id, nil))
	f.send(id, "again")
	f.until(id, detail.Session.HeadSeq+1, proto.SessionStatusReview)
	equal(t, f.get(id).Session.Effort, (*proto.Effort)(nil))

	check(t, f.m.SetArchived(f.ctx, id, true))
	refused(t, f.m.SetEffort(f.ctx, id, new(proto.EffortHigh)), core.Conflict, "")
}
