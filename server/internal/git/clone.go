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
	op, err := begin(ctx)
	if err != nil {
		return CloneInfo{}, err
	}
	dest, err = absolutize(dest)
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

	_, err = noSSHPrompt(writeGit(op, parent, "clone", "--quiet", "--", url, dest)).run()
	var info CloneInfo
	if err == nil {
		info, err = InspectClone(op, dest)
	}
	if err != nil {
		_ = resolved{root: parent, abs: joinFrom(parent, filepath.Base(dest))}.removeFolder(op)
		return CloneInfo{}, cloneError(url, err)
	}
	return info, nil
}

func cloneError(url string, err error) error {
	if refused, is := errors.AsType[*NotARepositoryError](err); is {
		return &CommandError{"git clone " + url, refused.Reason}
	}
	return err
}
