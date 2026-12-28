package repos

import (
	"calin/internal/process"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

type linking struct {
	t                  *testing.T
	home, user, config string
}

func links(t *testing.T) linking {
	u := t.TempDir()
	return linking{t, initAt(t, t.TempDir()+"/home").Root, u, u + "/.claude"}
}
func (l linking) run(shell string, args ...string) process.Result {
	cmd := exec.Command(shell, args...)
	cmd.Dir = l.user
	cmd.Env = append(process.UserEnviron("HOME"), "HOME="+l.user)
	r, e := process.Run(l.t.Context(), cmd, process.Options{})
	must(l.t, e)
	return r
}
func (l linking) lines(args ...string) []string {
	l.t.Helper()
	r := l.run("sh", append([]string{l.home + "/" + LinkScript}, args...)...)
	if !r.Status.Success() || len(r.Stderr) > 0 {
		l.t.Fatalf("%s", r.Stderr)
	}
	return strings.Split(strings.TrimSuffix(string(r.Stdout), "\n"), "\n")
}
func TestScript(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	l := links(t)
	path := l.home + "/" + LinkScript
	for _, shell := range []string{"sh", "dash"} {
		if _, err := exec.LookPath(shell); err == nil && !l.run(shell, "-n", path).Status.Success() {
			t.Fatal(shell)
		}
	}
	if s := read(t, path); !strings.HasPrefix(s, "#!/bin/sh\n") || !strings.Contains(s, "This is a starting point") {
		t.Fatal()
	}
	if code, _ := l.run("sh", path, "--force").Status.Code(); code != 2 {
		t.Fatal(code)
	}
}
func TestLinks(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	l := links(t)
	lines := l.lines()
	if len(lines) != 3 {
		t.Fatal(lines)
	}
	for i, item := range []string{"skills", "agents", "commands"} {
		target, e := os.Readlink(l.config + "/" + item)
		must(t, e)
		if target != l.home+"/"+item || !strings.HasPrefix(lines[i], "linked: ") || !strings.Contains(lines[i], "/"+item+" -> ") {
			t.Fatal(target, lines)
		}
	}
	if _, e := os.Stat(l.config + "/CLAUDE.md"); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	before := snapshot(t, l.config)
	for _, line := range l.lines() {
		if !strings.HasPrefix(line, "linked already: ") {
			t.Fatal(line)
		}
	}
	if !reflect.DeepEqual(snapshot(t, l.config), before) {
		t.Fatal()
	}
	write(t, l.home+"/CLAUDE.md", "rules\n")
	l.lines()
	if read(t, l.config+"/CLAUDE.md") != "rules\n" {
		t.Fatal()
	}
}
func TestNonOwned(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	l := links(t)
	write(t, l.config+"/skills/mine.md", "my skill\n")
	must(t, os.Mkdir(l.user+"/elsewhere", 0700))
	must(t, os.Symlink(l.user+"/elsewhere", l.config+"/agents"))
	before := snapshot(t, l.user)
	lines := l.lines()
	if lines[0] != "left alone: "+l.config+"/skills exists and is not a link" || !strings.HasPrefix(lines[1], "left alone: ") || !strings.Contains(lines[1], "is a link to") || !strings.HasPrefix(lines[2], "linked: ") {
		t.Fatal(lines)
	}
	if link, e := os.Readlink(l.config + "/agents"); e != nil || link != l.user+"/elsewhere" || read(t, l.config+"/skills/mine.md") != "my skill\n" {
		t.Fatal(link, e)
	}
	lines = l.lines("--unlink")
	if len(lines) != 4 {
		t.Fatal(lines)
	}
	for i, prefix := range []string{"left alone: ", "left alone: ", "unlinked: ", "not linked: "} {
		if !strings.HasPrefix(lines[i], prefix) {
			t.Fatal(lines)
		}
	}
	if !reflect.DeepEqual(before, snapshot(t, l.user)) || read(t, l.home+"/commands/.gitkeep") != "" {
		t.Fatal()
	}
}
func TestDryRun(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	l := links(t)
	before := snapshot(t, l.user)
	lines := l.lines("--dry-run")
	if len(lines) != 3 || !reflect.DeepEqual(before, snapshot(t, l.user)) {
		t.Fatal(lines)
	}
	for _, line := range lines {
		if !strings.HasPrefix(line, "would link: ") {
			t.Fatal(lines)
		}
	}
	l.lines()
	before = snapshot(t, l.user)
	for _, line := range l.lines("--unlink", "--dry-run")[:3] {
		if !strings.HasPrefix(line, "would unlink: ") {
			t.Fatal(line)
		}
	}
	if !reflect.DeepEqual(before, snapshot(t, l.user)) {
		t.Fatal()
	}
}
func TestCustomDir(t *testing.T) {
	l := links(t)
	t.Setenv("CLAUDE_CONFIG_DIR", l.user+"/custom")
	l.lines()
	if _, e := os.Readlink(l.user + "/custom/skills"); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(l.config); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}
