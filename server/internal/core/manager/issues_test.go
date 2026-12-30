package manager

import (
	"slices"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

func dryFixture(t *testing.T) *fixture { return start(t, t.TempDir(), options{dryRun: true}) }

func TestStartFromSampleIssue(t *testing.T) {
	f := dryFixture(t)
	api, web := f.register(t.TempDir(), "api"), f.register(t.TempDir(), "web")
	r := request("Make it work on phones", "")
	r.Repos = []proto.AttachRepoRequest{attach(web), attachIn(api, proto.RepoModeRead)}
	r.Issue = &proto.FromIssue{RepoID: api.ID, Number: 4}
	id := f.create(r).Session.ID
	events := f.until(id, 0, proto.SessionStatusReview)
	equal(t, slices.Contains(labels(events), "user_message:"+r.Prompt), true)
	d := f.get(id)
	equal(t, len(d.Repos), 2)
	for i, a := range d.Repos {
		equal(t, a.Name, []string{"web", "api"}[i])
		equal(t, a.Primary, i == 0)
		equal(t, a.Mode, []proto.RepoMode{proto.RepoModeWrite, proto.RepoModeRead}[i])
	}
	want := &proto.IssueRef{RepoID: api.ID, Number: 4, Title: "Sample issue: the login button does nothing on small screens", URL: "https://example.invalid/api/issues/4"}
	equal(t, d.Session.Issue, want)
	f.shutdown()
	rebuilt, err := reindexed(t, f.dir).Session(f.ctx, id)
	check(t, err)
	equal(t, rebuilt.Session.Issue, want)
}

func TestUnknownIssueOrRepo(t *testing.T) {
	f := dryFixture(t)
	api := f.register(t.TempDir(), "api")
	for _, issue := range []proto.FromIssue{{RepoID: api.ID, Number: 99}, {RepoID: "nope", Number: 1}} {
		r := request("Fix it", "")
		r.Issue = &issue
		_, err := f.m.CreateSession(f.ctx, r)
		refused(t, err, core.Invalid, "")
	}
	all, err := f.m.List(f.ctx)
	check(t, err)
	equal(t, len(all), 0)
}

func TestSampleIssues(t *testing.T) {
	f := dryFixture(t)
	api := f.register(t.TempDir(), "api")
	for _, tc := range []struct {
		state   proto.IssueState
		search  *string
		numbers []uint32
	}{
		{proto.IssueStateOpen, nil, []uint32{4, 3, 2}},
		{proto.IssueStateClosed, nil, []uint32{5, 1}},
		{proto.IssueStateOpen, new("DARK theme"), []uint32{3}},
		{proto.IssueStateOpen, new("nothing like it"), nil},
		{proto.IssueStateOpen, new("  "), []uint32{4, 3, 2}},
	} {
		list, err := f.m.ListIssues(f.ctx, api.ID, tc.state, tc.search)
		check(t, err)
		var got []uint32
		for _, issue := range list {
			got = append(got, issue.Number)
			startsWith(t, issue.Title, "Sample issue: ")
			startsWith(t, issue.URL, "https://example.invalid/api/issues/")
			detail, err := f.m.Issue(f.ctx, api.ID, issue.Number)
			check(t, err)
			equal(t, detail.Issue, issue)
			equal(t, strings.Contains(detail.Body, "dry run"), true)
		}
		equal(t, got, tc.numbers)
	}
	items, err := f.m.openIssues(f.ctx, api.ID, new("agent"))
	check(t, err)
	equal(t, len(items), 2)
	equal(t, []uint32{items[0].Issue.Number, items[1].Issue.Number}, []uint32{4, 2})
	_, err = f.m.Issue(f.ctx, api.ID, 99)
	refused(t, err, core.Missing, "api has no issue #99")
	_, err = f.m.Issue(f.ctx, "nope", 1)
	refused(t, err, core.Missing, "unknown repo nope")
	_, err = f.m.ListIssues(f.ctx, "nope", proto.IssueStateOpen, nil)
	refused(t, err, core.Missing, "unknown repo nope")
	prs, err := f.m.openPullRequests(f.ctx, api.ID)
	check(t, err)
	equal(t, len(prs), 3)
	item, err := f.m.pullRequestItem(f.ctx, api.ID, 6)
	check(t, err)
	equal(t, *item, prs[1])
}

func TestGitHubErrors(t *testing.T) {
	refused(t, fromGitHub(&git.NotFoundError{What: "issue #9"}), core.Missing, "there is no issue #9")
	refused(t, fromGitHub(&git.NotFoundError{What: "/x"}), core.Conflict, "GitHub could not be asked: not found: /x")
	refused(t, fromGitHub(&git.CommandError{Command: "gh issue list", Stderr: "HTTP 502"}), core.Conflict, "GitHub could not be asked: `gh issue list` failed: HTTP 502")
}

func TestRepoSlug(t *testing.T) {
	for _, url := range []string{"git@github.com:Terapoint/cocon.git", "https://github.com/terapoint/cocon", "https://github.com/terapoint/cocon.git/"} {
		equal(t, repoSlug(proto.Repo{RemoteURL: &url}), "terapoint/cocon")
	}
}
