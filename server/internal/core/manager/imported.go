package manager

import (
	"errors"
	"io/fs"
	"os"

	"calin/internal/core"
)

// isImported is true for a session copied from the Rust server's data directory (Go server spec,
// section 4). Its worktrees and branches still belong to that server.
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
func (m *Manager) refuseImported(sessionID string) error {
	imported, err := m.isImported(sessionID)
	if err != nil {
		return err
	}
	if imported {
		return core.Errorf(core.Conflict, "this task was imported from the Rust server: it can only be read here")
	}
	return nil
}
