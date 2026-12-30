package server

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/core/manager"
	"calin/internal/proto"
)

func TestWorkLinks(t *testing.T) {
	m := manage(t, managedOptions{})
	repo := m.repo("api").ID
	id := m.create(fmt.Sprintf(`{"prompt":"Fix it","permission_mode":"autonomous","issue":{"repo_id":%q,"number":4},"repos":[]}`, repo)).ID
	path := "/sessions/" + id + "/links"
	link := fmt.Sprintf(`{"repo_id":%q,"kind":"pull_request","number":5}`, repo)
	made := read[proto.WorkLink](t, m.expect(201, "POST", path, link), 201)
	equal(t, made.Number, 5)
	equal(t, made.Origin, "user")
	m.expect(409, "POST", path, link)
	for _, bad := range []string{fmt.Sprintf(`{"repo_id":%q,"kind":"issue","number":99}`, repo), `{"repo_id":"nope","kind":"issue","number":1}`, fmt.Sprintf(`{"repo_id":%q,"kind":"commit","number":1}`, repo)} {
		m.expect(400, "POST", path, bad)
	}
	m.expect(404, "POST", "/sessions/nope/links", link)
	all := getList[proto.WorkLink](m, "/links?session="+id)
	equal(t, len(all), 2)
	equal(t, all[0].Origin, "started_from")
	equal(t, all[1].Origin, "user")
	issue := "&kind=issue&number=4"
	equal(t, len(getList[proto.WorkLink](m, "/links?repo="+repo+issue)), 1)
	equal(t, reflect.DeepEqual(m.detail(id).Links, all), true)
	for _, q := range []string{"kind=commit", "number=4294967296", "number=-1", "number="} {
		m.expect(400, "GET", "/links?"+q, "")
	}
	del := path + "?repo_id=" + repo
	m.expect(409, "DELETE", del+issue, "")
	pr := del + "&kind=pull_request&number=5"
	m.expect(204, "DELETE", pr, "")
	m.expect(404, "DELETE", pr, "")
	m.expect(400, "DELETE", path+"?repo_id=x", "")
}

func TestReviewLinks(t *testing.T) {
	m := manage(t, managedOptions{})
	m.manager.SetToolEndpoint("http://127.0.0.1:0/api/v1/mcp")
	repo := m.repo("web").ID
	id := m.create(`{"prompt":"Review web #5","permission_mode":"autonomous"}`).ID
	agent := core.AgentRef{SessionID: id, AgentID: m.review(id).Agents[0].ID}
	_, err := m.manager.AgentLinkPullRequest(t.Context(), agent, manager.ReviewTarget{URL: "https://github.com/sample-org/web/pull/5"})
	check(t, err)
	base := "/sessions/" + id
	pulls := base + "/pull-requests"
	before := getList[proto.WorkPullRequest](m, pulls)
	equal(t, len(before), 1)
	equal(t, before[0].Number, 5)
	equal(t, before[0].RepoID, repo)
	m.expect(204, "DELETE", base+"/links?repo_id="+repo+"&kind=pull_request&number=5", "")
	equal(t, len(getList[proto.WorkPullRequest](m, pulls)), 0)
	detail := m.detail(id)
	equal(t, len(detail.Links), 0)
	equal(t, len(detail.Session.LinkedPullRequests), 0)
}

func TestWorkLists(t *testing.T) {
	m := manage(t, managedOptions{})
	repo := m.repo("api").ID
	equal(t, len(getOne[proto.WorkPullRequests](m, "/work/pull-requests?state=all").Items), 4)
	equal(t, len(getOne[proto.WorkPullRequests](m, "/work/pull-requests?repo="+repo).Items), 3)
	equal(t, len(getOne[proto.WorkIssues](m, "/work/issues?state=closed").Items), 2)
	all := getOne[proto.WorkIssues](m, "/work/issues")
	mine := getOne[proto.WorkIssues](m, "/work/issues?assignee=me")
	equal(t, len(mine.Items) > 0 && len(mine.Items) < len(all.Items), true)
	equal(t, len(getOne[proto.WorkRuns](m, "/work/runs").Items) > 0, true)
	for _, bad := range []string{"pull-requests?state=closed", "issues?state=all", "issues?assignee=you"} {
		m.expect(400, "GET", "/work/"+bad, "")
	}
	m.expect(404, "GET", "/work/runs?repo=nope", "")
	path := "/repos/" + repo + "/pull-requests/"
	equal(t, getOne[proto.PullRequestDetail](m, path+"5").PullRequest.Number, 5)
	for _, bad := range []string{"0", "-1", "abc", "4294967296", "abc/diff"} {
		m.expect(400, "GET", path+bad, "")
	}
	m.expect(404, "GET", path+"99", "")
	m.expect(404, "GET", path+"99/diff", "")
	m.expect(404, "GET", "/repos/nope/pull-requests/5/diff", "")
	diff := getOne[proto.PullRequestDiff](m, path+"5/diff")
	equal(t, diff.Truncated, false)
	equal(t, len(diff.Files), 3)
	for i, name := range []string{"src/greeting.rs", "docs/notes.md", "src/legacy.rs"} {
		equal(t, diff.Files[i].Path, name)
		equal(t, diff.Files[i].Status, []proto.ChangeStatus{"modified", "added", "deleted"}[i])
	}
}

func TestWorkRefresh(t *testing.T) {
	m := manage(t, managedOptions{})
	m.expect(200, "GET", "/work/runs?fresh=true", "")
	m.expect(400, "GET", "/work/pull-requests?fresh=maybe", "")
	equal(t, *getOne[proto.Settings](m, "/settings").GithubRefreshMinutes, 5)
	equal(t, *m.configure(`{"scan_roots":[],"github_refresh_minutes":0}`).GithubRefreshMinutes, 0)
	m.expect(400, "PUT", "/settings", `{"scan_roots":[],"github_refresh_minutes":121}`)
}

