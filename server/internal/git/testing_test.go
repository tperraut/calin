package git

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"calin/internal/process"
	"calin/internal/testkit"
)

// TestMain cuts every git off from the user's and the system's configuration and fixes the
// identity and the clock.
func TestMain(m *testing.M) {
	for name, value := range map[string]string{
		"GIT_CONFIG_GLOBAL":   "/dev/null",
		"GIT_CONFIG_SYSTEM":   "/dev/null",
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     "Calin Test",
		"GIT_AUTHOR_EMAIL":    "test@calin.invalid",
		"GIT_AUTHOR_DATE":     "2026-01-01T00:00:00Z",
		"GIT_COMMITTER_NAME":  "Calin Test",
		"GIT_COMMITTER_EMAIL": "test@calin.invalid",
		"GIT_COMMITTER_DATE":  "2026-01-01T00:00:00Z",
	} {
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}
	testkit.Main(m)
}

// sandbox is a temporary directory that holds the repositories of one test.
type sandbox struct {
	t    *testing.T
	root string
}

func newSandbox(t *testing.T) sandbox {
	t.Helper()
	// Not t.TempDir: with the test's name in it, the path of a socket would be too long.
	dir := must(os.MkdirTemp("", "git"))(t)
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	// Canonical, so paths compare equal to the ones the package returns.
	return sandbox{t, must(filepath.EvalSymlinks(dir))(t)}
}

func (s sandbox) path(name string) string { return filepath.Join(s.root, name) }

// dir is a new empty directory.
func (s sandbox) dir(name string) string {
	s.t.Helper()
	path := s.path(name)
	mkdir(s.t, path)
	return path
}

// repo is a repository on branch `main` with one commit that adds `README.md`.
func (s sandbox) repo(name string) string {
	s.t.Helper()
	path := s.dir(name)
	git(s.t, path, "init", "-q", "-b", "main")
	write(s.t, path, "README.md", "# readme\n")
	commitAll(s.t, path, "initial")
	return path
}

// bare is an empty bare repository on branch `main`.
func (s sandbox) bare(name string) string {
	s.t.Helper()
	path := s.dir(name)
	git(s.t, path, "init", "-q", "--bare", "-b", "main")
	return path
}

// clone clones origin, made in this sandbox or not, to name.
func (s sandbox) clone(origin, name string) string {
	s.t.Helper()
	git(s.t, s.root, "clone", "-q", origin, name)
	return s.path(name)
}

func tryGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "core.quotepath=off"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(process.Environ(inherited...), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if failed, is := errors.AsType[*exec.ExitError](err); is {
		err = errors.New(string(failed.Stderr))
	}
	return strings.TrimSpace(string(out)), err
}

// git runs git in dir and gives its trimmed standard output.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := tryGit(dir, args...)
	if err != nil {
		t.Fatalf("git %q failed in %s: %s", args, dir, err)
	}
	return out
}

func gitOK(dir string, args ...string) bool {
	_, err := tryGit(dir, args...)
	return err == nil
}

// commitAll stages everything and commits it.
func commitAll(t *testing.T, dir, message string) string {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", message)
	return git(t, dir, "rev-parse", "HEAD")
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	check(t, os.MkdirAll(path, 0o755))
}

// write writes content to rel under dir, creating the folders it is in.
func write(t *testing.T, dir, rel, content string) {
	t.Helper()
	path := filepath.Join(dir, rel)
	mkdir(t, filepath.Dir(path))
	check(t, os.WriteFile(path, []byte(content), 0o644))
}

func read(t *testing.T, dir, rel string) string {
	t.Helper()
	return string(must(os.ReadFile(filepath.Join(dir, rel)))(t))
}

func exists(path ...string) bool {
	_, err := os.Stat(filepath.Join(path...))
	return err == nil
}

func remove(t *testing.T, path ...string) {
	t.Helper()
	check(t, os.Remove(filepath.Join(path...)))
}

func symlink(t *testing.T, target string, path ...string) {
	t.Helper()
	check(t, os.Symlink(target, filepath.Join(path...)))
}

// writeExecutable writes a script without this process ever holding it open for writing.
// Otherwise a test that forks at the wrong moment passes the open file on to its child, and
// running the script fails with "text file busy".
func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	writer := exec.Command("sh", "-c", `cat > "$0" && chmod 755 "$0"`, path)
	writer.Stdin = strings.NewReader(content)
	check(t, writer.Run())
}

// lock makes a folder unreadable until the test ends.
func lock(t *testing.T, path string) {
	t.Helper()
	check(t, os.Chmod(path, 0))
	t.Cleanup(func() { check(t, os.Chmod(path, 0o755)) })
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// must takes what a call returned and gives its value, or ends the test.
func must[T any](value T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		check(t, err)
		return value
	}
}

// fails ends the test unless err is an E.
func fails[E error](t *testing.T, err error, about ...any) E {
	t.Helper()
	found, is := errors.AsType[E](err)
	if !is {
		t.Fatalf("%v: got the error %#v, want a %T", about, err, found)
	}
	return found
}

// second is the error of a call that also gives a value.
func second[T any](_ T, err error) error { return err }

func equal[T any](t *testing.T, got, want T, about ...any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v: got %s, want %s", about, shown(got), shown(want))
	}
}

func shown(value any) string {
	if out, err := json.Marshal(value); err == nil {
		return string(out)
	}
	return reflect.ValueOf(value).String()
}

func contains(t *testing.T, s, part string) {
	t.Helper()
	if !strings.Contains(s, part) {
		t.Errorf("%q does not contain %q", s, part)
	}
}

func isTrue(t *testing.T, holds bool, about ...any) {
	t.Helper()
	if !holds {
		t.Errorf("does not hold: %v", about)
	}
}

func sorted(s []string) []string {
	slices.Sort(s)
	return s
}

// countGit makes git count its calls, for a test that does not run in parallel.
func countGit(t *testing.T) (calls func() int) {
	t.Helper()
	real := must(exec.LookPath("git"))(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	writeExecutable(t, filepath.Join(dir, "git"), "#!/bin/sh\necho call >> '"+log+"'\nexec '"+real+"' \"$@\"\n")
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return func() int {
		content, _ := os.ReadFile(log)
		return strings.Count(string(content), "\n")
	}
}
