package workspace

import (
	"calin/internal/agents"
	"calin/internal/proto"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const (
	ask   = proto.PermissionModeAsk
	edits = proto.PermissionModeAcceptEdits
	auto  = proto.PermissionModeAutonomous
)

var modes = []proto.PermissionMode{ask, edits, auto}

type world struct {
	root  string
	repos []proto.SessionRepo
}

func setup(t *testing.T) world {
	t.Helper()
	dir := t.TempDir()
	for _, p := range []string{"api/src", "web", "docs/guide", "outside", "api/.git", "work/artifacts", "attachments/01J", "api/vendor/lib", "docs/examples/app"} {
		if e := os.MkdirAll(dir+"/"+p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	for _, p := range []string{"api/src/lib.rs", "docs/guide/intro.md"} {
		if e := os.WriteFile(dir+"/"+p, nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	return world{dir, []proto.SessionRepo{{Name: "api", Path: dir + "/api", Mode: proto.RepoModeWrite}, {Name: "web", Path: dir + "/web", Mode: proto.RepoModeLive}, {Name: "docs", Path: dir + "/docs", Mode: proto.RepoModeRead}}}
}
func (w world) files(write bool, paths ...string) agents.ToolAccess {
	a := agents.ToolAccess{Kind: agents.Files, Write: write}
	for _, p := range paths {
		a.Paths = append(a.Paths, w.root+"/"+p)
	}
	return a
}
func (w world) place(a agents.ToolAccess) Target {
	return PlaceAccess(a, w.repos, w.root+"/work/artifacts")
}
func (w world) check(t *testing.T, want Decision, mode proto.PermissionMode, write bool, paths ...string) {
	t.Helper()
	v := Decide(mode, w.place(w.files(write, paths...)), w.repos)
	if v.Decision != want || want == Deny && (!strings.Contains(v.Reason, "docs") || !strings.Contains(v.Reason, "read-only")) {
		t.Errorf("%s %v %v: %v", mode, write, paths, v)
	}
}
func TestSessionAllow(t *testing.T) {
	for _, r := range []struct {
		a  Target
		ok bool
	}{
		{Target{Kind: agents.Files, Places: []Place{0}}, true}, {Target{Kind: agents.Files, Places: []Place{Artifacts}}, true}, {Target{Kind: agents.Other}, true}, {Target{Kind: agents.Files, Places: []Place{0}, Guarded: true}, false}, {Target{Kind: agents.Files, Places: []Place{0, Outside}}, false}, {Target{Kind: agents.Files}, false}, {Target{Kind: agents.Escalation}, false},
	} {
		if r.a.CoveredBySessionAllow() != r.ok {
			t.Error(r)
		}
	}
}
func TestModeMatrix(t *testing.T) {
	w := setup(t)
	for _, p := range []string{"api/src/lib.rs", "api/src/new/made.rs", "web/index.html", "api"} {
		for _, m := range modes {
			w.check(t, Allow, m, false, p)
		}
		w.check(t, Ask, ask, true, p)
		w.check(t, Allow, edits, true, p)
		w.check(t, Allow, auto, true, p)
	}
	for _, p := range []string{"docs/guide/intro.md", "docs/new.md", "docs"} {
		for _, m := range modes {
			w.check(t, Allow, m, false, p)
			w.check(t, Deny, m, true, p)
		}
	}
	for _, p := range []string{"outside/notes.txt", "apiary/x", ""} {
		for _, write := range []bool{false, true} {
			w.check(t, Ask, ask, write, p)
			w.check(t, Ask, edits, write, p)
			w.check(t, Allow, auto, write, p)
		}
	}
}
func TestArtifactPolicy(t *testing.T) {
	w := setup(t)
	p := "work/artifacts/report.md"
	for _, m := range modes {
		w.check(t, Allow, m, false, p)
	}
	w.check(t, Ask, ask, true, p)
	w.check(t, Allow, edits, true, p)
	w.check(t, Allow, auto, true, p)
	w.check(t, Allow, edits, true, "api/src/lib.rs", p)
	for _, x := range []string{"work/notes.md", "work/artifacts/../notes.md"} {
		w.check(t, Ask, edits, true, x)
	}
}
func (w world) link(t *testing.T, target, link string) {
	t.Helper()
	if e := os.Symlink(target, w.root+"/"+link); e != nil {
		t.Fatal(e)
	}
}
func TestDangling(t *testing.T) {
	w := setup(t)
	for _, dir := range []string{"work/artifacts/", "api/src/"} {
		w.link(t, w.root+"/outside/new.md", dir+"out.md")
		w.link(t, w.root+"/"+dir+"out.md", dir+"chain.md")
		w.link(t, "new.md", dir+"in.md")
		w.link(t, "loop.md", dir+"loop.md")
		for _, file := range []string{"out.md", "chain.md", "loop.md"} {
			w.check(t, Ask, edits, true, dir+file)
		}
		w.check(t, Allow, edits, true, dir+"in.md")
	}
}
func TestLinkedArtifacts(t *testing.T) {
	w := setup(t)
	if e := os.Remove(w.root + "/work/artifacts"); e != nil {
		t.Fatal(e)
	}
	w.link(t, w.root+"/outside", "work/artifacts")
	w.check(t, Ask, edits, true, "work/artifacts/x.md")
}
func TestMixedAccess(t *testing.T) {
	w := setup(t)
	for _, write := range []bool{false, true} {
		w.check(t, Ask, edits, write, "api/src/lib.rs", "outside/notes.txt")
	}
	w.check(t, Allow, auto, true, "api/src/lib.rs", "outside/notes.txt")
	w.check(t, Allow, edits, true, "api/a", "web/b")
	for _, m := range modes {
		w.check(t, Deny, m, true, "api/a", "docs/b", "outside/c")
	}
}
func TestGitDirectory(t *testing.T) {
	w := setup(t)
	w.link(t, ".git", "api/alias")
	for _, p := range []string{"api/alias/config", "api/.git/config", "api/.git/hooks/pre-commit", "api/sub/.git/config", "api/.GIT/config"} {
		w.check(t, Ask, edits, true, p)
		w.check(t, Ask, ask, true, p)
		w.check(t, Allow, auto, true, p)
		w.check(t, Allow, edits, false, p)
	}
	w.check(t, Allow, edits, true, "api/.github/workflows/ci.yml")
}
func TestAttachmentPolicy(t *testing.T) {
	w := setup(t)
	for _, r := range []struct {
		a agents.ToolAccess
		d Decision
	}{
		{w.files(false, "attachments/01J/shot.png"), Allow}, {w.files(true, "attachments/01J/shot.png"), Deny}, {w.files(true, "api/src/lib.rs", "attachments/01J/x"), Deny}, {w.files(false, "api/src/lib.rs", "attachments/01J/x"), 0}, {w.files(true, "api/a"), 0}, {w.files(false, "attachments/01J/../../outside/x"), 0}, {w.files(false, "api/../attachments/01J/x"), 0}, {agents.ToolAccess{Kind: agents.Other}, 0}, {w.files(false), 0},
	} {
		if v := AttachmentsVerdict(r.a, w.root+"/attachments"); v.Decision != r.d {
			t.Error(r, v)
		}
	}
}
func TestOtherTools(t *testing.T) {
	w := setup(t)
	for _, m := range modes {
		if Decide(m, w.place(agents.ToolAccess{Kind: agents.Orchestrator}), w.repos).Decision != Allow {
			t.Fatal(m)
		}
		want := Ask
		if m == auto {
			want = Allow
		}
		if Decide(m, w.place(agents.ToolAccess{Kind: agents.Other}), w.repos).Decision != want || w.place(w.files(false)).Kind != agents.Other {
			t.Fatal(m)
		}
		w.repos = nil
		w.check(t, want, m, false, "api/src/lib.rs")
	}
}
func TestNestedRoots(t *testing.T) {
	w := setup(t)
	w.repos = append(w.repos, proto.SessionRepo{Path: w.root + "/api/vendor/lib", Mode: proto.RepoModeRead}, proto.SessionRepo{Path: w.root + "/docs/examples/app", Mode: proto.RepoModeWrite})
	w.repos[0], w.repos[3] = w.repos[3], w.repos[0]
	for path, want := range map[string]Place{"api/vendor/lib/x.rs": 0, "api/vendor/other.rs": 3, "docs/examples/app/main.rs": 4, "docs/examples/readme.md": 2, "api-old/x": Outside, "api/src/../../outside/x": Outside, "outside/../web/x": 1} {
		if got := w.place(w.files(true, path)).Places[0]; got != want {
			t.Error(path, got)
		}
	}
}
func TestResolveLinks(t *testing.T) {
	w := setup(t)
	w.link(t, w.root+"/outside", "api/escape")
	w.link(t, w.root+"/docs/guide", "api/guide")
	w.link(t, w.root+"/api/src", "outside/src")
	w.check(t, Ask, edits, true, "api/escape/x.txt")
	w.check(t, Ask, edits, false, "api/escape/x.txt")
	w.check(t, Deny, edits, true, "api/guide/intro.md")
	w.check(t, Allow, edits, true, "outside/src/lib.rs")
	w.link(t, w.root+"/web", "site")
	w.repos[1].Path = w.root + "/site"
	w.check(t, Allow, edits, true, "web/index.html")
}
func TestPolicyLinkLimit(t *testing.T) {
	limit := 40
	if runtime.GOOS == "darwin" {
		// MAXSYMLINKS: https://github.com/apple-oss-distributions/xnu/blob/main/bsd/sys/param.h
		limit = 32
	}
	w := setup(t)
	target := w.root + "/api/src"
	for i := 1; i <= limit+1; i++ {
		name := "outside/link" + strconv.Itoa(i)
		w.link(t, target, name)
		target = w.root + "/" + name
	}
	w.check(t, Allow, edits, true, fmt.Sprintf("outside/link%d/lib.rs", limit))
	w.check(t, Ask, edits, true, fmt.Sprintf("outside/link%d/lib.rs", limit+1))
}
