package manager

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/settings"
	"calin/internal/core/store"
	"calin/internal/proto"
)

// CreateSession creates a session and returns it as soon as its prompt is recorded, with status
// `queued`. Its repos are then prepared and its lead agent started in the background, or its
// workflow when it names one; all of it shows up as events. With every slot taken it stays `queued`
// until one is free (the "queue" semantics in `calin-proto/src/api.rs`). Invalid also for a
// workflow that is unknown or does not validate.
func (m *Manager) CreateSession(ctx context.Context, request proto.CreateSessionRequest) (*proto.SessionDetail, error) {
	return m.create(ctx, request, nil, nil)
}

// create is CreateSession, for an automation when automationID is set, working on branches (by repo
// id) instead of its own branch where given.
func (m *Manager) create(ctx context.Context, request proto.CreateSessionRequest, automationID *string, branches map[string]string) (*proto.SessionDetail, error) {
	from, err := issuesAsked(&request)
	if err != nil {
		return nil, err
	}
	// An issue can stand in for the prompt (integrations spec, section 2).
	if isBlank(request.Prompt) && len(from) == 0 {
		return nil, invalid("the prompt must not be blank")
	}
	workflow, err := m.workflows.Resolve(request.Workflow)
	if err != nil {
		return nil, err
	}
	role, err := m.leadRole(request.Role)
	if err != nil {
		return nil, err
	}
	choice := choice{runner: request.Runner, model: request.Model, effort: request.Effort}
	if role != nil {
		choice.apply(role)
	}
	runner, model, effort, err := m.runnerAndModel(choice)
	if err != nil {
		return nil, err
	}
	setup := store.SessionSetup{
		TaskPreferences: request.TaskPreferences,
		Model:           model,
		Effort:          effort,
		Branches:        branches,
	}
	if role != nil {
		setup.Role = &role.Name
		setup.Instructions = settings.Filled(&role.Instructions)
		if setup.Agent, err = m.roleAgent(role.Name, role.Agent, runner.ID()); err != nil {
			return nil, err
		}
	}
	issues, issuesText, err := m.startFromIssues(ctx, from, &request)
	if err != nil {
		return nil, err
	}
	setup.Repos, setup.Context = request.Repos, issuesText
	if setup.Attachments, err = m.staged(request.Attachments); err != nil {
		return nil, err
	}
	// Before anything is created: every repo must exist, once.
	release, err := m.repos.Reserve(repoIDs(request.Repos))
	if err != nil {
		return nil, err
	}
	if err := m.refuseHeldRepos(ctx, request.Repos, branches); err != nil {
		release()
		return nil, err
	}
	created := &store.NewSession{
		Title:          titleOf(&request, issues),
		Prompt:         request.Prompt,
		Runner:         runner.ID(), // In dry run, the mock.
		PermissionMode: m.permissionMode(request.PermissionMode),
		AutoResume:     request.AutoResume,
		Advisor:        request.Advisor,
		AutomationID:   automationID,
		SessionSetup:   setup,
	}
	if workflow != nil {
		created.Workflow = &workflow.ID
	}
	if len(issues) > 0 {
		created.Issue = &issues[0]
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, err
	}
	// From here on the session exists, whatever becomes of the request.
	kept := context.WithoutCancel(ctx)
	session, err := m.store.CreateSession(kept, created)
	if err != nil {
		release()
		return nil, err
	}
	if err := m.attachments.Take(session.ID, setup.Attachments); err != nil {
		// Its agent is told the paths anyway.
		slog.Error("could not keep the attachments", "session", session.ID, "err", err)
	}
	if err := m.linkStartedFrom(kept, session.ID, issues); err != nil {
		// Its agent has every issue's text anyway.
		slog.Error("could not link the other issues", "session", session.ID, "err", err)
	}
	return m.start(ctx, session.ID, launchOrder{runner: runner, repos: release, workflow: workflow})
}

// titleOf is the title given; else the first issue names the task; else its prompt does.
func titleOf(request *proto.CreateSessionRequest, issues []proto.IssueRef) string {
	if given := settings.Filled(request.Title); given != nil {
		return *given
	}
	if len(issues) > 0 {
		return core.DefaultTitle(issues[0].Title)
	}
	return core.DefaultTitle(request.Prompt)
}

