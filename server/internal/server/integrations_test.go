package server

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"calin/internal/core/manager"
	"calin/internal/proto"
)

func TestRepoIssues(t *testing.T) {
	m := manage(t, managedOptions{})
	base := "/repos/" + m.repo("api").ID + "/issues"
	open := getList[proto.Issue](m, base)
	equal(t, len(open), 3)
	for i, n := range []uint32{4, 3, 2} {
		equal(t, open[i].Number, n)
	}
	closed := getList[proto.Issue](m, base+"?state=closed")
	equal(t, len(closed), 2)
	equal(t, closed[0].Number, 5)
	equal(t, *closed[0].StateReason, "not_planned")
	equal(t, closed[1].Number, 1)
	equal(t, *closed[1].StateReason, "completed")
	equal(t, len(getList[proto.Issue](m, base+"?state=open&q=dark%20theme")), 1)
	detail := getOne[proto.IssueDetail](m, base+"/3")
	equal(t, reflect.DeepEqual(detail.Issue, open[1]), true)
	equal(t, detail.Body != "", true)
	for _, p := range []string{"?state=merged", "/abc", "/-1", "/4294967296"} {
		m.expect(400, "GET", base+p, "")
	}
	for _, p := range []string{base + "/99", "/repos/nope/issues", "/repos/nope/issues/1"} {
		m.expect(404, "GET", p, "")
	}
}

func TestIssuesWithoutGithub(t *testing.T) {
	m := manage(t, managedOptions{live: true})
	id := m.repo("api").ID
	base := "/repos/" + id + "/issues"
	for _, path := range []string{base, base + "/1"} {
		equal(t, strings.Contains(m.expect(409, "GET", path, "").Body.String(), "GitHub"), true)
	}
	m.expect(409, "POST", "/sessions", fmt.Sprintf(`{"prompt":"Fix it","issue":{"repo_id":%q,"number":1}}`, id))
}

func TestIssueSession(t *testing.T) {
	m := manage(t, managedOptions{})
	id := m.repo("api").ID
	body := func(repo string, n int, prompt string) string {
		return fmt.Sprintf(`{"prompt":%q,"issue":{"repo_id":%q,"number":%d}}`, prompt, repo, n)
	}
	s := m.create(body(id, 4, "Make it work on phones"))
	equal(t, s.Issue.RepoID, id)
	equal(t, s.Issue.Number, 4)
	equal(t, strings.HasSuffix(s.Issue.URL, "/api/issues/4"), true)
	equal(t, s.Prompt, "Make it work on phones")
	equal(t, *m.detail(s.ID).Session.Issue, *s.Issue)
	equal(t, m.review(s.ID).Repos[0].RepoID, id)
	m.expect(400, "POST", "/sessions", body(id, 99, "Fix it"))
	m.expect(400, "POST", "/sessions", body("nope", 1, "Fix it"))
	blank := m.create(body(id, 4, " "))
	equal(t, strings.HasPrefix(blank.Prompt, "Work on issue #4: "), true)
	equal(t, strings.HasPrefix(blank.Title, "Sample issue: "), true)
	m.expect(400, "POST", "/sessions", `{"prompt":" "}`)
}

func TestRunnersAndRoles(t *testing.T) {
	m := manage(t, managedOptions{})
	list := getList[proto.RunnerInfo](m, "/runners")
	equal(t, len(list), 1)
	equal(t, list[0].Default && list[0].ID == "mock", true)
	models := list[0].Models
	equal(t, len(models), 2)
	equal(t, models[0].ID, "mock-1")
	equal(t, models[1].ID, "mock-2")
	roles := getList[proto.Role](m, "/roles/defaults")
	equal(t, len(roles), 6)
	for _, role := range roles {
		equal(t, role.Description != "", true)
	}
	lead := getOne[proto.RolePrompt](m, "/roles/planner/prompt")
	equal(t, strings.Contains(lead.Text, "## Your role: planner"), true)
	equal(t, strings.Contains(lead.Text, "You are a child session"), false)
	child := getOne[proto.RolePrompt](m, "/roles/coder/prompt?as=child")
	equal(t, strings.Contains(child.Text, "You are a child session"), true)
	m.expect(404, "GET", "/roles/nobody/prompt", "")
	m.expect(400, "GET", "/roles/coder/prompt?as=boss", "")
}

