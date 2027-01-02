package server

import (
	"fmt"
	"net/url"
	"os"
	"reflect"
	"slices"
	"testing"

	"calin/internal/proto"
)

func postOK[T any](m *managed, path, body string) T {
	m.t.Helper()
	return read[T](m.t, m.expect(200, "POST", path, body), 200)
}

func TestFolders(t *testing.T) {
	m := manage(t, managedOptions{})
	root := t.TempDir()
	m.clone(root, "api")
	check(t, os.Mkdir(root+"/plain", 0755))
	check(t, os.Mkdir(root+"/.hidden", 0755))
	m.write(root+"/notes.txt", "never listed")
	path := "/folders?path=" + url.QueryEscape(root)
	listing := getOne[proto.FolderListing](m, path)
	equal(t, reflect.DeepEqual(listing.Folders, []proto.FolderEntry{{Name: "api", Git: true}, {Name: "plain"}}), true)
	equal(t, len(getOne[proto.FolderListing](m, path+"&hidden=true").Folders), 3)
	m.expect(400, "GET", "/folders?path=relative/x", "")
	m.expect(404, "GET", path+"/none", "")
}

func TestSetupHome(t *testing.T) {
	m := manage(t, managedOptions{})
	home, code := t.TempDir()+"/home", t.TempDir()
	m.expect(409, "POST", "/home/repos", fmt.Sprintf(`{"folder":%q,"paths":[]}`, code))
	body := fmt.Sprintf(`{"path":%q}`, home)
	plan := postOK[proto.HomeSetupPlan](m, "/home/preview", body)
	equal(t, !plan.Exists && plan.GitInit && slices.Contains(plan.Create, ".calin/repos.yaml"), true)
	_, err := os.Stat(home)
	equal(t, os.IsNotExist(err), true)
	setup := postOK[proto.HomeSetup](m, "/home/init", body)
	equal(t, slices.Equal(setup.Created, plan.Create), true)
	equal(t, *setup.Settings.HomeRepo, home)
	m.git(home, "config", "user.name", "Calin Test")
	m.git(home, "config", "user.email", "test@calin.invalid")
	api, web := m.clone(code, "api"), m.clone(code, "web")
	m.git(api, "remote", "add", "origin", "git@example.com:me/api.git")
	check(t, os.MkdirAll(code+"/.worktrees/api-x/.git", 0755))
	scan := func() []proto.FoundRepo {
		return postOK[proto.FolderScan](m, "/home/scan", fmt.Sprintf(`{"path":%q}`, code)).Repos
	}
	found := scan()
	equal(t, len(found), 2)
	equal(t, found[0].Name == "api" && found[1].Name == "web" && !found[0].Declared && !found[1].Declared, true)
	m.expect(400, "POST", "/home/repos", fmt.Sprintf(`{"folder":%q,"paths":[%q]}`, code, t.TempDir()))
	added := postOK[proto.AddedRepos](m, "/home/repos", fmt.Sprintf(`{"folder":%q,"paths":[%q,%q]}`, code, api, web))
	equal(t, slices.Equal(added.Added, []string{"api", "web"}), true)
	equal(t, added.Status.ReposFileUncommitted, true)
	equal(t, slices.Equal(getOne[proto.Settings](m, "/settings").ScanRoots, []string{code}), true)
	repos := getList[proto.Repo](m, "/repos")
	for _, name := range added.Added {
		equal(t, slices.ContainsFunc(repos, func(r proto.Repo) bool { return r.Name == name && r.Declared && r.Available }), true)
	}
	again := scan()
	equal(t, len(again) == 2 && again[0].Declared && again[1].Declared, true)
	m.expect(403, "POST", "/home/commit", "{}")
	committed := read[proto.HomeCommit](t, m.confirmed(200, "POST", "/home/commit", `{"action":"commit_home_repos"}`, ""), 200)
	equal(t, committed.Commit != nil && !committed.Status.ReposFileUncommitted, true)
	equal(t, m.git(home, "show", "--name-only", "--format=%s", "HEAD"), "chore(home): add repos\n\n.calin/repos.yaml")
	status := getOne[proto.HomeStatus](m, "/home/status")
	equal(t, *status.HomeRepo, home)
	equal(t, status.ReposFileUncommitted, false)
}

