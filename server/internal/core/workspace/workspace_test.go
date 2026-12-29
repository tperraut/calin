package workspace

import (
	"calin/internal/core"
	"calin/internal/proto"
	"os"
	"strings"
	"testing"
)

func TestPullTarget(t *testing.T) {
	v := []proto.WorkPullRequest{{Number: 7, Branch: new("calin/x"), Base: new("dev"), State: proto.PullRequestStateOpen}}
	for _, child := range []bool{false, true} {
		for _, rec := range []*proto.PullRequest{nil, {Number: 7}} {
			p := targetOf(child, rec, "calin/x", v)
			if p.started || *p.branch != "dev" || *p.number != 7 {
				t.Fatal(p)
			}
		}
	}
}
func TestDefaultTarget(t *testing.T) {
	for _, l := range [][]proto.WorkPullRequest{nil, {{Number: 3, Branch: new("calin/x"), Base: new("dev"), State: proto.PullRequestStateClosed}}, {{Number: 4, Branch: new("other"), Base: new("dev"), State: proto.PullRequestStateOpen}}} {
		if p := targetOf(false, nil, "calin/x", l); p != (comparison{}) {
			t.Fatal(p)
		}
	}
	if p := targetOf(false, nil, "calin/x", []proto.WorkPullRequest{{Number: 5, Branch: new("calin/x"), Base: new("dev"), State: proto.PullRequestStateDraft}}); *p.branch != "dev" || *p.number != 5 {
		t.Fatal(p)
	}
	if p := targetOf(false, &proto.PullRequest{Number: 9}, "calin/x", nil); p.started || p.branch != nil || *p.number != 9 {
		t.Fatal(p)
	}
}
func TestChildBase(t *testing.T) {
	if p := targetOf(true, nil, "calin/child", nil); !p.started || p.number != nil {
		t.Fatal(p)
	}
}
func TestLocate(t *testing.T) {
	repos := []proto.SessionRepo{{ID: "outer", Path: "/work/outer"}, {ID: "inner", Path: "/work/outer/vendor/inner"}, {ID: "other", Path: "/work/other"}}
	for _, r := range [][3]string{{"/work/outer/src/lib.rs", "outer", "src/lib.rs"}, {"/work/outer/vendor/inner/a/b.txt", "inner", "a/b.txt"}, {"/work/other/x", "other", "x"}, {"/work/outer/vendor/inner", "outer", "vendor/inner"}} {
		if id, p := Locate(repos, r[0]); *id != r[1] || p != r[2] {
			t.Error(r)
		}
	}
	for _, p := range []string{"/work/outer2/x", "/etc/hosts", "relative/x", "/work/other"} {
		if id, s := Locate(repos, p); id != nil || p != s {
			t.Error(p)
		}
	}
	if id, p := Locate(nil, "/a"); id != nil || p != "/a" {
		t.Fatal()
	}
}
func TestPrimary(t *testing.T) {
	repos := []proto.SessionRepo{{ID: "a"}, {ID: "b"}}
	if Primary(nil) != nil || Primary(repos) != nil {
		t.Fatal()
	}
	repos[1].Primary = true
	if Primary(repos).ID != "b" {
		t.Fatal()
	}
}
func TestWorkspaceSave(t *testing.T) {
	dir := t.TempDir()
	w := Session{Detail: &proto.SessionDetail{Session: proto.Session{ID: "s"}, Repos: []proto.SessionRepo{{ID: "r", Path: dir, Mode: proto.RepoModeWrite}}}}
	var logged []proto.EventFileChanged
	log := func(event proto.EventFileChanged) error { logged = append(logged, event); return nil }
	save := func(name, body string) error {
		_, e := w.WriteFile("r", name, proto.WriteFileRequest{Text: body}, log, nil)
		return e
	}
	for _, p := range []string{"../a", ".git/config", "/etc/x"} {
		if e := save(p, "text"); !core.IsKind(e, core.Invalid) {
			t.Error(p, e)
		}
	}
	if e := save("bad", strings.Repeat("x", 5<<20+1)); !core.IsKind(e, core.Invalid) {
		t.Error(e)
	}
	if e := save("ok", "text"); e != nil || len(logged) != 1 || logged[0].Op != proto.FileOpCreate || *logged[0].SessionRepoID != "r" || logged[0].Path != "ok" {
		t.Fatal(e, logged)
	}
	if _, e := w.ReadFile("missing", "ok"); !core.IsKind(e, core.Missing) {
		t.Error(e)
	}
	if _, e := w.ReadFile("r", "ok"); e != nil {
		t.Error(e)
	}
	w.Detail.Repos[0].Mode = proto.RepoModeRead
	if !core.IsKind(save("no", "x"), core.Conflict) || len(logged) != 1 {
		t.Fatal()
	}
	if _, e := w.Changes(t.Context(), map[string]string{"r": "main"}); !core.IsKind(e, core.Invalid) {
		t.Fatal(e)
	}
}
func TestArtifacts(t *testing.T) {
	dir := t.TempDir()
	if _, e := MakeArtifactsDir(dir + "/work/artifacts"); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(dir+"/work", dir+"/link"); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{dir + "/link", dir + "/link/artifacts"} {
		if _, e := MakeArtifactsDir(p); !core.IsKind(e, core.Conflict) {
			t.Fatal(e)
		}
	}
}
