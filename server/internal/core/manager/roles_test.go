package manager

import (
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/settings"
	"calin/internal/proto"
)

func roleOf(name string, runner, model *string, effort *proto.Effort) proto.Role {
	return proto.Role{Name: name, Runner: runner, Model: model, Effort: effort, Instructions: "Act as the " + name + "."}
}

func agentRole(name, runner, agent string) proto.Role {
	role := roleOf(name, &runner, nil, nil)
	role.Agent = &agent
	return role
}

func (f *fixture) withRoles(roles ...proto.Role) {
	f.t.Helper()
	f.configure(proto.Settings{Roles: &roles})
}

func inRole(role, prompt, runner string) proto.CreateSessionRequest {
	wanted := request(prompt, runner)
	wanted.Role = &role
	return wanted
}

func TestANewLeadIsThePlannerUnlessTheRequestNamesARole(t *testing.T) {
	f := newFixture(t)
	created := f.create(request("go", "puppet")).Session
	equal(t, created.Role, new("planner"))
	planner := f.agent()
	wantParts(t, *planner.params.SystemPrompt, "## Your role: planner")
	planner.emit(t, agents.TurnEnded{})
	f.until(created.ID, 0, proto.SessionStatusReview)
	lead := f.get(created.ID).Agents[0]
	equal(t, lead.TeamRole, new("planner"))
	equal(t, lead.Role, "lead")

	// A named role brings its runner, model and effort; the request's own win.
	f.withRoles(roleOf("reviewer", new("puppet"), new("big"), new(proto.EffortLow)))
	wanted := inRole("reviewer", "look", "")
	wanted.Effort = new(proto.EffortXhigh)
	created = f.create(wanted).Session
	equal(t, created.Runner, "puppet")
	equal(t, created.Model, new("big"))
	equal(t, created.Effort, new(proto.EffortXhigh))
	team, err := f.m.Team(f.ctx, created.ID)
	check(t, err)
	equal(t, team[0].SelectedModel, new("big"))
	equal(t, created.Role, new("reviewer"))
	wantParts(t, *f.agent().params.SystemPrompt, "Act as the reviewer.")

	// Another runner than the role's: the role's model means nothing there.
	created = f.create(inRole("reviewer", "look", "mock")).Session
	equal(t, created.Runner, "mock")
	equal(t, []*string{created.Model, created.SelectedModel}, []*string{nil, nil})
	equal(t, created.Effort, (*proto.Effort)(nil))

	// No planner in the settings: no role. An unknown one is refused.
	equal(t, f.create(request("go", "")).Session.Role, (*string)(nil))
	_, err = f.m.CreateSession(f.ctx, inRole("poet", "go", ""))
	refused(t, err, core.Invalid, "no role is named poet; the roles are: reviewer")
}

func TestAChildIsDispatchedInARole(t *testing.T) {
	f := newFixture(t)
	f.m.SetToolEndpoint(toolsBase)
	f.withRoles(roleOf("coder", nil, nil, new(proto.EffortMedium)))
	_, lead := f.puppet("start")
	dispatched, err := f.m.AgentDispatch(f.ctx, lead.caller(), "Part A", "Do A.", nil, ChildSpec{Role: new("coder")})
	check(t, err)
	equal(t, dispatched.Session.Role, new("coder"))
	equal(t, dispatched.Session.Effort, new(proto.EffortMedium))
	child := f.agent().params
	equal(t, child.Effort, new(proto.EffortMedium))
	wantParts(t, *child.SystemPrompt, "## Your role: coder\n\nAct as the coder.")

	_, err = f.m.AgentDispatch(f.ctx, lead.caller(), "Part B", "Do B.", nil, ChildSpec{Role: new("poet")})
	refused(t, err, core.Invalid, "no role is named poet; the roles are: coder")
}

// withClaudeAgent is a server whose Claude folder holds the agent `checker`, and whose runner named
// `claude` is the puppet.
func withClaudeAgent(t *testing.T) *fixture {
	t.Helper()
	claude := t.TempDir()
	writeFile(t, claude, "agents/checker.md", "---\nname: checker\ndescription: Checks.\n---\n")
	f := start(t, t.TempDir(), options{
		puppetID: agents.ClaudeID,
		config:   func(config *Config) { config.ClaudeDir = claude },
	})
	f.m.SetToolEndpoint(toolsBase)
	return f
}

