package repos

import (
	"calin/internal/git"
	"calin/internal/process"
	"calin/internal/testkit"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) { testkit.Main(m) }
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func write(t *testing.T, path, body string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	must(t, os.WriteFile(path, []byte(body), 0600))
}
func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(process.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@calin.invalid", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@calin.invalid")
	r, e := process.Run(t.Context(), cmd, process.Options{})
	if e != nil || !r.Status.Success() {
		t.Fatalf("%v: %v %s", args, e, r.Stderr)
	}
	return strings.TrimSpace(string(r.Stdout))
}
func repo(t *testing.T, path string, origin ...string) string {
	t.Helper()
	must(t, os.MkdirAll(path, 0700))
	gitCmd(t, path, "init", "-q", "-b", "main")
	if len(origin) > 0 {
		gitCmd(t, path, "remote", "add", "origin", origin[0])
	}
	return path
}
func committed(t *testing.T, path string) string {
	repo(t, path)
	gitCmd(t, path, "commit", "-qm", "first", "--allow-empty")
	return path
}
func scanned(t *testing.T, want string, roots ...string) []clone {
	t.Helper()
	v := scan(t.Context(), roots)
	var names []string
	for _, c := range v {
		names = append(names, c.name)
	}
	if strings.Join(names, ",") != want {
		t.Fatalf("%v want %s", names, want)
	}
	return v
}
func TestDepth(t *testing.T) {
	r := t.TempDir()
	one := repo(t, r+"/one", "git@github.com:you/One.git")
	for _, s := range []string{"/a/two", "/a/b/three", "/a/b/c/four"} {
		repo(t, r+s)
	}
	v := scanned(t, "three,two,one", r)
	a := v[2]
	if a.Root != one || !a.direct || *a.DefaultBranch != "main" || *a.RemoteURL != "git@github.com:you/One.git" || a.key != "github.com/you/One" || v[1].direct || v[1].key != "" {
		t.Fatal(v)
	}
	if scanned(t, "one", one)[0].direct {
		t.Fatal()
	}
	scanned(t, "", r+"/missing")
	scanned(t, "")
}
func TestSkippedFolders(t *testing.T) {
	r := t.TempDir()
	for _, s := range []string{"kept", ".hidden/inside", "node_modules/inside", "target/inside", "group/node_modules/dep", "group/target"} {
		repo(t, r+"/"+s)
	}
	scanned(t, "kept", r)
}
func TestNested(t *testing.T) {
	r := t.TempDir()
	outer := committed(t, r+"/outer")
	repo(t, outer+"/vendored")
	repo(t, outer+"/deep/nested")
	gitCmd(t, outer, "worktree", "add", "-q", "../linked", "-b", "side")
	repo(t, r+"/linked/below")
	scanned(t, "linked,outer", r)
}
func TestNoLinks(t *testing.T) {
	r := t.TempDir()
	must(t, os.Symlink(repo(t, t.TempDir()+"/outside"), r+"/out"))
	must(t, os.Symlink(repo(t, r+"/real"), r+"/in"))
	must(t, os.Mkdir(r+"/group", 0700))
	must(t, os.Symlink(r, r+"/group/loop"))
	scanned(t, "real", r)
}
func TestOverlap(t *testing.T) {
	r := t.TempDir()
	repo(t, r+"/group/api")
	if !scanned(t, "api", r+"/group", r)[0].direct || scanned(t, "api", r, r+"/group")[0].direct {
		t.Fatal()
	}
}
func TestSessionWorktree(t *testing.T) {
	r := t.TempDir()
	outer := committed(t, r+"/cocon")
	path, err := git.SessionWorktreePath(outer, "fix-a3dwen")
	must(t, err)
	must(t, git.PrepareWorktreesDir(t.Context(), outer))
	_, err = git.CreateWorktree(t.Context(), outer, path, "calin/fix-a3dwen", nil)
	must(t, err)
	scanned(t, "cocon", r)
}