func TestWorkActions(t *testing.T) {
	m := manage(t, managedOptions{})
	repo := m.repo("api").ID
	base := "/repos/" + repo
	pr := base + "/pull-requests/"
	post := func(code int, path, action, body string) {
		t.Helper()
		m.confirmed(code, "POST", base+path, `{"repo_id":"`+repo+`","action":`+action+"}", body)
	}
	post(201, "/pull-requests/5/comments", `"comment","kind":"pull_request","number":5`, `{"body":"Hi"}`)
	post(400, "/issues/4/comments", `"comment","kind":"issue","number":4`, `{"body":" "}`)
	post(404, "/issues/99/comments", `"comment","kind":"issue","number":99`, `{"body":"x"}`)
	post(204, "/issues/4/state", `"issue_state","number":4,"state":"closed"`, `{"state":"closed"}`)
	m.expect(403, "POST", pr+"5/reviewers", `{"reviewer":"@copilot"}`)
	for _, tc := range []struct {
		name string
		code int
	}{{"octocat", 204}, {"--admin", 400}, {"@copilot please", 400}, {proto.CopilotReviewer, 204}} {
		post(tc.code, "/pull-requests/5/reviewers", `"request_review","number":5,"reviewer":"`+tc.name+`"`, `{"reviewer":"`+tc.name+`"}`)
	}
	five := getOne[proto.PullRequestDetail](m, pr+"5")
	equal(t, slices.Contains(five.ReviewRequests, proto.CopilotReviewer), true)
	equal(t, len(five.ReviewThreads), 2)
	equal(t, five.ReviewThreadsProblem, nil)
	i := slices.IndexFunc(five.Reviews, func(r proto.WorkReview) bool { return r.ID != nil })
	equal(t, i >= 0, true)
	for _, thread := range five.ReviewThreads {
		equal(t, *thread.ReviewID, *five.Reviews[i].ID)
	}
	head := *getOne[proto.PullRequestDetail](m, pr+"6").HeadSHA
	action := func(method, sha string) string {
		return fmt.Sprintf(`"merge","number":6,"method":%q,"head_sha":%q`, method, sha)
	}
	body := func(sha string) string { return fmt.Sprintf(`{"method":"squash","confirm":6,"head_sha":%q}`, sha) }
	const merge = "/pull-requests/6/merge"
	squash := action("squash", head)
	status(t, call(m, "POST", apiRoot+base+merge, body(head)), 403)
	m.expect(403, "POST", base+merge, body(head))
	post(409, merge, squash, body(head))
	post(204, "/pull-requests/6/ready", `"mark_ready","number":6`, "")
	moved := strings.Repeat("f", 40)
	post(403, merge, action("merge", head), body(head))
	post(403, merge, action("squash", moved), body(head))
	post(409, merge, action("squash", moved), body(moved))
	for _, bad := range []string{strings.Replace(body(head), "6", "5", 1), `{"method":"squash","confirm":6}`, `{"method":"squash"}`, strings.Replace(body(head), "squash", "fast_forward", 1)} {
		post(400, merge, squash, bad)
	}
	post(400, merge, action("squash", "HEAD"), body("HEAD"))
	post(204, merge, squash, body(head))
	m.expect(200, "POST", pr+"5/send-ci", "{}")
	m.expect(403, "POST", base+"/runs/9005/rerun", "")
	post(202, "/runs/9005/rerun", `"rerun","run_id":9005`, "")
	post(400, "/runs/abc/rerun", `"rerun","run_id":1`, "")
	m.expect(201, "POST", pr+"5/sessions", `{"preset":"review","permission_mode":"autonomous"}`)
	m.expect(409, "POST", pr+"7/sessions", `{"preset":"fix"}`)
}

func TestProject(t *testing.T) {
	m := manage(t, managedOptions{})
	repo := m.repo("api").ID
	move := func(code int, item, status, confirmed string) {
		t.Helper()
		m.confirmed(code, "POST", "/project/items/"+item+"/status", fmt.Sprintf(`{"action":"project_move","item_id":%q,"status_id":%q}`, item, confirmed), fmt.Sprintf(`{"status_id":%q}`, status))
	}
	equal(t, getOne[proto.ProjectView](m, "/project").Configured, false)
	move(409, "x", "y", "y")
	m.configure(`{"scan_roots":[],"github_project":"acme/1"}`)
	board := getOne[proto.ProjectView](m, "/project").Board
	item, status := board.Items[0].ID, board.Statuses[2].ID
	m.expect(403, "POST", "/project/items/"+item+"/status", fmt.Sprintf(`{"status_id":%q}`, status))
	move(403, item, status, "other")
	move(204, item, status, status)
	move(404, "nope", status, status)
	fields := fmt.Sprintf(`"repo_id":%q,"kind":"issue","number":3}`, repo)
	m.expect(403, "POST", "/project/items", "{"+fields)
	m.confirmed(204, "POST", "/project/items", `{"action":"project_add",`+fields, "{"+fields)
}

func TestImpactReport(t *testing.T) {
	m := manage(t, managedOptions{})
	pr := "/repos/" + m.repo("api").ID + "/pull-requests/"
	id := read[proto.SessionDetail](t, m.expect(201, "POST", pr+"5/impact", "{}"), 201).Session.ID
	m.review(id)
	equal(t, getOne[proto.ImpactReport](m, "/sessions/"+id+"/report").Markdown != nil, true)
	m.expect(404, "POST", pr+"99/impact", "{}")
	m.expect(404, "GET", "/sessions/"+m.create(`{"prompt":"x"}`).ID+"/report", "")
}
