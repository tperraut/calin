package git

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// WorktreesDir is the folder of a repo's main checkout that holds the worktrees of Calin's
// sessions (workspace spec, section 2, "Where a worktree lives").
const WorktreesDir = ".worktrees"

// excluded is the line of `info/exclude` that keeps [WorktreesDir] out of git.
const excluded = "/.worktrees/"

// SessionWorktreePath is where a session's worktree of clone lives: `<clone>/.worktrees/<folder>`.
// folder is one plain name ([SessionFolderName] makes one): anything that could leave
// `.worktrees/` (a separator, `..`, a leading dot, an empty name) is refused.
func SessionWorktreePath(clone, folder string) (string, error) {
	plain := folder != "" && folder[0] != '-'
	for _, r := range folder {
		_, alphanumeric := lowerAlphanumeric(r)
		plain = plain && (alphanumeric || r == '-' || r == '_')
	}
	if !plain {
		return "", &InvalidPathError{folder, "not a plain folder name for a worktree"}
	}
	return filepath.Join(clone, WorktreesDir, folder), nil
}

// InWorktreesDir is true when path is a session's folder in the `.worktrees/` of clone.
func InWorktreesDir(clone, path string) bool {
	path = strings.TrimRight(path, "/")
	folder, ok := strings.CutPrefix(path, filepath.Join(clone, WorktreesDir)+"/")
	if !ok {
		return false
	}
	_, err := SessionWorktreePath(clone, folder)
	return err == nil
}

// PrepareWorktreesDir makes `<clone>/.worktrees` and keeps it out of git: `/.worktrees/` is added
// to the clone's `info/exclude` (never the tracked `.gitignore`) when it is not there yet. A
// checkout that cannot hold the folder is an error that names it: nothing falls back to another
// place.
func PrepareWorktreesDir(ctx context.Context, clone string) error {
	clone, err := workDir(clone)
	if err != nil {
		return err
	}
	dir := filepath.Join(clone, WorktreesDir)
	// A `.worktrees` the repo itself holds (a committed link, a file) would put worktrees
	// wherever it points: only a real folder, or none yet.
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		return conflict("%s is not a folder (a link or a file): Calin keeps worktrees only in a real "+
			"folder there; remove it to go on", dir)
	}
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return &IOError{"creating " + dir + " for the session's worktrees (is the checkout read-only?)", err}
	}
	return exclude(ctx, clone)
}

func exclude(ctx context.Context, clone string) error {
	name, err := readGit(clone, "rev-parse", "--git-path", "info/exclude").text(ctx)
	if err != nil {
		return err
	}
	file := joinFrom(clone, strings.TrimSpace(name))
	content, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fsError(file, err)
	}
	if !utf8.Valid(content) {
		return &IOError{file, errors.New("stream did not contain valid UTF-8")}
	}
	current := string(content)
	for _, line := range lines(current) {
		switch strings.TrimSpace(line) {
		case excluded, ".worktrees/", ".worktrees", "/.worktrees":
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o777); err != nil {
		return fsError(filepath.Dir(file), err)
	}
	if current != "" && !strings.HasSuffix(current, "\n") {
		current += "\n"
	}
	current += "# Calin's session worktrees\n" + excluded + "\n"
	if err := os.WriteFile(file, []byte(current), 0o666); err != nil {
		return fsError(file, err)
	}
	return nil
}