func TestARoleRunsASessionAsItsClaudeAgentOnlyOnClaude(t *testing.T) {
	f := withClaudeAgent(t)
	f.withRoles(
		agentRole("planner", agents.ClaudeID, "checker"),
		agentRole("other", "broken", "checker"),
		roleOf("plain", new(agents.ClaudeID), nil, nil),
	)

	// The planner is the default role: its agent reaches the runner.
	f.create(request("go", ""))
	equal(t, f.agent().params.Agent, new("checker"))

	// A role without an agent changes nothing.
	f.create(inRole("plain", "go", ""))
	equal(t, f.agent().params.Agent, (*string)(nil))

	// The agent goes only to Claude: any other runner never sees it, and the session is not refused
	// for it.
	other := f.create(inRole("other", "go", "")).Session
	equal(t, other.Runner, "broken")
	setup, err := f.m.store.Setup(f.ctx, other.ID)
	check(t, err)
	equal(t, setup.Agent, (*string)(nil))
}

func TestARoleWhoseAgentIsGoneIsRefusedOnClaude(t *testing.T) {
	f := withClaudeAgent(t)
	f.withRoles(agentRole("planner", agents.ClaudeID, "ghost"), roleOf("coder", new(agents.ClaudeID), nil, nil))
	_, err := f.m.CreateSession(f.ctx, request("go", ""))
	refused(t, err, core.Invalid, "the role planner runs as the agent ghost, which Claude Code does not list here")

	// The same goes for a child dispatched in that role.
	f.create(inRole("coder", "go", ""))
	lead := f.agent()
	f.withRoles(agentRole("coder", agents.ClaudeID, "ghost"))
	_, err = f.m.AgentDispatch(f.ctx, lead.caller(), "Part", "Do it.", nil, ChildSpec{Role: new("coder")})
	refused(t, err, core.Invalid, "the role coder runs as the agent ghost, which Claude Code does not list here")
}

func TestAChildInARoleRunsAsTheRolesAgent(t *testing.T) {
	f := withClaudeAgent(t)
	f.withRoles(agentRole("coder", agents.ClaudeID, "checker"))
	f.create(request("start", agents.ClaudeID))
	lead := f.agent()
	equal(t, lead.params.Agent, (*string)(nil))
	_, err := f.m.AgentDispatch(f.ctx, lead.caller(), "Part A", "Do A.", nil, ChildSpec{Role: new("coder")})
	check(t, err)
	equal(t, f.agent().params.Agent, new("checker"))
}

func (f *fixture) rolePrompt(name string, asChild bool) string {
	f.t.Helper()
	told, err := f.m.RolePrompt(f.ctx, name, asChild)
	check(f.t, err)
	return told
}

func TestTheSettingsPreviewWhatARoleIsToldAsALeadAndAsAChild(t *testing.T) {
	f := newFixture(t)
	f.m.SetToolEndpoint(toolsBase)
	lead := f.rolePrompt("planner", false)
	wantParts(t, lead, "running inside Calin", "## Your team", "## Your role: planner", "ask_user")
	wantNoParts(t, lead, "You are a child session")
	child := f.rolePrompt("coder", true)
	wantParts(t, child, "You are a child session", "## Your role: coder")
	// A coder may not dispatch, so it is not shown the team.
	wantNoParts(t, child, "## Your team")
	// A planner child may, and is.
	wantParts(t, f.rolePrompt("planner", true), "## Your team")
	_, err := f.m.RolePrompt(f.ctx, "nobody", false)
	refused(t, err, core.Missing, "no role is named nobody")
}

func TestANewLeadTakesTheLeadRoleTheSettingsName(t *testing.T) {
	f := newFixture(t)
	f.configure(proto.Settings{LeadRole: new("explorer")})
	equal(t, f.create(request("look", "puppet")).Session.Role, new("explorer"))
	wantParts(t, *f.agent().params.SystemPrompt, "## Your role: explorer")
}

func TestModelNamesCannotReadAsOptions(t *testing.T) {
	for _, good := range []string{"opus", "gpt-6.2-sol", "claude-opus-4-6[1m]", "us.anthropic.x:0"} {
		check(t, settings.CheckModel(good))
	}
	for _, bad := range []string{"--dangerously-skip-permissions", "-x", "a b", "a;b", "", strings.Repeat("m", 129)} {
		refused(t, settings.CheckModel(bad), core.Invalid, "")
	}
}
