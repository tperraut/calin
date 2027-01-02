package manager

import (
	"context"
	"log/slog"

	"calin/internal/core"
	"calin/internal/core/briefing"
	"calin/internal/proto"
)

// AgentRepo is a repo as an agent sees it through Calin's tools.
type AgentRepo struct {
	Repo proto.Repo
	// Attached is how the repo takes part in the agent's session, when it does.
	Attached *proto.SessionRepo
}

// ListRepos gives every repo this machine knows: the home repo first, then by name.
func (m *Manager) ListRepos() []proto.Repo { return m.repos.List() }

// RefreshRepos reads the home repo's `.calin/repos.yaml` again, rescans for clones and gives the
// list that results.
func (m *Manager) RefreshRepos(ctx context.Context) ([]proto.Repo, error) {
	inEffect := m.settings.Get()
	m.workflows.Reload(inEffect.HomeRepo)
	if err := m.repos.Refresh(ctx, inEffect); err != nil {
		return nil, err
	}
	return m.repos.List(), nil
}

// RepoSets are the home repo's named sets, in its order.
func (m *Manager) RepoSets() []proto.RepoSet { return m.repos.Sets() }

// CloneRepo starts cloning a declared repo into the clone root and returns at once; the repo list
// shows how it goes. Missing for an unknown id, Conflict unless the repo is declared with a URL,
// has no clone and is not being cloned already.
func (m *Manager) CloneRepo(ctx context.Context, repoID string) error {
	return m.repos.StartClone(ctx, repoID, m.settings.Get())
}

// RegisterRepo registers a local clone. Invalid when the path is not the root of a git work tree or
// the name cannot be a folder name, Conflict when the name or the clone is already registered.
func (m *Manager) RegisterRepo(ctx context.Context, request proto.RegisterRepoRequest) (proto.Repo, error) {
	name := ""
	if request.Name != nil {
		name = *request.Name
	}
	repo, err := m.repos.Register(ctx, request.Path, name)
	if err != nil || repo.DeclaredDefaultBranch == nil {
		return repo, err
	}
	if _, err := m.RefreshRepos(context.WithoutCancel(ctx)); err != nil {
		slog.Warn("could not apply a repo's declared branches", "repo", repo.Name, "err", err)
	}
	if now := m.repos.Get(repo.ID); now != nil {
		repo = *now
	}
	return repo, nil
}

// RemoveRepo forgets a repo; nothing on disk is touched. Conflict while it is attached to a session
// that is not `done`, `failed` or `cancelled`, and for a repo the home repo declares.
func (m *Manager) RemoveRepo(ctx context.Context, repoID string) error {
	return m.repos.Remove(ctx, repoID, m.store.RepoInUse)
}

// AgentRepos gives every repo, with how it takes part in the agent's session.
func (m *Manager) AgentRepos(ctx context.Context, agent core.AgentRef) ([]AgentRepo, error) {
	detail, err := m.Get(ctx, agent.SessionID)
	if err != nil {
		return nil, err
	}
	var found []AgentRepo
	for _, repo := range m.repos.List() {
		found = append(found, AgentRepo{Repo: repo, Attached: attachedAs(detail.Repos, repo.ID)})
	}
	return found, nil
}

// known is a repo of a session with what Calin knows of it now.
func (m *Manager) known(attached proto.SessionRepo) briefing.AttachedRepo {
	repo := briefing.AttachedRepo{SessionRepo: attached}
	if now := m.repos.Get(attached.RepoID); now != nil {
		repo.Known = *now
	}
	return repo
}

func attachedAs(attached []proto.SessionRepo, repoID string) *proto.SessionRepo {
	for i := range attached {
		if attached[i].RepoID == repoID {
			return &attached[i]
		}
	}
	return nil
}

// AgentAttachRepo attaches the repo called name to the agent's session, for the agent. Missing when
// no repo has that name; otherwise as AttachRepo. An agent cannot ask for `live`: editing the
// user's own checkout is for the user to decide.
func (m *Manager) AgentAttachRepo(ctx context.Context, agent core.AgentRef, name string, mode *proto.RepoMode) (AgentRepo, error) {
	if mode != nil && *mode == proto.RepoModeLive {
		return AgentRepo{}, core.Errorf(core.Invalid, "the mode must be write or read")
	}
	repo, err := m.repoNamed(name)
	if err != nil {
		return AgentRepo{}, err
	}
	attached, err := m.attach(ctx, agent.SessionID, proto.AttachRepoRequest{RepoID: repo.ID, Mode: mode}, &agent.AgentID)
	return AgentRepo{Repo: repo, Attached: &attached}, err
}

func (m *Manager) repoNamed(name string) (proto.Repo, error) {
	for _, repo := range m.repos.List() {
		if repo.Name == name {
			return repo, nil
		}
	}
	return proto.Repo{}, core.Errorf(core.Missing, "no repository is named %s; call list_repos to see the names", name)
}

// AttachRepo adds a repo to a session that is `running`, `waiting`, `review` or `done`: a worktree on the
// session's branch for `write`, the clone itself for `live` and `read`. It returns once the repo is
// ready, its setup command included. Missing for an unknown repo; Conflict in any other status,
// when the repo is already attached and when it has no clone. A repo attached `read`, other than
// the primary, can be attached again in `write` mode: the worktree then takes the place of the read
// entry.
func (m *Manager) AttachRepo(ctx context.Context, sessionID string, request proto.AttachRepoRequest) (proto.SessionRepo, error) {
	return m.attach(ctx, sessionID, request, nil)
}

func (m *Manager) attach(ctx context.Context, sessionID string, request proto.AttachRepoRequest, agentID *string) (proto.SessionRepo, error) {
	detail, err := m.Get(ctx, sessionID)
	if err != nil {
		return proto.SessionRepo{}, err
	}
	if err := refuseRepos(detail.Session.Status, detail.Session.Archived); err != nil {
		return proto.SessionRepo{}, err
	}
	request.Mode = core.ClonePtr(request.Mode)
	wanted := &attachRequest{request: request, agentID: core.ClonePtr(agentID), reply: newReply[proto.SessionRepo]()}
	err = m.post(sessionID, command{
		run:  func(d *driver) bool { return d.goesOn(d.attachOrQueue(wanted), "could not attach a repo") },
		drop: wanted.reply.drop,
	})
	if err != nil {
		return proto.SessionRepo{}, err
	}
	return wanted.reply.wait(ctx)
}
