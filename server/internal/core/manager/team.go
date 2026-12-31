package manager

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"calin/internal/core"
	"calin/internal/core/briefing"
	"calin/internal/core/settings"
	"calin/internal/core/store"
	"calin/internal/proto"
	"calin/internal/secret"
)

// Runners lists those a session can run on: what each one's CLI says, the settings' default runner
// first and its default models marked, with the output prices the catalog knows.
func (m *Manager) Runners(ctx context.Context) []proto.RunnerInfo {
	list := m.runners(ctx, m.Settings())
	prices, err := m.store.OutputPrices(ctx)
	if err != nil {
		slog.Warn("could not read the model prices", "err", err)
	}
	for _, runner := range list {
		for i := range runner.Models {
			runner.Models[i].OutputPrice = nil
			if price, known := prices[store.RunnerModel{Runner: runner.ID, Model: runner.Models[i].ID}]; known {
				runner.Models[i].OutputPrice = &price
			}
		}
	}
	return list
}

// DefaultRoles are those a new install starts with, for the settings' "Restore".
func (m *Manager) DefaultRoles() []proto.Role { return settings.Roles(proto.Settings{}) }

// RolePrompt is the whole system prompt an agent started in that role is given, as the lead of a
// task or as a child, before any repo is attached: what the settings show as "What this role is
// told". Missing for a role the settings do not have.
func (m *Manager) RolePrompt(ctx context.Context, name string, asChild bool) (string, error) {
	inEffect := m.Settings()
	roles := settings.Roles(inEffect)
	at := slices.IndexFunc(roles, func(role proto.Role) bool { return role.Name == name })
	if at < 0 {
		return "", missing("no role is named %s", name)
	}
	role := roles[at]
	prompt := promptParts{
		sessionID: "<the session's id>",
		cwd:       "<the session's worktree>",
		artifacts: "<the session's artifacts folder>",
		tools:     true,
		role:      &rolePart{name: role.Name, instructions: role.Instructions},
		model:     role.Model,
		effort:    role.Effort,
	}
	switch ids := m.registry.IDs(); {
	case role.Runner != nil:
		prompt.runner = *role.Runner
	case inEffect.DefaultRunner != nil:
		prompt.runner = *inEffect.DefaultRunner
	case len(ids) > 0:
		prompt.runner = ids[0]
	}
	if asChild {
		prompt.child = &briefing.ChildOf{ParentTitle: "the task's lead", CanDispatch: role.CanDispatch != nil && *role.CanDispatch}
	}
	return m.systemPrompt(ctx, &prompt), nil
}

// AgentTeamOptions is what an agent chooses from before it dispatches (`team_options`): its team's
// roles, runners, models and current limits, then what each session of the team spent and where it
// stands.
func (m *Manager) AgentTeamOptions(ctx context.Context, agent core.AgentRef) (string, error) {
	detail, err := m.Get(ctx, agent.SessionID)
	if err != nil {
		return "", err
	}
	session := &detail.Session
	var out strings.Builder
	out.WriteString(strings.TrimLeft(m.teamRoster(ctx, session.Runner, session.Model, session.Effort), " \n"))
	out.WriteString("\nSpent so far:\n")
	team, err := m.store.Team(ctx, agent.SessionID, store.ReportedCost)
	if err != nil {
		return "", err
	}
	for _, member := range team {
		out.WriteString(briefing.MemberLine(member))
	}
	return out.String(), nil
}

// AgentForToken is the running agent a token was given to, if there is one.
func (m *Manager) AgentForToken(token secret.Secret) (core.AgentRef, bool) {
	return m.tokens.Agent(token)
}