func TestUsageAndLimits(t *testing.T) {
	m := manage(t, managedOptions{})
	empty := getOne[proto.Usage](m, "/usage")
	equal(t, empty.By, "day")
	equal(t, empty.Totals.Sessions, 0)
	equal(t, len(empty.Rows) >= 30 && len(empty.Rows) <= 31, true)
	const limits = "/usage/limits"
	ticks := time.NewTicker(10 * time.Millisecond)
	defer ticks.Stop()
	timeout := time.After(10 * time.Second)
	plain := getList[proto.RunnerLimits](m, limits)
	for len(plain) == 0 {
		select {
		case <-ticks.C:
			plain = getList[proto.RunnerLimits](m, limits)
		case <-timeout:
			t.Fatal("no limits")
		}
	}
	equal(t, plain[0].Runner, "mock")
	equal(t, plain[0].Windows[0].Name, "five_hour")
	fresh := getList[proto.RunnerLimits](m, limits+"?fresh=true")
	equal(t, len(fresh), 1)
	equal(t, fresh[0].Runner, "mock")
	equal(t, fresh[0].Windows[0].Name, "five_hour")
	for _, q := range []string{"?fresh=true", ""} {
		equal(t, reflect.DeepEqual(getList[proto.RunnerLimits](m, limits+q), fresh), true)
	}
	m.expect(400, "GET", limits+"?fresh=maybe", "")
	s := m.create(`{"prompt":"spend something"}`)
	m.review(s.ID)
	usage := getOne[proto.Usage](m, "/usage?by=session")
	equal(t, usage.By, "session")
	equal(t, len(usage.Rows), 1)
	equal(t, usage.Rows[0].Key, s.ID)
	equal(t, usage.Rows[0].Label, s.Title)
	equal(t, usage.Totals.TokensIn, 1200)
	ranged := getOne[proto.Usage](m, fmt.Sprintf("/usage?from=%d&by=model", usage.From))
	equal(t, ranged.From, usage.From)
	equal(t, ranged.Rows[0].Key, "mock-1")
	equal(t, getOne[proto.Usage](m, "/usage?runner=claude,mock&model=mock-1").Totals.Sessions, 1)
	none := getOne[proto.Usage](m, "/usage?runner=claude")
	equal(t, none.Totals.Sessions, 0)
	equal(t, none.Options.Runners[0].Value, "mock")
	all := getOne[proto.Usage](m, "/usage?from=0")
	equal(t, all.Previous == nil, true)
	equal(t, all.Totals.Sessions, 1)
	equal(t, getOne[proto.Usage](m, "/usage?by=role").By, "role")
	path := "/usage/sessions/" + s.ID
	detail := getOne[proto.UsageSession](m, path)
	equal(t, detail.Title, s.Title)
	equal(t, detail.Totals.TokensIn, 1200)
	equal(t, detail.Roles[0].Agents[0].Runner, "mock")
	equal(t, len(getOne[proto.UsageSession](m, path+"?runner=claude").Roles), 0)
	m.expect(404, "GET", "/usage/sessions/nobody", "")
	after := getList[proto.RunnerLimits](m, limits)
	equal(t, len(after), 1)
	equal(t, after[0].Runner, "mock")
	for _, query := range []string{"by=week", "from=yesterday", "to=1.5", "from=10&to=5", "from=-5", "runner=a&runner=b"} {
		m.expect(400, "GET", "/usage?"+query, "")
	}
}

func TestCatalogFiles(t *testing.T) {
	dir := t.TempDir()
	m := manage(t, managedOptions{config: func(c *manager.Config) { c.ClaudeDir = dir }})
	equal(t, len(getList[proto.CatalogEntry](m, "/catalog")), 0)
	const body = "---\nname: checker\ndescription: Checks things.\n---\nBody\n"
	m.write(dir+"/agents/checker.md", body)
	m.write(dir+"/agents/broken.md", "---\nname: [oops\n---\n")
	m.write(dir+"/secret.md", "secret")
	entries := getList[proto.CatalogEntry](m, "/catalog")
	equal(t, len(entries), 1)
	a := entries[0]
	equal(t, a.Kind, "agent")
	equal(t, a.Name, "checker")
	equal(t, a.Description, "Checks things.")
	equal(t, a.Source, "user")
	equal(t, *a.Path, dir+"/agents/checker.md")
	const base = "/catalog/file?"
	equal(t, getOne[proto.CatalogFile](m, base+"kind=agent&name=checker&source=user"), proto.CatalogFile{Text: body})
	for _, q := range []string{"kind=agent&name=nobody&source=user", "kind=skill&name=checker&source=user", "kind=agent&name=checker&source=plugin"} {
		m.expect(404, "GET", base+q, "")
	}
	for _, q := range []string{"kind=agent&name=..%2Fsecret&source=user", "kind=agent&name=a%2Fb&source=user", "kind=agent&name=a%00b&source=user", "kind=agent&name=checker", "kind=agent&path=secret.md&source=user"} {
		m.expect(400, "GET", base+q, "")
	}
}
