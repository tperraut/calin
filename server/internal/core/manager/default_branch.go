package manager

import (
	"context"
	"time"

	"calin/internal/core"
	"calin/internal/core/repos"
	"calin/internal/git"
	"calin/internal/proto"
)

func (m *Manager) RepoBranches(ctx context.Context, id string) ([]string, error) {
	clone, err := m.repos.CloneOf(id)
	if err != nil {
		return nil, err
	}
	branches, err := git.RemoteBranches(ctx, clone, remote)
	return branches, core.GitFailure(err)
}

// cloneWithOwnDefault is the clone of a repo whose default branch the clone alone records.
func (m *Manager) cloneWithOwnDefault(id string) (string, error) {
	clone, err := m.repos.CloneOf(id)
	if err != nil {
		return "", err
	}
	if repo := m.repos.Get(id); repo != nil && repo.DeclaredDefaultBranch != nil {
		return "", conflict("%s has its default branch in the home repo's %s: change it there", repo.Name, repos.HomeFilePath)
	}
	return clone, nil
}

func (m *Manager) RefreshDefaultBranch(ctx context.Context, id string) ([]proto.Repo, error) {
	clone, err := m.cloneWithOwnDefault(id)
	if err != nil {
		return nil, err
	}
	if !m.registry.DryRun() {
		ctx = context.WithoutCancel(ctx)
		if _, err := git.RefreshDefaultBranch(ctx, clone, remote, 2*time.Minute); err != nil {
			return nil, core.GitFailure(err)
		}
	}
	return m.rereadRepos(ctx)
}

func (m *Manager) SetDefaultBranch(ctx context.Context, id, branch string) ([]proto.Repo, error) {
	clone, err := m.cloneWithOwnDefault(id)
	if err != nil {
		return nil, err
	}
	ctx = context.WithoutCancel(ctx)
	if err := git.SetDefaultBranch(ctx, clone, remote, branch); err != nil {
		return nil, core.GitFailure(err)
	}
	return m.rereadRepos(ctx)
}

func (m *Manager) rereadRepos(ctx context.Context) ([]proto.Repo, error) {
	if err := m.repos.Refresh(ctx, m.Settings()); err != nil {
		return nil, err
	}
	return m.ListRepos(), nil
}
