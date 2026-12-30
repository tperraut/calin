package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"calin/internal/process"
	"calin/internal/text"
)

const (
	// staleAfter is far longer than an update takes: a younger file may be another server's.
	staleAfter = time.Hour
	tryTimeout = 30 * time.Second
	busyFor    = 2 * time.Second
)

// Binary is the executable of this process, found once at its start.
type Binary struct {
	path string
	was  os.FileInfo
	err  error
}

// Running finds it. Later is too late: on Linux os.Executable follows a rename.
func Running() Binary {
	path, err := os.Executable()
	if err != nil {
		return Binary{err: err}
	}
	return BinaryAt(path)
}

// BinaryAt is the file path leads to, through any symlink.
func BinaryAt(path string) Binary {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return Binary{err: err}
	}
	was, err := os.Stat(real)
	return Binary{real, was, err}
}

func (b Binary) previous() string { return b.path + ".previous" }

// temporary is the pattern os.CreateTemp names a download by.
func (b Binary) temporary() string { return filepath.Base(b.path) + ".update-*.tmp" }

func (b Binary) isTemporary(name string) bool {
	prefix, suffix, _ := strings.Cut(b.temporary(), "*")
	middle, starts := strings.CutPrefix(name, prefix)
	middle, ends := strings.CutSuffix(middle, suffix)
	_, err := strconv.ParseUint(middle, 10, 64)
	return starts && ends && err == nil
}

// obstacle says why this process cannot replace its binary; empty when it can.
func (b Binary) obstacle() string {
	if b.err != nil {
		return "Calin cannot find its own binary"
	}
	// https://pubs.opengroup.org/onlinepubs/9799919799/functions/access.html: W_OK | X_OK
	if dir := filepath.Dir(b.path); syscall.Access(dir, 2|1) != nil {
		return "the user Calin runs as cannot write to " + dir + ", where its binary is"
	}
	return ""
}

// sweep removes what an update that was killed left.
func (b Binary) sweep() {
	dir := filepath.Dir(b.path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err == nil && info.Mode().IsRegular() && b.isTemporary(entry.Name()) && time.Since(info.ModTime()) > staleAfter {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
				slog.Warn("cannot remove what an earlier update left", "file", entry.Name(), "error", err)
			}
		}
	}
}

// write makes a whole file beside the binary, with its permissions. The caller renames or removes it.
func (b Binary) write(fill func(*os.File) error) (path string, err error) {
	file, err := os.CreateTemp(filepath.Dir(b.path), b.temporary())
	if err != nil {
		return "", notWritten(err)
	}
	err = fill(file)
	if err == nil {
		err = notWritten(errors.Join(file.Chmod(b.was.Mode().Perm()), file.Sync()))
	}
	if closed := file.Close(); err == nil {
		err = notWritten(closed)
	}
	if err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

func notWritten(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("the new version could not be written beside the binary: %s", text.OSError(err))
}

// tryVersion runs the file, which must say it is this version.
func tryVersion(ctx context.Context, file, want string) error {
	ctx, cancel := context.WithTimeout(ctx, tryTimeout)
	defer cancel()
	var result process.Result
	var err error
	for until := time.Now().Add(busyFor); ; {
		result, err = process.Run(ctx, exec.Command(file, "--version"), process.Options{MaxStdout: 4 << 10})
		// A child started while the file was open for writing holds it until it executes:
		// https://github.com/golang/go/issues/22315
		if !errors.Is(err, syscall.ETXTBSY) || time.Now().After(until) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		return fmt.Errorf("the new version does not run here: %s", text.OSError(err))
	}
	if !result.Status.Success() {
		return fmt.Errorf("the new version does not run here: %s", result.Status)
	}
	if said := strings.TrimSpace(string(result.Stdout)); said != "calin "+want {
		return fmt.Errorf("the new version says it is %s, not calin %s", text.Quote(said), want)
	}
	return nil
}

// put keeps the running binary as the previous one and renames file into its place.
func (b Binary) put(ctx context.Context, file string) error {
	copied, err := b.write(b.copyRunning)
	if err != nil {
		return err
	}
	if err := os.Rename(copied, b.previous()); err != nil {
		_ = os.Remove(copied)
		return notWritten(err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return b.rename(file)
}

func (b Binary) copyRunning(to *os.File) error {
	from, err := os.Open(b.path)
	if err != nil {
		return errReplaced
	}
	defer from.Close()
	if now, err := from.Stat(); err != nil || !os.SameFile(now, b.was) {
		return errReplaced
	}
	_, err = io.Copy(to, from)
	return notWritten(err)
}

var errReplaced = errors.New("the binary on disk is no longer the one this server runs: restart Calin to use it")

func (b Binary) rename(file string) error {
	if err := os.Rename(file, b.path); err != nil {
		return notWritten(err)
	}
	if dir, err := os.Open(filepath.Dir(b.path)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

// digest measures what is written through it.
type digest struct {
	to     io.Writer
	hash   hash.Hash
	size   int64
	failed error
}

func newDigest(to io.Writer) *digest { return &digest{to: to, hash: sha256.New()} }

func (d *digest) Write(p []byte) (int, error) {
	n, err := d.to.Write(p)
	d.hash.Write(p[:n])
	d.size += int64(n)
	d.failed = err
	return n, err
}
