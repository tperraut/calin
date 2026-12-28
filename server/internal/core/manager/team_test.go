package manager

import (
	"testing"

	"calin/internal/core/store"
	"calin/internal/proto"
)

func (f *tree) teamOptions() string {
	f.t.Helper()
	options, err := f.m.AgentTeamOptions(f.ctx, f.root.ref)
	check(f.t, err)
	return options
}

func TestTeamOptionsExcludeCodexDisplayEstimates(t *testing.T) {
	f := newTree(t)
	id := f.root.id
	record := func(draft store.EventDraft) {
		t.Helper()
		_, err := f.m.store.Append(f.ctx, id, draft)
		check(t, err)
	}
	agent := f.get(id).Agents[0]
	agent.ID, agent.Runner, agent.Model = "codex-lead", "codex", new("base")
	record(store.EventDraft{Body: &proto.EventAgentSpawned{Agent: agent}})
	usage := &proto.EventUsage{TokensIn: 100_000, TokensOut: 100_000, CacheRead: new(uint64(0))}
	record(store.EventDraft{Body: usage, AgentID: &agent.ID})
	check(t, f.m.store.SetModelPrices(f.ctx, []byte(`{"openai":{"models":{"base":{"cost":{"input":2,"output":8}}}}}`)))
	team, err := f.m.Team(f.ctx, id)
	check(t, err)
	equal(t, team[0].CostUSD, 1.0)
	contains(t, f.teamOptions(), "200000 tokens, $0.00.")
}

func TestTeamOptionsShowTheChoicesAndWhatEachSessionOfTheTeamSpent(t *testing.T) {
	f := newTree(t)
	child := f.dispatch("Child work")
	contains(t, f.teamOptions(), "## Your team", "Runners:\n- `mock`", "Spent so far:\n", `"Child work" (id `+child.id)
}
