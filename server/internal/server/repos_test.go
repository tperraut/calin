package server

import (
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/core/settings"
	"calin/internal/process"
	"calin/internal/proto"
)

func (m *managed) git(dir string, args ...string) string {
	m.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(process.Environ("GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C")
	out, err := process.Run(m.t.Context(), cmd, process.Options{})
	check(m.t, err)
	if !out.Status.Success() {
		m.t.Fatalf("git %v: %s", args, out.Stderr)
	}
	return strings.TrimSpace(string(out.Stdout))
}

func (m *managed) write(path, contents string) {
	m.t.Helper()
	check(m.t, os.MkdirAll(filepath.Dir(path), 0755))
	check(m.t, os.WriteFile(path, []byte(contents), 0644))
}

func (m *managed) clone(parent, name string) string {
	m.t.Helper()
	dir := filepath.Join(parent, name)
	m.write(dir+"/README.md", "# readme\n")
	m.write(dir+"/src/lib.rs", "pub fn one() -> u8 {\n    1\n}\n")
	m.git(dir, "init", "-q", "-b", "main")
	m.git(dir, "config", "user.name", "Calin Test")
	m.git(dir, "config", "user.email", "test@calin.invalid")
	m.git(dir, "config", "commit.gpgsign", "false")
	m.git(dir, "config", "core.hooksPath", os.DevNull)
	m.git(dir, "add", "-A")
	m.git(dir, "commit", "-qm", "initial")
	path, err := filepath.EvalSymlinks(dir)
	check(m.t, err)
	return path
}

func (m *managed) register(path string) proto.Repo {
	m.t.Helper()
	return read[proto.Repo](m.t, m.expect(201, "POST", "/repos", fmt.Sprintf(`{"path":%q}`, path)), 201)
}

func (m *managed) repo(name string) proto.Repo { return m.register(m.clone(m.t.TempDir(), name)) }

func (m *managed) configure(body string) proto.Settings {
	m.t.Helper()
	return read[proto.Settings](m.t, m.expect(200, "PUT", "/settings", body), 200)
}

func (m *managed) repos(w *httptest.ResponseRecorder) []proto.Repo {
	m.t.Helper()
	repos, err := proto.UnmarshalList[proto.Repo](w.Body.Bytes())
	check(m.t, err)
	return repos
}

func TestRegistry(t *testing.T) {
	m := manage(t, managedOptions{})
	equal(t, len(getList[proto.Repo](m, "/repos")), 0)
	web := m.repo("web")
	equal(t, web.Name, "web")
	equal(t, *web.DefaultBranch, "main")
	apiPath := m.clone(t.TempDir(), "api")
	api := read[proto.Repo](t, m.expect(201, "POST", "/repos", fmt.Sprintf(`{"path":%q,"name":"backend"}`, apiPath)), 201)
	equal(t, api.Name, "backend")
	equal(t, api.Path, apiPath)
	equal(t, reflect.DeepEqual(getList[proto.Repo](m, "/repos"), []proto.Repo{api, web}), true)
	other := m.clone(t.TempDir(), "other")
	for _, path := range []string{t.TempDir(), web.Path + "/src", other + "/missing", "relative/path", ""} {
		m.expect(400, "POST", "/repos", fmt.Sprintf(`{"path":%q}`, path))
	}
	for _, bad := range []string{`{"name":"no path"}`, `{"path":7}`, fmt.Sprintf(`{"path":%q,"name":".."}`, other), fmt.Sprintf(`{"path":%q,"name":"a/b"}`, other)} {
		m.expect(400, "POST", "/repos", bad)
	}
	m.expect(409, "POST", "/repos", fmt.Sprintf(`{"path":%q,"name":"web"}`, other))
	m.expect(409, "POST", "/repos", fmt.Sprintf(`{"path":%q,"name":"again"}`, web.Path))
	equal(t, len(getList[proto.Repo](m, "/repos")), 2)
	id := m.create(fmt.Sprintf(`{"prompt":"use it","repos":[{"repo_id":%q,"mode":"live"}]}`, api.ID)).ID
	m.expect(409, "DELETE", "/repos/"+api.ID, "")
	m.review(id)
	m.expect(409, "DELETE", "/repos/"+api.ID, "")
	m.expect(204, "DELETE", "/repos/"+web.ID, "")
	m.expect(404, "DELETE", "/repos/"+web.ID, "")
	m.expect(404, "DELETE", "/repos/nope", "")
	_, err := os.Stat(web.Path + "/.git")
	check(t, err)
	m.expect(202, "POST", "/sessions/"+id+"/stop", "")
	m.expect(204, "DELETE", "/repos/"+api.ID, "")
	equal(t, len(getList[proto.Repo](m, "/repos")), 0)
}

func TestRepoDefaultBranch(t *testing.T) {
	m := manage(t, managedOptions{})
	path := m.clone(t.TempDir(), "api")
	m.git(path, "remote", "add", "origin", path)
	for _, branch := range []string{"main", "dev"} {
		m.git(path, "update-ref", "refs/remotes/origin/"+branch, "HEAD")
	}
	base := "/repos/" + m.register(path).ID
	equal(t, m.expect(200, "GET", base+"/branches", "").Body.String(), `["dev","main"]`)
	set := base + "/default-branch"
	repos := m.repos(m.expect(200, "PUT", set, `{"branch":"dev"}`))
	equal(t, *repos[0].DefaultBranch, "dev")
	m.expect(404, "PUT", set, `{"branch":"nope"}`)
	equal(t, reflect.DeepEqual(m.repos(m.expect(200, "POST", set+"/refresh", "")), repos), true)
	m.expect(409, "GET", "/repos/"+m.repo("plain").ID+"/branches", "")
}

func TestReplaceSettings(t *testing.T) {
	m := manage(t, managedOptions{})
	defaults := getOne[proto.Settings](m, "/settings")
	names := []string{}
	for _, role := range *defaults.Roles {
		names = append(names, role.Name)
	}
	equal(t, strings.Join(names, ","), "planner,explorer,coder,debugger,tester,reviewer")
	equal(t, defaults.HomeRepo == nil, true)
	equal(t, len(defaults.ScanRoots), 0)
	equal(t, *defaults.CloneRoot, m.home+"/repos")
	equal(t, *defaults.DefaultPermissionMode, "autonomous")
	equal(t, *defaults.MaxParallel, 4)
	equal(t, *defaults.GithubRefreshMinutes, 5)
	equal(t, *defaults.LeadRole, "planner")
	equal(t, *defaults.MaxChildren, 4)
	equal(t, *defaults.MaxDepth, 3)
	equal(t, *defaults.CompactionThresholdPercent, 25)
	root := t.TempDir()
	home := m.clone(root, "home")
	stored := m.configure(fmt.Sprintf(`{"home_repo":%q,"scan_roots":[%q],"clone_root":%q}`, home, root, root+"/clones"))
	equal(t, *stored.HomeRepo, home)
	equal(t, stored.ScanRoots[0], root)
	equal(t, *stored.CloneRoot, root+"/clones")
	equal(t, reflect.DeepEqual(getOne[proto.Settings](m, "/settings"), stored), true)
	reopened := settings.Load(core.NewHome(m.home)).Get()
	data, err := proto.Marshal(&reopened)
	check(t, err)
	equal(t, string(data), m.expect(200, "GET", "/settings", "").Body.String())
	partial := m.configure(fmt.Sprintf(`{"scan_roots":[%q]}`, root))
	equal(t, partial.HomeRepo == nil, true)
	equal(t, *partial.CloneRoot, *defaults.CloneRoot)
	equal(t, reflect.DeepEqual(m.configure("{}"), defaults), true)
}

func TestBadSettings(t *testing.T) {
	m := manage(t, managedOptions{})
	home := m.clone(t.TempDir(), "home")
	m.write(home+"/.calin/repos.yaml", "repos:\n  api: {}\n")
	stored := m.configure(fmt.Sprintf(`{"home_repo":%q}`, home))
	before := getList[proto.Repo](m, "/repos")
	for _, path := range []string{t.TempDir(), home + "/src", home + "/missing", "relative/home"} {
		m.expect(400, "PUT", "/settings", fmt.Sprintf(`{"home_repo":%q}`, path))
	}
	for _, body := range []string{fmt.Sprintf(`{"home_repo":%q,"scan_roots":[%q,%q]}`, home, home, home+"/missing"), fmt.Sprintf(`{"scan_roots":[%q]}`, home+"/README.md"), `{"scan_roots":["relative"]}`, `{"clone_root":"relative"}`, `{"scan_roots":"one"}`, `{"home_repo":7}`, "[]", `{"home_repo"`} {
		m.expect(400, "PUT", "/settings", body)
	}
	equal(t, reflect.DeepEqual(getOne[proto.Settings](m, "/settings"), stored), true)
	equal(t, reflect.DeepEqual(getList[proto.Repo](m, "/repos"), before), true)
	m.expect(405, "POST", "/settings", "{}")
}

func TestHomeCatalog(t *testing.T) {
	m := manage(t, managedOptions{})
	home, code := m.clone(t.TempDir(), "home"), t.TempDir()
	api := m.clone(code, "api")
	m.git(api, "remote", "add", "origin", "ssh://git@github.com/you/api")
	scratch := m.repo("scratch")
	equal(t, len(getList[proto.Repo](m, "/repos")), 1)
	equal(t, len(getList[proto.RepoSet](m, "/repo-sets")), 0)
	file := home + "/.calin/repos.yaml"
	m.write(file, `repos:
  web: { url: https://github.com/you/web.git }
  api: { url: git@github.com:you/api.git, checks: ["cargo test"], setup: "cargo fetch" }
sets:
  storefront: [web, api, gone]
  tools: [scratch]
`)
	m.configure(fmt.Sprintf(`{"home_repo":%q,"scan_roots":[%q]}`, home, code))
	repos := getList[proto.Repo](m, "/repos")
	equal(t, len(repos), 4)
	h, a, s, w := repos[0], repos[1], repos[2], repos[3]
	equal(t, h.Home && h.Available && h.Problem == nil, true)
	equal(t, a.Declared && a.Available, true)
	equal(t, a.Path, api)
	equal(t, *a.URL, "git@github.com:you/api.git")
	equal(t, *a.Setup, "cargo fetch")
	equal(t, strings.Join(a.Checks, ","), "cargo test")
	equal(t, reflect.DeepEqual(s, scratch), true)
	equal(t, w.Name, "web")
	equal(t, w.Declared && !w.Available && !w.Cloning && w.Path == "", true)
	equal(t, reflect.DeepEqual(getList[proto.RepoSet](m, "/repo-sets"), []proto.RepoSet{{Name: "storefront", RepoIDs: []string{w.ID, a.ID}}, {Name: "tools", RepoIDs: []string{s.ID}}}), true)
	for _, r := range []proto.Repo{h, a, w} {
		m.expect(409, "DELETE", "/repos/"+r.ID, "")
	}
	m.expect(409, "POST", "/sessions", fmt.Sprintf(`{"prompt":"needs web","repos":[{"repo_id":%q}]}`, w.ID))
	m.git(m.clone(code, "web"), "remote", "add", "origin", "git@github.com:you/web.git")
	m.write(file, "repos:\n  web: { url: https://github.com/you/web.git }\n")
	equal(t, reflect.DeepEqual(getList[proto.Repo](m, "/repos"), repos), true)
	refreshed := m.repos(m.expect(200, "POST", "/repos/refresh", ""))
	equal(t, len(refreshed), 3)
	equal(t, refreshed[0].Name+refreshed[1].Name+refreshed[2].Name, "homescratchweb")
	equal(t, refreshed[2].ID, w.ID)
	equal(t, refreshed[2].Available, true)
	equal(t, reflect.DeepEqual(getList[proto.Repo](m, "/repos"), refreshed), true)
	equal(t, len(getList[proto.RepoSet](m, "/repo-sets")), 0)
}

func TestBrokenCatalog(t *testing.T) {
	m := manage(t, managedOptions{})
	home := m.clone(t.TempDir(), "home")
	scratch := m.repo("scratch")
	m.configure(fmt.Sprintf(`{"home_repo":%q}`, home))
	for _, yaml := range []string{"", "repos: [api\n", "repos:\n  api: 7\n"} {
		if yaml != "" {
			m.write(home+"/.calin/repos.yaml", yaml)
		}
		repos := m.repos(m.expect(200, "POST", "/repos/refresh", ""))
		equal(t, len(repos), 2)
		equal(t, repos[0].Home && strings.Contains(*repos[0].Problem, "repos.yaml"), true)
		equal(t, reflect.DeepEqual(repos[1], scratch), true)
		equal(t, len(getList[proto.RepoSet](m, "/repo-sets")), 0)
	}
}

func TestCloneRepo(t *testing.T) {
	m := manage(t, managedOptions{})
	home, code, dest := m.clone(t.TempDir(), "home"), t.TempDir(), t.TempDir()
	upstream := m.clone(t.TempDir(), "api")
	m.repo("scratch")
	m.git(m.clone(code, "here"), "remote", "add", "origin", code+"/here")
	m.write(home+"/.calin/repos.yaml", fmt.Sprintf("repos:\n  api: { url: file://%s }\n  gone: { url: %s }\n  here: { url: %s }\n  docs: {}\n", upstream, code+"/missing", code+"/here"))
	m.configure(fmt.Sprintf(`{"home_repo":%q,"scan_roots":[%q],"clone_root":%q}`, home, code, dest))
	ids := map[string]string{}
	for _, r := range getList[proto.Repo](m, "/repos") {
		ids[r.Name] = r.ID
	}
	m.expect(404, "POST", "/repos/nope/clone", "")
	for _, name := range []string{"here", "docs", "home", "scratch"} {
		m.expect(409, "POST", "/repos/"+ids[name]+"/clone", "")
	}
	clone := func(name string) proto.Repo {
		m.expect(202, "POST", "/repos/"+ids[name]+"/clone", "")
		ticks := time.NewTicker(10 * time.Millisecond)
		defer ticks.Stop()
		limit := time.After(10 * time.Second)
		for {
			select {
			case <-limit:
				t.Fatal("clone never ended")
			case <-ticks.C:
				for _, r := range getList[proto.Repo](m, "/repos") {
					if r.ID == ids[name] && !r.Cloning {
						return r
					}
				}
			}
		}
	}
	api := clone("api")
	equal(t, api.Available && api.Problem == nil, true)
	equal(t, api.Path, dest+"/api")
	_, err := os.Stat(api.Path + "/README.md")
	check(t, err)
	m.expect(409, "POST", "/repos/"+api.ID+"/clone", "")
	gone := clone("gone")
	equal(t, !gone.Available && strings.Contains(*gone.Problem, "does not exist"), true)
	_, err = os.Stat(dest + "/gone")
	equal(t, os.IsNotExist(err), true)
	s := m.create(fmt.Sprintf(`{"prompt":"use it","repos":[{"repo_id":%q}]}`, api.ID))
	equal(t, m.review(s.ID).Repos[0].Name, "api")
}
