package importer

import (
	"errors"
	"os"
	"strings"
	"syscall"

	"calin/internal/core"
	"calin/internal/files"
)

func homesForImport(src, dst core.Home) (core.Home, core.Home, error) {
	source, err := files.Canonicalize(src.Root())
	if err != nil {
		return src, dst, err
	}
	target, err := files.Resolve(dst.Root())
	if err != nil {
		return src, dst, err
	}
	if err := core.RefuseRustHome(target); err != nil {
		return src, dst, err
	}
	if files.Within(source, target) || files.Within(target, source) {
		return src, dst, errors.New("target overlaps the source")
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
