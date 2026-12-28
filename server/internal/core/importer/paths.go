package importer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"calin/internal/core"
	"calin/internal/files"
)

func resolve(path string) (string, error) {
	if path == "" {
		return "", errors.New("empty path")
	}
	real, err := files.Canonicalize(path)
	if !errors.Is(err, os.ErrNotExist) {
		return real, err
	}
	if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
		return "", err
	}
	parent, base := filepath.Split(strings.TrimRight(path, "/"))
	if base == ".." || base == "." || base == "" {
		return "", err
	}
	if parent == "" {
		parent = "."
	}
	real, err = resolve(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(real, base), nil
}

func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

func homesForImport(src, dst core.Home) (core.Home, core.Home, error) {
	user, err := os.UserHomeDir()
	if err != nil {
		return src, dst, err
	}
	source, err := files.Canonicalize(src.Root())
	if err != nil {
		return src, dst, err
	}
	target, err := resolve(dst.Root())
	if err != nil {
		return src, dst, err
	}
	live, err := resolve(filepath.Join(user, ".calin"))
	if err != nil {
		return src, dst, err
	}
	for _, protected := range []string{source, live} {
		if inside(protected, target) || inside(target, protected) {
			return src, dst, errors.New("target overlaps the source or ~/.calin")
		}
	}
	if strings.Contains(target, "?") {
		return src, dst, errors.New("target cannot contain SQLite options")
	}
	return core.NewHome(source), core.NewHome(target), nil
}

func safeTarget(path string, dir bool) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if dir && info.IsDir() || !dir && info.Mode().IsRegular() && info.Sys().(*syscall.Stat_t).Nlink == 1 {
		return nil
	}
	return errors.New("unsafe target file or directory")
}

func checkTarget(h core.Home) error {
	for _, path := range []string{h.LockPath(), h.DBPath(), h.DBPath() + "-wal", h.DBPath() + "-shm", h.DBPath() + "-journal", h.ReposPath(), h.RepoProposalsPath(), h.SettingsPath(), h.AutomationsPath()} {
		if err := safeTarget(path, false); err != nil {
			return err
		}
	}
	if err := safeTarget(h.SessionsDir(), true); err != nil {
		return err
	}
	return checkTargetSessions(h)
}

func checkTargetSessions(h core.Home) error {
	dirs, err := os.ReadDir(h.SessionsDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		id := dir.Name()
		if !core.IsULID(id) {
			continue
		}
		if !dir.IsDir() {
			return errors.New("unsafe target session")
		}
		for _, path := range []string{h.ImportedPath(id), h.LogPath(id), h.MetaPath(id)} {
			if err := safeTarget(path, false); err != nil {
				return err
			}
		}
	}
	return nil
}
