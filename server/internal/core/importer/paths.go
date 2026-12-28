package importer

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"calin/internal/core"
	"calin/internal/files"
	"golang.org/x/sys/unix"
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

type sourceDir struct{ *os.File }

func (d sourceDir) open(name string, dir bool) (*os.File, error) {
	if !files.ValidChild(name) {
		return nil, os.ErrInvalid
	}
	var info unix.Stat_t
	if err := unix.Fstatat(int(d.Fd()), name, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, err
	}
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if dir {
		flags |= unix.O_DIRECTORY
	} else if info.Mode&unix.S_IFMT != unix.S_IFREG || info.Nlink != 1 {
		return nil, errors.New("expected a regular source file without links")
	}
	fd, err := unix.Openat(int(d.Fd()), name, flags, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	if !sameFile(fd, info) {
		f.Close()
		return nil, files.ErrSwapped
	}
	return f, nil
}

func (d sourceDir) read(name string) ([]byte, error) {
	f, err := d.open(name, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	defer f.Close()
	return io.ReadAll(f)
}

func sameFile(fd int, info unix.Stat_t) bool {
	var opened unix.Stat_t
	return unix.Fstat(fd, &opened) == nil && opened.Dev == info.Dev && opened.Ino == info.Ino
}