func TestHomePull(t *testing.T) {
	for _, live := range []bool{false, true} {
		t.Run(fmt.Sprintf("live=%t", live), func(t *testing.T) {
			m := manage(t, managedOptions{live: live})
			const path = "/home/pull"
			equal(t, getOne[proto.HomePull](m, path).Enabled, false)
			m.expect(409, "POST", path, "")
			dir := t.TempDir()
			seed := m.clone(dir, "seed")
			home := dir + "/home"
			m.git(dir, "clone", "-q", seed, "home")
			m.configure(fmt.Sprintf(`{"home_repo":%q}`, home))
			if !live {
				m.git(home, "remote", "set-url", "origin", "/nonexistent/calin/remote")
				before := getOne[proto.HomePull](m, path)
				equal(t, before.Enabled, true)
				equal(t, before.Outcome.Kind, "up_to_date")
				after := postOK[proto.HomePull](m, path, "")
				equal(t, after.Outcome.Kind, "up_to_date")
				equal(t, after.LastPulledAt != nil, true)
				return
			}
			m.write(seed+"/new.txt", "new\n")
			m.git(seed, "add", "-A")
			m.git(seed, "commit", "-qm", "new")
			pulled := postOK[proto.HomePull](m, path, "")
			equal(t, pulled.Enabled && !pulled.Running, true)
			equal(t, pulled.Outcome.Kind, "pulled")
			equal(t, contents(t, home+"/new.txt"), "new\n")
			equal(t, *pulled.Head, m.git(home, "rev-parse", "--short", "HEAD"))
			equal(t, pulled.LastPulledAt != nil && pulled.NextAt != nil, true)
			equal(t, reflect.DeepEqual(getOne[proto.HomePull](m, path), pulled), true)
			m.configure(fmt.Sprintf(`{"home_repo":%q,"home_pull":false}`, home))
			off := getOne[proto.HomePull](m, path)
			equal(t, !off.Enabled && off.NextAt == nil, true)
			equal(t, postOK[proto.HomePull](m, path, "").Outcome.Kind, "up_to_date")
		})
	}
}

func TestRepoSettingsHTTP(t *testing.T) {
	m := manage(t, managedOptions{})
	home := m.clone(t.TempDir(), "home")
	m.write(home+"/.calin/repos.yaml", "repos:\n  api: {}\n")
	m.configure(fmt.Sprintf(`{"home_repo":%q}`, home))
	api := getList[proto.Repo](m, "/repos")[1]
	path := "/repos/" + api.ID + "/settings"
	saved := read[proto.RepoSettingsSaved](t, m.expect(200, "PUT", path, `{"checks":["test"],"setup":"true","prod_branch":"live"}`), 200)
	equal(t, *saved.Repos[1].ProdBranch, "live")
	m.expect(400, "PUT", path, `{"dev_branch":"a b"}`)
	m.expect(404, "PUT", "/repos/"+api.ID+"/commands", `{}`)
	equal(t, *saved.Repos[1].Setup, "true")
	equal(t, saved.Repos[1].Checks[0], "test")
	m.write(m.home+"/repo_proposals.json", fmt.Sprintf(`{"proposals":[{"id":"a","key":"checks","repo_name":"api","repo_id":%q,"value":["true"],"session_id":"fixture","reason":"test","proposed_at":1},{"id":"b","key":"clean","repo_name":"api","repo_id":%q,"value":["clean"],"session_id":"fixture","reason":"other","proposed_at":2}]}`, api.ID, api.ID))
	equal(t, len(getList[proto.RepoProposal](m, "/repo-proposals")), 2)
	status(t, call(m, "POST", apiRoot+"/repo-proposals/a/accept", ""), 403)
	equal(t, postOK[proto.RepoSettingsSaved](m, "/repo-proposals/a/accept", "").Repos[1].Checks[0], "true")
	m.expect(204, "DELETE", "/repo-proposals/b", "")
	equal(t, len(getList[proto.RepoProposal](m, "/repo-proposals")), 0)
}
