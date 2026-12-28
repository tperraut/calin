package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// CloneRepo clones url into dest, which must be absolute and must not exist yet. Missing parent
// directories are created.
//
// Nothing is ever asked on a terminal: a remote that wants a password is a failure. When the
// clone fails or is cancelled, whatever it left at dest is removed.
//
// A [ConflictError] when something already is at dest, which is then left alone. A
// [CommandError] with git's own words when the clone fails.
func CloneRepo(ctx context.Context, url, dest string) (CloneInfo, error) {
	dest, err := absolutize(dest)
	if err != nil {
		return CloneInfo{}, err
	}
	// Clean: with a trailing slash, a plain file would look absent here and be removed below.
	if _, err := os.Lstat(filepath.Clean(dest)); err == nil {
		return CloneInfo{}, conflict("%s already exists", dest)
	}
	parent := filepath.Dir(dest)
	if parent == dest {
		return CloneInfo{}, conflict("%s cannot hold a clone", dest)
	}
	if err := os.MkdirAll(parent, 0o777); err != nil {
		return CloneInfo{}, fsError(parent, err)
	}
	if parent, err = workDir(parent); err != nil {
		return CloneInfo{}, err
	}

	// `--`: a URL that starts with a hyphen is still a URL, not an option.
	_, err = noSSHPrompt(writeGit(parent, "clone", "--quiet", "--", url, dest)).run(ctx)
	var info CloneInfo
	if err == nil {
		info, err = InspectClone(ctx, dest)
	}
	if err != nil {
		// Best effort: the failure to report is the clone's.
		_ = os.RemoveAll(dest)
		return CloneInfo{}, cloneError(url, err)
	}
	return info, nil
}

// cloneError is the error a failed clone of url reports.
func cloneError(url string, err error) error {
	// git's words for a local path that is no repository.
	if refused, is := errors.AsType[*NotARepositoryError](err); is {
		return &CommandError{"git clone " + url, refused.Reason}
	}
	return err
}
