package repos

import (
	"bytes"
	"calin/internal/core"
	"calin/internal/proto"
	"context"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type machine struct {
	t *testing.T
	*Registry
	dir, home, code, path string
	cfg                   proto.Settings
}

func setup(t *testing.T) machine {
	dir := t.TempDir()
	home := repo(t, dir+"/home")
	path := dir + "/data/repos.json"
	m := machine{t, Load(path), dir, home, dir + "/code", path, proto.Settings{HomeRepo: &home, CloneRoot: new(dir + "/clones"), ScanRoots: []string{dir + "/code"}}}
	t.Cleanup(m.Wait)
	return m
}
func (m machine) register(dir, name string) proto.Repo {
	m.t.Helper()
	v, e := m.Register(m.t.Context(), dir, name)
	must(m.t, e)
	return v
}
func (m machine) refresh() []proto.Repo {
	m.t.Helper()
	must(m.t, m.Refresh(m.t.Context(), m.cfg))
	return m.List()
}
func (m machine) declare(src string) []proto.Repo {
	m.t.Helper()
	write(m.t, m.home+"/"+HomeFilePath, src)
	return m.refresh()
}
func (m machine) remove(id string) error {
	return m.Remove(m.t.Context(), id, func(context.Context, string) (bool, error) { return false, nil })
}
func (m machine) names(want string) {
	m.t.Helper()
	var names []string
	for _, r := range m.List() {
		names = append(names, r.Name)
	}
	if strings.Join(names, ",") != want {
		m.t.Fatalf("got %v want %s", names, want)
	}
}
func TestRegister(t *testing.T) {
	m := setup(t)
	if len(m.List()) != 0 {
		t.Fatal()
	}
	z := m.register(repo(t, m.code+"/zeta"), "")
	if !reflect.DeepEqual(z, proto.Repo{ID: z.ID, Name: "zeta", Path: m.code + "/zeta", DefaultBranch: new("main"), Available: true}) {
		t.Fatal(z)
	}
	a := m.register(repo(t, m.code+"/alpha"), "  api ")
	want := []proto.Repo{a, z}
	if a.Name != "api" || a.ID == z.ID || !reflect.DeepEqual(m.List(), want) || !reflect.DeepEqual(*m.Get(z.ID), z) || m.Get("nope") != nil || len(m.Sets()) != 0 || !reflect.DeepEqual(Load(m.path).List(), want) {
		t.Fatal(m.List())
	}
	if _, err := os.Stat(m.path + ".tmp"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
func TestRoot(t *testing.T) {
	m := setup(t)
	write(t, m.home+"/src/lib.rs", "")
	for _, p := range []string{m.home + "/src", m.home + "/.git", m.home + "/missing", t.TempDir(), "relative/path", ""} {
		if _, e := m.Register(t.Context(), p, ""); !core.IsKind(e, core.Invalid) {
			t.Error(p, e)
		}
	}
	if _, e := os.Stat(m.path); !os.IsNotExist(e) || len(m.List()) != 0 {
		t.Fatal(e)
	}
}
func TestNames(t *testing.T) {
	m := setup(t)
	one, two := repo(t, m.code+"/one"), repo(t, m.code+"/two")
	for _, name := range []string{".", "..", "a/b", "a\\b", "/abs"} {
		if _, e := m.Register(t.Context(), one, name); !core.IsKind(e, core.Invalid) {
			t.Fatal(name, e)
		}
	}
	if m.register(one, "  ").Name != "one" {
		t.Fatal()
	}
	for path, name := range map[string]string{two: "one", one: "other", one + "/../one": "other"} {
		if _, e := m.Register(t.Context(), path, name); !core.IsKind(e, core.Conflict) {
			t.Fatal(path, e)
		}
	}
	if len(m.List()) != 1 {
		t.Fatal()
	}
}
func TestCorrupt(t *testing.T) {
	m := setup(t)
	for _, s := range []string{"", "{\"version\": 1, \"repos\": [{\"id\"", "[1, 2]", "null", "garbage"} {
		write(t, m.path, s)
		if len(Load(m.path).List()) != 0 {
			t.Error(s)
		}
	}
	if len(Load(m.home).List()) != 0 {
		t.Fatal()
	}
	m.Registry = Load(m.path)
	m.register(m.home, "")
	if len(Load(m.path).List()) != 1 {
		t.Fatal()
	}
	write(t, m.path, "{\"version\":1,\"repos\":[{\"id\":\"01OLD\",\"name\":\"old\",\"path\":\"/old\",\"default_branch\":\"main\",\"remote_url\":null}]}")
	v := Load(m.path).List()
	if len(v) != 1 || v[0].Name != "old" || v[0].ID != "01OLD" || !v[0].Available {
		t.Fatal(v)
	}
}
func TestRegisteredBranchFollowsClone(t *testing.T) {
	m := setup(t)
	dir := committed(t, m.dir+"/api")
	remote := m.dir + "/api.git"
	gitCmd(t, m.dir, "clone", "-q", "--bare", dir, remote)
	gitCmd(t, dir, "remote", "add", "origin", remote)
	gitCmd(t, dir, "fetch", "-q", "origin")
	gitCmd(t, dir, "remote", "set-head", "origin", "main")
	api := m.register(dir, "")
	if api.DefaultBranch == nil || *api.DefaultBranch != "main" {
		t.Fatal(api)
	}
	data, err := os.ReadFile(m.path)
	must(t, err)
	if bytes.Contains(data, []byte("default_branch")) {
		t.Errorf("saved a clone's branch in %s", data)
	}

	gitCmd(t, dir, "push", "-q", "origin", "main:dev")
	gitCmd(t, dir, "remote", "set-head", "origin", "dev")
	m.refresh()
	if got := m.Get(api.ID).DefaultBranch; got == nil || *got != "dev" {
		t.Errorf("after refresh: %v", m.List())
	}

	write(t, m.path, fmt.Sprintf(`{"version":1,"repos":[{"id":"01OLD","name":"api","path":%q,"default_branch":"stale","remote_url":null}]}`, dir))
	restarted := Load(m.path)
	if got := restarted.Get("01OLD"); got == nil || got.DefaultBranch == nil || *got.DefaultBranch != "dev" {
		t.Errorf("after restart: %v", restarted.List())
	}

	must(t, os.RemoveAll(dir))
	m.refresh()
	if got := m.Get(api.ID); got == nil || got.DefaultBranch != nil {
		t.Errorf("after clone removal: %v", m.List())
	}
}

func TestRegistryFile(t *testing.T) {
	raw, err := os.ReadFile("../testdata/repos.json")
	must(t, err)
	file := t.TempDir() + "/repos.json"
	write(t, file, string(raw))
	r := Load(file)
	if v := r.Get("r1"); v == nil || v.Name != "api" || v.DefaultBranch != nil {
		t.Fatal(v)
	}
	must(t, r.save())
	got, e := os.ReadFile(file)
	must(t, e)
	if !bytes.Equal(got, raw) {
		t.Fatalf("%s", got)
	}
	for _, s := range []string{"\"version\":1,", "\"declared\":null,", "\"extra\":1e999,", "\"extra\":\"\\ud800\",", "\"extra\":" + strings.Repeat("[", 130) + "0" + strings.Repeat("]", 130) + ","} {
		write(t, file, "{"+s+string(raw[1:]))
		if len(Load(file).List()) != 0 {
			t.Error(s)
		}
	}
	write(t, file, strings.Replace(string(raw), "\"version\": 1", "\"version\": 8", 1))
	if Load(file).Get("r1") == nil {
		t.Fatal()
	}
}
func TestCloneOf(t *testing.T) {
	m := setup(t)
	list := m.declare("repos:\n  api: {url: https://example.com/api}\n  web: {}\n")
	if path, err := m.CloneOf(list[0].ID); err != nil || path != m.home {
		t.Fatal(path, err)
	}
	if _, err := m.CloneOf("unknown"); !core.IsKind(err, core.Missing) || err.Error() != "unknown repo unknown" {
		t.Fatal(err)
	}
	for i, want := range []string{"api has no clone on this machine yet; clone it first", "web has no clone on this machine yet; register its clone first"} {
		if _, err := m.CloneOf(list[i+1].ID); !core.IsKind(err, core.Conflict) || err.Error() != want {
			t.Error(err)
		}
	}
}

func TestReserve(t *testing.T) {
	m := setup(t)
	a, b := m.register(m.home, ""), m.register(repo(t, m.code+"/two"), "")
	for _, ids := range [][]string{{a.ID, "bad"}, {a.ID, b.ID, a.ID}} {
		if _, e := m.Reserve(ids); !core.IsKind(e, core.Invalid) {
			t.Fatal(e)
		}
	}
	release, e := m.Reserve([]string{a.ID})
	must(t, e)
	if !core.IsKind(m.remove(a.ID), core.Conflict) {
		t.Fatal()
	}
	must(t, m.remove(b.ID))
	release()
	must(t, m.remove(a.ID))
	if !core.IsKind(m.remove(a.ID), core.Missing) || len(Load(m.path).List()) != 0 {
		t.Fatal()
	}
}
func TestMatched(t *testing.T) {
	m := setup(t)
	api := repo(t, m.code+"/api-checkout", "ssh://git@github.com/you/api")
	web := repo(t, m.code+"/github.com/you/web", "https://GitHub.com/you/web.git/")
	repo(t, m.code+"/a/b/c/deep", "git@github.com:you/deep.git")
	repo(t, m.code+"/fork", "git@github.com:someone-else/docs.git")
	v := m.declare("repos:\n  web: {url: https://github.com/you/web}\n  api: {url: git@github.com:you/api.git, checks: [cargo test], setup: cargo fetch}\n  deep: {url: git@github.com:you/deep.git}\n  docs: {url: git@github.com:you/docs.git}\n  notes: {}\n")
	m.names("home,api,deep,docs,notes,web")
	if h := v[0]; !h.Home || !h.Available || h.Declared || h.Path != m.home || *h.DefaultBranch != "main" || h.Problem != nil {
		t.Fatal(h)
	}
	if !reflect.DeepEqual(v[1], proto.Repo{ID: v[1].ID, Name: "api", Path: api, DefaultBranch: new("main"), RemoteURL: new("ssh://git@github.com/you/api"), Available: true, Declared: true, URL: new("git@github.com:you/api.git"), Setup: new("cargo fetch"), Checks: []string{"cargo test"}}) || v[5].Path != web || v[4].URL != nil {
		t.Fatal(v)
	}
	for _, r := range v[2:5] {
		if r.Available || !r.Declared || r.Path != "" || r.RemoteURL != nil || r.DefaultBranch != nil {
			t.Fatal(r)
		}
	}
	if _, e := m.Reserve([]string{v[3].ID}); !core.IsKind(e, core.Conflict) {
		t.Fatal(e)
	}
	release, e := m.Reserve([]string{v[0].ID, v[1].ID})
	must(t, e)
	release()
}
func TestByName(t *testing.T) {
	m := setup(t)
	notes := repo(t, m.code+"/notes")
	repo(t, m.code+"/group/docs")
	wiki := repo(t, m.dir+"/other/wiki")
	v := m.declare("repos:\n  notes: {}\n  docs: {}\n  wiki: {}\n")
	if v[2].Path != notes || !v[2].Available || v[1].Available || v[3].Available {
		t.Fatal(v)
	}
	r := m.register(wiki, "")
	if r.ID != v[3].ID || !r.Available || !r.Declared || r.Path != wiki {
		t.Fatal(r)
	}
	m.names("home,docs,notes,wiki")
}
func TestHandRegistered(t *testing.T) {
	m := setup(t)
	a := m.register(repo(t, m.dir+"/other/api"), "")
	repo(t, m.code+"/api", "git@github.com:you/api.git")
	b := m.register(repo(t, m.dir+"/scratch"), "")
	v := m.declare("repos:\n  api: {url: git@github.com:you/api.git, setup: make deps, checks: [make test]}\n")
	m.names("home,api,scratch")
	r := v[1]
	if r.ID != a.ID || r.Path != a.Path || !r.Declared || !r.Available || *r.URL != "git@github.com:you/api.git" || *r.Setup != "make deps" || !slices.Equal(r.Checks, []string{"make test"}) || v[2].Declared {
		t.Fatal(v)
	}
	for _, id := range []string{a.ID, v[0].ID} {
		if !core.IsKind(m.remove(id), core.Conflict) {
			t.Fatal()
		}
	}
	must(t, m.remove(b.ID))
	v = m.declare("repos: {}\n")
	m.names("home,api")
	if !reflect.DeepEqual(v[1], a) {
		t.Fatal(v)
	}
	must(t, m.remove(a.ID))
}
func TestStable(t *testing.T) {
	m := setup(t)
	yaml := "repos:\n  api: {url: git@github.com:you/api.git}\n  docs: {}\n"
	v := m.declare(yaml)
	if len(v) != 3 || v[0].ID == v[1].ID || v[1].ID == v[2].ID || v[2].ID == v[0].ID {
		t.Fatal(v)
	}
	check := func(rows []proto.Repo) {
		t.Helper()
		if len(rows) != 3 {
			t.Fatal(rows)
		}
		for i, r := range rows {
			if r.Name != v[i].Name || r.ID != v[i].ID {
				t.Fatal(rows)
			}
		}
	}
	check(m.refresh())
	repo(t, m.code+"/api", "https://github.com/you/api")
	if !m.refresh()[1].Available {
		t.Fatal()
	}
	check(m.List())
	m.Registry = Load(m.path)
	check(m.refresh())
	m.declare("repos:\n  docs: {}\n")
	m.names("home,docs")
	check(m.declare(yaml))
	h := m.register(m.home, "")
	if !h.Home || h.ID != v[0].ID {
		t.Fatal(h)
	}
	check(m.List())
	must(t, m.remove(h.ID))
	check(m.List())
	m.Registry = Load(m.path)
	check(m.refresh())
}
func TestProblems(t *testing.T) {
	m := setup(t)
	m.register(repo(t, m.dir+"/scratch"), "")
	must(t, m.Refresh(t.Context(), proto.Settings{}))
	m.names("scratch")
	if r := m.refresh()[0]; !r.Available || !strings.Contains(*r.Problem, "has no .calin/repos.yaml") {
		t.Fatal(r)
	}
	m.names("home,scratch")
	if !strings.Contains(*m.declare("repos: [api, web\n")[0].Problem, "does not parse") || len(m.Sets()) != 0 {
		t.Fatal()
	}
	m.names("home,scratch")
	if !strings.Contains(*m.declare("repos:\n  a/b: {}\n  ok: {}\n")[0].Problem, "a/b") {
		t.Fatal()
	}
	m.names("home,ok,scratch")
	if m.declare("repos:\n  ok: {}\n")[0].Problem != nil {
		t.Fatal()
	}
	must(t, os.Rename(m.home+"/.git", m.home+"/gone"))
	if h := m.refresh()[0]; !h.Home || h.Available || h.Problem == nil {
		t.Fatal(h)
	}
	m.names("home,scratch")
}
func TestHome(t *testing.T) {
	m := setup(t)
	m.register(repo(t, m.dir+"/other/home"), "")
	v := m.declare("repos:\n  home-home: {}\n")
	m.names("home-home-2,home,home-home")
	if !v[0].Home || v[0].Path != m.home {
		t.Fatal(v)
	}
	if _, e := m.Register(t.Context(), repo(t, m.code+"/x"), "home-home-2"); !core.IsKind(e, core.Conflict) {
		t.Fatal(e)
	}
	m = setup(t)
	gitCmd(t, m.home, "remote", "add", "origin", "git@github.com:you/home.git")
	m.cfg.ScanRoots = []string{m.dir}
	v = m.declare("repos:\n  base: {url: git@github.com:you/home.git}\n")
	m.names("base")
	if !v[0].Home || !v[0].Declared || !v[0].Available {
		t.Fatal(v)
	}
}
func TestSets(t *testing.T) {
	m := setup(t)
	s := m.register(repo(t, m.dir+"/scratch"), "")
	v := m.declare("repos: {web: {}, api: {}}\nsets:\n  storefront: [web, api, web]\n  all: [scratch, api, gone, web]\n  empty: []\n")
	api, web := v[1].ID, v[3].ID
	if !reflect.DeepEqual(m.Sets(), []proto.RepoSet{{Name: "storefront", RepoIDs: []string{web, api}}, {Name: "all", RepoIDs: []string{s.ID, api, web}}, {Name: "empty"}}) {
		t.Fatal(m.Sets())
	}
	if len(m.declare("repos: {}")) != 2 || len(m.Sets()) != 0 {
		t.Fatal()
	}
}
func TestClone(t *testing.T) {
	m := setup(t)
	up := committed(t, m.dir+"/upstream/api")
	s := m.register(repo(t, m.dir+"/scratch"), "")
	repo(t, m.code+"/here", "git@github.com:you/here.git")
	v := m.declare("repos:\n  api: {url: " + up + "}\n  here: {url: git@github.com:you/here.git}\n  docs: {}\n")
	api := v[1]
	if api.Available || api.Cloning || !core.IsKind(m.StartClone(t.Context(), "nope", m.cfg), core.Missing) {
		t.Fatal(v)
	}
	for _, id := range []string{s.ID, v[3].ID, v[2].ID, v[0].ID} {
		if !core.IsKind(m.StartClone(t.Context(), id, m.cfg), core.Conflict) {
			t.Fatal(id)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	must(t, m.StartClone(ctx, api.ID, m.cfg))
	m.Wait()
	api.Path = *m.cfg.CloneRoot + "/api"
	api.DefaultBranch = new("main")
	api.RemoteURL = &up
	api.Available = true
	if !reflect.DeepEqual(*m.Get(api.ID), api) || gitCmd(t, api.Path, "rev-parse", "HEAD") != gitCmd(t, up, "rev-parse", "HEAD") {
		t.Fatal(m.List())
	}
	if !core.IsKind(m.StartClone(t.Context(), api.ID, m.cfg), core.Conflict) {
		t.Fatal()
	}
	m.Registry = Load(m.path)
	m.refresh()
	if !reflect.DeepEqual(*m.Get(api.ID), api) {
		t.Fatal(m.List())
	}
}
func TestFailedClone(t *testing.T) {
	m := setup(t)
	up := m.dir + "/upstream/gone"
	v := m.declare("repos:\n  api: {url: " + up + "}\n")
	run := func() proto.Repo {
		must(t, m.StartClone(t.Context(), v[1].ID, m.cfg))
		m.Wait()
		return *m.Get(v[1].ID)
	}
	f := run()
	p := *f.Problem
	if f.Available || f.Cloning || !strings.Contains(p, "does not exist") || !strings.HasPrefix(p, "fatal:") || strings.Contains(p, "git clone") || p != strings.TrimSpace(p) {
		t.Fatal(f, p)
	}
	dest := *m.cfg.CloneRoot + "/api"
	if _, e := os.Stat(dest); !os.IsNotExist(e) || *m.refresh()[1].Problem != p {
		t.Fatal(e)
	}
	write(t, dest+"/mine.txt", "keep")
	if !strings.Contains(*run().Problem, "already exists") {
		t.Fatal()
	}
	if _, err := os.Stat(dest + "/mine.txt"); err != nil {
		t.Fatal(err)
	}
	must(t, os.Rename(dest, m.dir+"/mine"))
	committed(t, up)
	if r := run(); !r.Available || r.Problem != nil {
		t.Fatal(r)
	}
}
func TestCloning(t *testing.T) {
	m := setup(t)
	v := m.declare("repos: {api: {url: /missing}}")
	m.cloning["api"] = true
	id := v[1].ID
	if r := m.Get(id); !r.Cloning || r.Available || !core.IsKind(m.StartClone(t.Context(), id, m.cfg), core.Conflict) || !m.refresh()[1].Cloning {
		t.Fatal(r)
	}
}

func TestRegistrySaveRollback(t *testing.T) {
	m := setup(t)
	a := m.register(repo(t, m.code+"/a"), "")
	b := repo(t, m.code+"/b")
	must(t, os.Mkdir(m.path+".tmp", 0700))
	write(t, m.path+".tmp/keep", "")
	if _, err := m.Register(t.Context(), b, ""); !core.IsKind(err, core.IO) {
		t.Fatal(err)
	}
	m.names("a")
	if err := m.remove(a.ID); !core.IsKind(err, core.IO) {
		t.Fatal(err)
	}
	m.names("a")
}
func TestHomeRegisteredFirst(t *testing.T) {
	m := setup(t)
	home := m.register(m.home, "")
	m.declare("repos: {}")
	must(t, m.remove(home.ID))
	m.names("home")
	m.Registry = Load(m.path)
	if got := m.refresh()[0]; !got.Home || got.ID != home.ID {
		t.Fatal(got)
	}
}
func TestDoubleRelease(t *testing.T) {
	m := setup(t)
	id := m.register(repo(t, m.code+"/a"), "").ID
	first, e := m.Reserve([]string{id})
	must(t, e)
	second, e := m.Reserve([]string{id})
	must(t, e)
	first()
	first()
	if err := m.remove(id); !core.IsKind(err, core.Conflict) {
		t.Fatal(err)
	}
	second()
	must(t, m.remove(id))
}
func TestCancelledRefresh(t *testing.T) {
	m := setup(t)
	before := m.declare("repos: {a: {}}")
	data := read(t, m.path)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := m.Refresh(ctx, proto.Settings{}); err != context.Canceled || !reflect.DeepEqual(before, m.List()) || data != read(t, m.path) {
		t.Fatal(err, m.List())
	}
}
func TestRefreshForgetsCloneProblem(t *testing.T) {
	m := setup(t)
	src := "repos: {api: {url: " + m.dir + "/missing}}"
	id := m.declare(src)[1].ID
	must(t, m.StartClone(t.Context(), id, m.cfg))
	m.Wait()
	if m.Get(id).Problem == nil {
		t.Fatal("missing clone problem")
	}
	m.declare("repos: {}")
	if v := m.declare(src)[1]; v.Problem != nil {
		t.Fatal(*v.Problem)
	}
}
