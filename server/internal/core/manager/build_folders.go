package manager

import "log/slog"

// freeBuildFoldersLater frees the build folders of an archived task beside the caller, through
// driver.freeBuildFolders (workspace spec, section 5). The port of `build_folders.rs` does it.
func (m *Manager) freeBuildFoldersLater(sessionID string) {
	slog.Warn("could not free the build folders", "session", sessionID, "err", notPorted("freeing build folders"))
}

// setUpFreedLater runs the setup again in the worktrees whose build folders were freed. Nothing
// frees them yet.
func (m *Manager) setUpFreedLater(string) {}
