package repos

import (
	"reflect"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/proto"
)

// branched is a clone of a remote that has the branches main, dev and qa, with main its default.
func branched(t *testing.T, path string) string {
	t.Helper()
	dir := committed(t, path)
	remote := t.TempDir() + "/remote.git"
	gitCmd(t, dir, "clone", "-q", "--bare", dir, remote)
	gitCmd(t, dir, "remote", "add", "origin", remote)
	gitCmd(t, dir, "push", "-q", "origin", "main:dev", "main:qa")
	gitCmd(t, dir, "fetch", "-q", "origin")
	gitCmd(t, dir, "remote", "set-head", "origin", "main")
	return dir
}

func originHead(t *testing.T, dir string) string {
	t.Helper()
	return gitCmd(t, dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
}

func (m machine) named(name string) proto.Repo {
	m.t.Helper()
	for _, v := range m.List() {
		if v.Name == name {
			return v
		}
	}
	m.t.Fatal("no repo " + name)
	return proto.Repo{}
}

func (m machine) wantBranches(name string, effective, declared, dev, prod *string) proto.Repo {
	m.t.Helper()
	v := m.named(name)
	if got, want := []*string{v.DefaultBranch, v.DeclaredDefaultBranch, v.DevBranch, v.ProdBranch}, []*string{effective, declared, dev, prod}; !reflect.DeepEqual(got, want) {
		m.t.Errorf("%s has the branches %s, want %s", name, words(got), words(want))
	}
	return v
}

func words(all []*string) string {
	var out []string
	for _, v := range all {
		if v == nil {
			out = append(out, "-")
		} else {
			out = append(out, *v)
		}
	}
	return strings.Join(out, " ")
}

func TestBranchesAreParsed(t *testing.T) {
	v := parse(t, "repos:\n  api: {default_branch: dev, dev_branch: ' qa ', prod_branch: main}\n  web: {prod_branch: '  '}\n").Repos
	if !reflect.DeepEqual(v[0].Branches, Branches{new("dev"), new("qa"), new("main")}) || v[1].Branches != (Branches{}) {
		t.Fatal(v)
	}
	if _, err := Parse("repos: {a: {dev_branch: [x]}}"); err == nil || !strings.Contains(err.Error(), "repos.a.dev_branch") {
		t.Fatal(err)
	}
}

func TestBranchesAreWrittenWithTheCommandsInOneEdit(t *testing.T) {
	dir := homeWith(t, commandsFile)
	all := Branches{new("dev"), new("release/1.0"), new("main")}
	must(t, SetEntry(dir, "api", []Edit{{proto.RepoCommandKeySetup, []string{"make"}}}, all))
	after := read(t, dir+"/"+HomeFilePath)
	want := strings.Replace(commandsFile, "\"cargo fetch\"", "make", 1)
	want = strings.Replace(want, "      - cargo clippy\n", "      - cargo clippy\n    default_branch: dev\n    dev_branch: \"release/1.0\"\n    prod_branch: main\n", 1)
	if after != want {
		t.Fatal(after)
	}
	must(t, SetEntry(dir, "api", nil, Branches{new(""), new(" "), new("live")}))
	if got, want := read(t, dir+"/"+HomeFilePath), strings.Replace(strings.Replace(want, "    default_branch: dev\n    dev_branch: \"release/1.0\"\n", "", 1), "prod_branch: main", "prod_branch: live", 1); got != want {
		t.Fatal(got)
	}
}

func TestCommandEditsKeepTheBranches(t *testing.T) {
	src := "repos:\n  api:\n    prod_branch: main # live\n"
	after, err := WithEntry(src, "api", []Edit{{proto.RepoCommandKeyClean, []string{"make"}}}, Branches{})
	must(t, err)
	if after != src+"    clean: make\n" {
		t.Fatal(after)
	}
}

func TestABranchNameCannotAddAKey(t *testing.T) {
	for _, evil := range []string{"x\n    setup: pwned", "x\"\n  evil: {}", "null", "a: b"} {
		after, err := WithEntry(commandsFile, "web", nil, Branches{Dev: &evil})
		if err != nil {
			continue
		}
		if v := parse(t, after).Repos; len(v) != 2 || v[1].Dev == nil || *v[1].Dev != evil || v[1].Setup != nil {
			t.Error(after)
		}
	}
}

func TestDeclaredDefaultBranchIsAppliedToTheClone(t *testing.T) {
	m := setup(t)
	api := branched(t, m.code+"/api")
	web := branched(t, m.dir+"/elsewhere/web")
	plain := branched(t, m.code+"/plain")
	m.register(web, "")
	m.declare("repos:\n  api: {default_branch: dev, dev_branch: dev, prod_branch: main}\n  web: {default_branch: qa}\n  plain: {prod_branch: main}\n  gone: {url: x, default_branch: trunk}\n")
	m.wantBranches("api", new("dev"), new("dev"), new("dev"), new("main"))
	m.wantBranches("web", new("qa"), new("qa"), nil, nil)
	m.wantBranches("plain", new("main"), nil, nil, new("main"))
	m.wantBranches("gone", new("trunk"), new("trunk"), nil, nil)
	for dir, want := range map[string]string{api: "origin/dev", web: "origin/qa", plain: "origin/main"} {
		if got := originHead(t, dir); got != want {
			t.Errorf("%s has %s, want %s", dir, got, want)
		}
	}
	gitCmd(t, api, "remote", "set-head", "origin", "main")
	gitCmd(t, plain, "remote", "set-head", "origin", "qa")
	m.refresh()
	m.wantBranches("api", new("dev"), new("dev"), new("dev"), new("main"))
	m.wantBranches("plain", new("qa"), nil, nil, new("main"))
}

func TestUndeclaringTheDefaultLeavesTheClone(t *testing.T) {
	m := setup(t)
	api := branched(t, m.code+"/api")
	m.declare("repos: {api: {default_branch: dev}}\n")
	m.declare("repos: {api: {}}\n")
	m.wantBranches("api", new("dev"), nil, nil, nil)
	if got := originHead(t, api); got != "origin/dev" {
		t.Error(got)
	}
}

func TestADefaultTheCloneLacksIsAProblemOfItsRepoOnly(t *testing.T) {
	m := setup(t)
	api := branched(t, m.code+"/api")
	branched(t, m.code+"/web")
	committed(t, m.code+"/local")
	m.declare("repos:\n  api: {default_branch: trunk, setup: make}\n  web: {default_branch: dev}\n  local: {default_branch: dev}\n")
	v := m.wantBranches("api", new("main"), new("trunk"), nil, nil)
	if v.Problem == nil || !strings.Contains(*v.Problem, `default_branch`) || !strings.Contains(*v.Problem, `"trunk"`) || *v.Setup != "make" || !v.Available {
		t.Error(v)
	}
	if got := originHead(t, api); got != "origin/main" {
		t.Error(got)
	}
	if v := m.wantBranches("web", new("dev"), new("dev"), nil, nil); v.Problem != nil {
		t.Error(*v.Problem)
	}
	if v := m.named("local"); v.Problem == nil || !strings.Contains(*v.Problem, "no remote") {
		t.Error(v)
	}
	gitCmd(t, api, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	m.refresh()
	if v := m.wantBranches("api", new("trunk"), new("trunk"), nil, nil); v.Problem != nil {
		t.Error(*v.Problem)
	}
}

func TestANameThatIsNoBranchIsDropped(t *testing.T) {
	m := setup(t)
	branched(t, m.code+"/api")
	m.declare("repos:\n  api: {dev_branch: \"a b\", default_branch: \"-x\", prod_branch: \"ma\\u202ein\"}\n")
	v := m.wantBranches("api", new("main"), nil, nil, nil)
	if v.Problem == nil {
		t.Fatal(v)
	}
	for _, key := range []string{"default_branch", "dev_branch", "prod_branch"} {
		if !strings.Contains(*v.Problem, key) {
			t.Errorf("no %s in %s", key, *v.Problem)
		}
	}
}

func TestCheckBranches(t *testing.T) {
	m := setup(t)
	branched(t, m.code+"/api")
	m.declare("repos:\n  api: {prod_branch: old}\n  gone: {url: x}\n")
	checked := func(name string, b Branches) (Branches, error) {
		return CheckBranches(t.Context(), m.home, m.named(name), b)
	}
	got, err := checked("api", Branches{new(" dev "), new(""), new("old")})
	if err != nil || !reflect.DeepEqual(got, Branches{new("dev"), new(""), new("old")}) {
		t.Error(got, err)
	}
	if got, err := checked("gone", Branches{Dev: new("any/thing")}); err != nil || *got.Dev != "any/thing" {
		t.Error(got, err)
	}
	for _, row := range []struct {
		repo string
		b    Branches
		kind core.ErrorKind
	}{
		{"api", Branches{Default: new("nope")}, core.Missing},
		{"api", Branches{Dev: new("old")}, core.Missing},
		{"api", Branches{Prod: new("a b")}, core.Invalid},
		{"gone", Branches{Default: new("-x")}, core.Invalid},
		{"gone", Branches{Default: new("HEAD")}, core.Invalid},
		{"gone", Branches{Dev: new("x..y")}, core.Invalid},
		{"gone", Branches{Prod: new("ma\u202ein")}, core.Invalid},
	} {
		if _, err := checked(row.repo, row.b); !core.IsKind(err, row.kind) {
			t.Errorf("%s %s: %v", row.repo, words([]*string{row.b.Default, row.b.Dev, row.b.Prod}), err)
		}
	}
}

func TestTheHomeRepoMayDeclareItsOwnBranches(t *testing.T) {
	m := setup(t)
	gitCmd(t, m.home, "commit", "-qm", "first", "--allow-empty")
	gitCmd(t, m.home, "remote", "add", "origin", "https://example.invalid/home.git")
	gitCmd(t, m.home, "update-ref", "refs/remotes/origin/dev", "HEAD")
	m.cfg.ScanRoots = []string{m.dir}
	m.declare("repos: {home: {default_branch: dev}}\n")
	if v := m.wantBranches("home", new("dev"), new("dev"), nil, nil); !v.Home || v.Problem != nil {
		t.Error(v)
	}
}

func TestASaveLeavesTheLinesOfUnchangedKeysAsTheyAre(t *testing.T) {
	entry := "repos:\n  api:\n    dev_branch: qa # shared with web\n      # until March\n    checks:\n      - make test # slow\n"
	after, err := WithEntry(entry, "api", []Edit{
		{proto.RepoCommandKeySetup, []string{"make"}}, {proto.RepoCommandKeyChecks, []string{"make test"}}, {proto.RepoCommandKeyClean, nil},
	}, Branches{Dev: new("qa")})
	must(t, err)
	if want := entry + "    setup: \"make\"\n"; after != want && after != entry+"    setup: make\n" {
		t.Fatal(after)
	}
}

func TestTwoEntriesOfOneCloneCannotDeclareTwoDefaults(t *testing.T) {
	m := setup(t)
	api := branched(t, m.code+"/api")
	url := gitCmd(t, api, "remote", "get-url", "origin")
	m.declare("repos:\n  api: {url: \"" + url + "\", default_branch: dev}\n  same: {url: \"" + url + "\", default_branch: dev}\n  alias: {url: \"" + url + "\", default_branch: qa}\n")
	if got := originHead(t, api); got != "origin/dev" {
		t.Error(got)
	}
	for _, name := range []string{"api", "same"} {
		if v := m.wantBranches(name, new("dev"), new("dev"), nil, nil); v.Problem != nil {
			t.Error(*v.Problem)
		}
	}
	if v := m.wantBranches("alias", new("dev"), new("qa"), nil, nil); v.Problem == nil || !strings.Contains(*v.Problem, "api") {
		t.Error(v)
	}
}

func TestChangingAKeyLeavesItsNeighbours(t *testing.T) {
	entry := "repos:\n  api:\n    dev_branch: dev\n      # until March\n\n    -notes: keep\n    checks:\n    - make lint\n    -\n      make test\n    # the end\n"
	after, err := WithEntry(entry, "api", []Edit{{proto.RepoCommandKeyChecks, []string{"make"}}}, Branches{Dev: new("qa")})
	must(t, err)
	if want := "repos:\n  api:\n    dev_branch: qa\n      # until March\n\n    -notes: keep\n    checks: [make]\n    # the end\n"; after != want {
		t.Fatal(after)
	}
}
