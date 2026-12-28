package manager

import (
	"context"
	"log/slog"
	"slices"

	"calin/internal/proto"
)

func (m *Manager) SetTerminalCheck(open func(string) bool) {
	m.terminalOpen.Store(&open)
}

func (m *Manager) freeBuildFoldersLater(id string) {
	m.background.start(func(ctx context.Context) {
		if err := m.freeBuildFolders(ctx, id); err != nil {
			slog.Warn("could not free the build folders", "session", id, "err", err)
		}
	})
}

func (m *Manager) freeBuildFolders(ctx context.Context, archived string) error {
	if imported, err := m.isImported(archived); err != nil || imported {
		return err
	}
	root, err := m.Get(ctx, archived)
	if err != nil {
		return err
	}
	protected, err := m.protectedFolders(ctx)
	if err != nil {
		return err
	}
	children, err := m.descendants(ctx, archived)
	if err != nil {
		return err
	}
	for _, session := range append([]proto.Session{root.Session}, children...) {
		more, err := m.freeSessionFolders(ctx, archived, session.ID, protected)
		if err != nil || !more {
			return err
		}
	}
	return nil
}

func (m *Manager) freeSessionFolders(ctx context.Context, archived, id string, protected map[string]bool) (bool, error) {
	if imported, err := m.isImported(id); err != nil || imported {
		return true, err
	}
	if open := m.terminalOpen.Load(); open != nil && (*open)(id) {
		return true, nil
	}
	detail, err := m.Get(ctx, id)
	if err != nil {
		return false, err
	}
	for _, repo := range detail.Repos {
		if repo.Mode != proto.RepoModeWrite || repo.Branch == nil || protected[repo.Path] {
			continue
		}
		current, err := m.Get(ctx, archived)
		if err != nil || !current.Session.Archived {
			return false, err
		}
		more, err := m.freeRepoFolders(context.WithoutCancel(ctx), archived, id, repo)
		if err != nil || !more {
			return false, err
		}
	}
	return true, nil
}

func (m *Manager) freeRepoFolders(ctx context.Context, archived, id string, repo proto.SessionRepo) (bool, error) {
	done, err := ask(ctx, m, id, func(d *driver) (freedWorktree, error) {
		return d.freeBuildFolders(repo.ID)
	})
	if err != nil {
		slog.Warn("could not free the build folders", "session", id, "repo", repo.Name, "err", err)
		return true, nil
	}
	for _, kept := range done.folders.Kept {
		slog.Info("a build folder stays", "session", id, "repo", repo.Name, "path", kept.Path, "reason", kept.Reason)
	}
	if len(done.folders.Freed) == 0 && done.clean == nil {
		return true, nil
	}
	stillArchived, err := ask(ctx, m, archived, func(d *driver) (bool, error) {
		event := &proto.EventBuildFoldersFreed{WorktreeSessionID: id, SessionRepoID: repo.ID, RepoName: repo.Name, Clean: done.clean, Folders: []string{}}
		for _, folder := range done.folders.Freed {
			event.Bytes += folder.Bytes
			event.Folders = append(event.Folders, folder.Path)
		}
		if _, err := d.append(byCalin(event, nil)); err != nil {
			return false, err
		}
		now, err := m.Get(d.ctx, archived)
		return err == nil && now.Session.Archived, err
	})
	if err != nil {
		return false, err
	}
	if !stillArchived {
		m.setUpAgain(ctx, proto.WorktreeRef{SessionID: id, SessionRepoID: repo.ID})
	}
	return stillArchived, nil
}

func (m *Manager) setUpFreedLater(id string) {
	m.background.start(func(ctx context.Context) {
		events, err := m.backlog(ctx, id)
		if err != nil {
			slog.Warn("could not set the freed repos up again", "session", id, "err", err)
			return
		}
		var freed []proto.WorktreeRef
		archived := false
		for _, event := range events {
			if body, ok := event.Body.(*proto.EventSessionArchived); ok {
				archived = body.Archived
				if archived {
					freed = nil
				}
			} else if body, ok := event.Body.(*proto.EventBuildFoldersFreed); ok {
				ref := proto.WorktreeRef{SessionID: body.WorktreeSessionID, SessionRepoID: body.SessionRepoID}
				if archived && !slices.Contains(freed, ref) {
					freed = append(freed, ref)
				}
			}
		}
		for _, ref := range freed {
			m.setUpAgain(ctx, ref)
		}
	})
}

func (m *Manager) setUpAgain(ctx context.Context, ref proto.WorktreeRef) {
	detail, err := m.Get(ctx, ref.SessionID)
	if err != nil {
		return
	}
	for _, repo := range detail.Repos {
		if repo.ID != ref.SessionRepoID {
			continue
		}
		clone := m.repos.Get(repo.RepoID)
		if clone == nil || clone.Setup == nil {
			return
		}
		if err := m.RerunSetup(ctx, ref.SessionID, repo.ID); err != nil {
			slog.Info("the setup did not run again after unarchiving", "session", ref.SessionID, "repo", repo.Name, "err", err)
		}
		return
	}
}

func (m *Manager) protectedFolders(ctx context.Context) (map[string]bool, error) {
	sessions, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	protected := map[string]bool{}
	for _, s := range sessions {
		imported := s.Imported != nil && *s.Imported
		if !imported && !slices.ContainsFunc(s.AttachedRepos, func(repo proto.SessionRepoSummary) bool { return repo.Mode == proto.RepoModeLive }) {
			continue
		}
		detail, err := m.Get(ctx, s.ID)
		if err != nil {
			return nil, err
		}
		for _, repo := range detail.Repos {
			if imported || repo.Mode == proto.RepoModeLive {
				protected[repo.Path] = true
			}
		}
	}
	return protected, nil
}
