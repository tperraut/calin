package manager

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/files"
	"calin/internal/git"
	"calin/internal/proto"
)

// isImported is true for a session copied from another data directory. Its worktrees and branches
// belong to the tasks of that one.
func (m *Manager) isImported(sessionID string) (bool, error) {
	_, err := os.Lstat(m.store.Home().ImportedPath(sessionID))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, core.Storage(err)
	}
}

// refuseImported is asked before anything changes a session or its files.
func isImport(s *proto.Session) bool { return s.Imported != nil && *s.Imported }

func (m *Manager) refuseImported(sessionID string) error {
	imported, err := m.isImported(sessionID)
	if err != nil {
		return err
	}
	if imported {
		return core.ReadOnlyImport()
	}
	return nil
}

// refuseHeld refuses to attach the worktree of an imported task, even to read: a check or a terminal
// there can still write. It also refuses to work on a branch one holds. branch is that of the task's
// own worktree, for a `write` repo.
func (m *Manager) refuseHeld(ctx context.Context, repo *proto.Repo, mode proto.RepoMode, branch string) error {
	held, err := m.store.ImportedWorktrees(ctx)
	if err != nil {
		return err
	}
	if err := m.refuseWithin(held, repo.Path); err != nil {
		return err
	}
	if len(held) == 0 {
		return nil
	}
	switch mode {
	case proto.RepoModeRead:
		return nil
	case proto.RepoModeWrite:
	case proto.RepoModeLive:
		if branch, err = git.CurrentBranch(ctx, repo.Path); err != nil {
			return core.GitFailure(err)
		}
	}
	for _, worktree := range held {
		if branch == "" || worktree.Branch != branch {
			continue
		}
		same, err := m.sameClone(ctx, repo, worktree)
		if err != nil {
			return core.GitFailure(err)
		}
		if same {
			return conflict("the branch %s of %s is that of a task imported from the Rust server", branch, repo.Name)
		}
	}
	return nil
}

// refusePath refuses a path in the worktree or the session folder of an imported task.
func (m *Manager) refusePath(ctx context.Context, path string) error {
	held, err := m.store.ImportedWorktrees(ctx)
	if err != nil {
		return err
	}
	return m.refuseWithin(held, path)
}

func (m *Manager) refuseWithin(held []store.ImportedWorktree, path string) error {
	real, err := files.Resolve(path)
	if err != nil {
		return core.Storage(err)
	}
	sessions, err := files.Resolve(m.store.Home().SessionsDir())
	if err != nil {
		return core.Storage(err)
	}
	if inside, ok := strings.CutPrefix(real, sessions+string(filepath.Separator)); ok {
		id, _, _ := strings.Cut(inside, string(filepath.Separator))
		imported, err := m.isImported(id)
		if err != nil {
			return err
		}
		if imported {
			return conflict("%s is in the folder of a task imported from the Rust server", path)
		}
	}
	for _, worktree := range held {
		root, err := files.Resolve(worktree.Path)
		if err != nil {
			return core.Storage(err)
		}
		if files.Within(root, real) {
			return conflict("%s is in the worktree of a task imported from the Rust server", path)
		}
	}
	return nil
}

// sameClone says whether an imported worktree is one of repo's clone, under whatever id the
// catalog has that clone.
func (m *Manager) sameClone(ctx context.Context, repo *proto.Repo, worktree store.ImportedWorktree) (bool, error) {
	places := []string{worktree.Path}
	if clone := m.repos.Get(worktree.RepoID); clone != nil {
		places = append(places, clone.Path)
	}
	if parent := filepath.Dir(worktree.Path); filepath.Base(parent) == git.WorktreesDir {
		places = append(places, filepath.Dir(parent))
	}
	ours, err := git.CommonDir(ctx, repo.Path)
	if err != nil {
		return false, err
	}
	var unreadable error
	for _, place := range places {
		if !exists(place) {
			continue
		}
		theirs, err := git.CommonDir(ctx, place)
		if err != nil {
			unreadable = err
			continue
		}
		if ours == theirs {
			return true, nil
		}
	}
	return repo.ID == worktree.RepoID, unreadable
}

func (m *Manager) refuseHeldRepos(ctx context.Context, wanted []proto.AttachRepoRequest, branches map[string]string) error {
	for _, one := range wanted {
		if repo := m.repos.Get(one.RepoID); repo != nil {
			if err := m.refuseHeld(ctx, repo, repoMode(one.Mode), branches[repo.ID]); err != nil {
				return err
			}
		}
	}
	return nil
}
