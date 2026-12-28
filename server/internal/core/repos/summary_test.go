package repos

import (
	"strings"
	"testing"
)

const server = "http://127.0.0.1:4680"

func TestSteps(t *testing.T) {
	s := Summary(initAt(t, t.TempDir()+"/it's home"), server)
	rest := s
	for _, part := range []string{"Initialized a git repository", "Created:", "  .calin/repos.yaml (a commented example)", "Next steps:", "1. Review .calin/repos.yaml", "git add .calin scripts README.md skills agents commands", "3. Start Calin", "curl -X PUT http://127.0.0.1:4680/api/v1/settings", "4. Optionally", "scripts/link-claude.sh --dry-run"} {
		var ok bool
		_, rest, ok = strings.Cut(rest, part)
		if !ok {
			t.Fatal(part, s)
		}
	}
	if !strings.Contains(s, "it'\\''s home") || !strings.Contains(s, "\"scan_roots\":[\"/path/to/your/clones\"]") {
		t.Fatal(s)
	}
}
func TestCount(t *testing.T) {
	for _, r := range []struct {
		roots []string
		count int
		want  string
	}{{nil, 0, "a commented example"}, {[]string{"/code"}, 0, "no clone found; a commented example"}, {[]string{"/code"}, 1, "1 repo"}, {[]string{"/code"}, 2, "2 repos"}} {
		s := Summary(Report{Root: "/home/u/home", Created: []string{HomeFilePath}, ScanRoots: r.roots, Repos: make([]Found, r.count)}, server)
		if !strings.Contains(s, "\n  .calin/repos.yaml ("+r.want+")\n") {
			t.Fatal(s)
		}
	}
}
func TestSummary(t *testing.T) {
	r := Report{Root: "/home/u/home", Initialized: true, Created: []string{HomeFilePath, "README.md", "skills/.gitkeep"}, Kept: []string{homeFiles[1], "agents/"}, ScanRoots: []string{"/code", "/more code"}, Repos: []Found{found("api")}, Notes: []string{"skipped /code/x: not a clone"}}
	if s := Summary(r, server); s != golden(t, "Initialized a git repository in /home/u/home.") {
		t.Fatal(s)
	}
	s := Summary(Report{Root: r.Root, Kept: []string{HomeFilePath}}, server)
	if !strings.HasPrefix(s, "Home repo: /home/u/home\n\nKept as they were:\n  .calin/repos.yaml\n\nNext steps:\n") || !strings.Contains(s, "\n  2. Commit any changes you made.\n") || !strings.Contains(s, "\n       Scan roots: the folders that hold your clones\n") {
		t.Fatal(s)
	}
}
