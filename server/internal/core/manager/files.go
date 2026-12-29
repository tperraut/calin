package manager

import (
	"context"

	"calin/internal/core/workspace"
	"calin/internal/proto"
)

// Files is the session as its repos show it: changes, diffs, listings, files and where a terminal
// starts.
func (m *Manager) Files(ctx context.Context, sessionID string) (workspace.Session, error) {
	detail, err := m.Get(ctx, sessionID)
	if err != nil {
		return workspace.Session{}, err
	}
	clonePath := func(repoID string) *string {
		if repo := m.repos.Get(repoID); repo != nil {
			return &repo.Path
		}
		return nil
	}
	return workspace.Session{
		Detail:    detail,
		ClonePath: clonePath,
		SeenPulls: m.seenPulls,
		Refuse:    func(path string) error { return m.refusePath(context.WithoutCancel(ctx), path) },
	}, nil
}

// WriteFile saves a file from the editor and records the change as the user's.
func (m *Manager) WriteFile(ctx context.Context, sessionID, sessionRepoID, path string, request proto.WriteFileRequest) (proto.FileContent, error) {
	files, err := m.Files(ctx, sessionID)
	if err != nil {
		return proto.FileContent{}, err
	}
	ctx = context.WithoutCancel(ctx)
	record := func(changed proto.EventFileChanged) error {
		return m.appendDirectly(ctx, sessionID, nil, &changed)
	}
	return files.WriteFile(sessionRepoID, path, request, record, m.userSave(ctx, sessionID))
}

// TerminalDir is where a terminal of the session starts: the root of that repo, or the agent's
// working directory.
func (m *Manager) TerminalDir(ctx context.Context, sessionID string, sessionRepoID *string) (string, error) {
	if err := m.refuseImported(sessionID); err != nil {
		return "", err
	}
	files, err := m.Files(ctx, sessionID)
	if err != nil {
		return "", err
	}
	return files.TerminalDir(m.store.Home(), sessionRepoID)
}