func repoIDs(repos []proto.AttachRepoRequest) []string {
	ids := make([]string, len(repos))
	for i, repo := range repos {
		ids[i] = repo.RepoID
	}
	return ids
}

func (m *Manager) permissionMode(named *proto.PermissionMode) proto.PermissionMode {
	if named != nil {
		return *named
	}
	return settings.DefaultPermissionMode(m.Settings())
}

// leadRole is the role a lead is started in: the one named, else the settings' lead role when it is
// one of the roles. Invalid for a name no role has.
func (m *Manager) leadRole(named *string) (*proto.Role, error) {
	inEffect := m.Settings()
	roles := settings.Roles(inEffect)
	if name := settings.Filled(named); name != nil {
		return findRole(roles, *name)
	}
	lead := settings.LeadRole(inEffect)
	at := slices.IndexFunc(roles, func(role proto.Role) bool { return role.Name == lead })
	if at < 0 {
		return nil, nil
	}
	return &roles[at], nil
}

// runnerAndModel is what a request names, else the settings' defaults (a default runner this server
// does not have is passed over).
func (m *Manager) runnerAndModel(c choice) (agents.Runner, *string, *proto.Effort, error) {
	inEffect := m.Settings()
	named := settings.Filled(c.runner)
	if named == nil && inEffect.DefaultRunner != nil && m.registry.Resolve(inEffect.DefaultRunner) != nil {
		named = inEffect.DefaultRunner
	}
	runner, err := m.runner(named)
	if err != nil {
		return nil, nil, nil, err
	}
	// Keyed by the name asked for: in dry run every runner is the mock.
	key := runner.ID()
	if named != nil {
		key = *named
	}
	model := settings.Filled(c.model)
	if byDefault, ok := inEffect.DefaultModels[key]; ok && model == nil {
		model = &byDefault
	}
	if model != nil {
		if err := settings.CheckModel(*model); err != nil {
			return nil, nil, nil, err
		}
	}
	effort := c.effort
	if byDefault, ok := inEffect.DefaultEfforts[key]; ok && effort == nil {
		effort = &byDefault
	}
	return runner, model, effort, nil
}

// runner is the one a request names, or the default one for no name.
func (m *Manager) runner(requested *string) (agents.Runner, error) {
	requested = settings.Filled(requested)
	if runner := m.registry.Resolve(requested); runner != nil {
		return runner, nil
	}
	name := ""
	if requested != nil {
		name = *requested
	}
	return nil, core.Errorf(core.Invalid, "unknown runner %s", name)
}

// roleAgent is the Claude Code agent a role's session runs as, if any. It goes with the role only
// on Claude, like a model goes only with its own runner; and Invalid when the catalog no longer
// lists it, because Claude Code would refuse to start.
func (m *Manager) roleAgent(role string, agent *string, runnerID string) (*string, error) {
	if agent == nil || runnerID != agents.ClaudeID {
		return nil, nil
	}
	listed := slices.ContainsFunc(m.Catalog(), func(entry proto.CatalogEntry) bool {
		return entry.Kind == proto.CatalogKindAgent && entry.Name == *agent
	})
	if !listed {
		return nil, core.Errorf(core.Invalid, "the role %s runs as the agent %s, which Claude Code does not list here", role, *agent)
	}
	return agent, nil
}

// findRole is Invalid, naming the roles there are, for a name none has.
func findRole(roles []proto.Role, name string) (*proto.Role, error) {
	names := make([]string, len(roles))
	for i := range roles {
		if roles[i].Name == name {
			return &roles[i], nil
		}
		names[i] = roles[i].Name
	}
	return nil, core.Errorf(core.Invalid, "no role is named %s; the roles are: %s", name, strings.Join(names, ", "))
}

// choice is what a session is to run on, as far as it is named.
type choice struct {
	runner, model *string
	effort        *proto.Effort
}

// apply fills in the role's runner, model and effort where none is named. Its model and effort go
// only with its own runner: they mean nothing to another.
func (c *choice) apply(role *proto.Role) {
	if settings.Filled(c.runner) == nil {
		c.runner = role.Runner
	}
	if role.Runner != nil && !samePtr(c.runner, role.Runner) {
		return
	}
	if settings.Filled(c.model) == nil {
		c.model = role.Model
	}
	if c.effort == nil {
		c.effort = role.Effort
	}
}

func samePtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
