package manager

import (
	"fmt"
	"slices"
	"strings"

	"calin/internal/git"
	"calin/internal/proto"
)

const (
	sampleRoot             = "https://example.invalid/"
	sampleAuthor           = "sample-user"
	sampleTime       int64 = 1_768_467_600_000
	dayMS                  = 24 * 60 * 60 * 1000
	sampleAttachment       = `<?xml version="1.0"?>
<svg xmlns="http://www.w3.org/2000/svg" width="240" height="80">
<style>text { fill: white; font: 16px sans-serif }</style>
<rect width="240" height="80" fill="#304860"/>
<text x="20" y="46">Sample attachment</text></svg>`
)

func sampleRepository(repo proto.Repo) string { return "sample-org/" + repo.Name }

func (m *Manager) sampleIssues(repo proto.Repo) []proto.IssueDetail {
	issue := func(n uint32, title string, closed *proto.IssueStateReason, labels []string, body string) proto.IssueDetail {
		state := proto.IssueStateOpen
		if closed != nil {
			state = proto.IssueStateClosed
		}
		assignees := []string{}
		if n%2 == 0 {
			assignees = append(assignees, sampleAuthor)
		}
		updated := sampleTime + int64(n)*dayMS
		detail := proto.IssueDetail{
			Issue:    proto.Issue{Number: n, Title: "Sample issue: " + title, State: state, StateReason: closed, Labels: labels, Author: new(sampleAuthor), CreatedAt: new(updated - dayMS), Assignees: &assignees, UpdatedAt: updated, URL: fmt.Sprintf("%s%s/issues/%d", sampleRoot, repo.Name, n)},
			Body:     body + "\n\n(A made-up issue: Calin runs in dry run.)",
			Comments: []proto.WorkComment{{Author: new(sampleAuthor), Body: "I can see this too.", CreatedAt: updated}},
		}
		m.overlay.onIssue(repo.ID, &detail)
		return detail
	}
	return []proto.IssueDetail{
		issue(5, "support Internet Explorer 11", new(proto.IssueStateReasonNotPlanned), []string{"enhancement"}, "Make the app work in Internet Explorer 11."),
		issue(4, "the login button does nothing on small screens", nil, []string{"bug", "agent"}, "Tapping **Log in** at 360 px wide does nothing."),
		issue(3, "add a dark theme", nil, []string{"enhancement"}, "Follow the system setting."),
		issue(2, "document the release steps", nil, []string{"docs", "agent"}, "Write down how a release is cut."),
		issue(1, "fix the typo in the README", new(proto.IssueStateReasonCompleted), []string{"docs"}, `"teh" should read "the".`),
	}
}

func filteredSamples(samples []proto.IssueDetail, q git.IssueQuery) []proto.IssueDetail {
	words := strings.Fields(strings.ToLower(orEmpty(q.Search)))
	var found []proto.IssueDetail
	for _, detail := range samples {
		if len(found) == int(q.Limit) {
			break
		}
		issue := detail.Issue
		if issue.State != q.State || q.Label != nil && !slices.Contains(issue.Labels, *q.Label) {
			continue
		}
		if q.AssigneeMe && (issue.Assignees == nil || !slices.Contains(*issue.Assignees, sampleAuthor)) {
			continue
		}
		text := strings.ToLower(issue.Title + "\n" + detail.Body)
		if !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) }) {
			found = append(found, detail)
		}
	}
	return found
}

type samplePull struct {
	number uint32
	title  string
	state  proto.PullRequestState
	branch string
	body   string
	file   proto.ChangedPath
	review proto.ReviewState
	checks proto.CheckState
	run    proto.RunState
}

var samplePulls = []samplePull{
	{5, "Sample pull request: bump the dependencies", proto.PullRequestStateOpen, "sample/bump-dependencies",
		"## Why\n\nBumps every dependency to its newest version.\n\n" +
			"## What\n\n- [x] `Cargo.lock` regenerated\n- [x] The **breaking** change of `serde_yaml` handled\n" +
			"- [ ] Release notes\n\n| Crate | From | To |\n| --- | --- | --- |\n| tokio | 1.40 | 1.42 |\n" +
			"| axum | 0.7 | 0.8 |\n\n```sh\ncargo update && cargo test\n```\n\n" +
			"> Out of scope: the web dependencies.", proto.ChangedPath{Path: "Cargo.lock", Additions: 214, Deletions: 187}, proto.ReviewStateNone, proto.CheckStateFailing, proto.RunStateFailure},
	{6, "Sample pull request: add a dark theme", proto.PullRequestStateDraft, "sample/dark-theme", "Follows the system setting.\n\nCloses #3", proto.ChangedPath{Path: "src/theme.css", Additions: 342, Deletions: 25}, proto.ReviewStateNone, proto.CheckStatePending, proto.RunStateInProgress},
	{7, "Sample pull request: fix the README typo", proto.PullRequestStateMerged, "sample/readme-typo", "\"teh\" should read \"the\".\n\nCloses #1", proto.ChangedPath{Path: "README.md", Additions: 1, Deletions: 1}, proto.ReviewStateApproved, proto.CheckStatePassing, proto.RunStateSuccess},
	{8, "Sample pull request: greet by name", proto.PullRequestStateDraft, "sample/greet-by-name", "Says hello to the user by name.", proto.ChangedPath{Path: "src/greeting.rs", Additions: 12, Deletions: 3}, proto.ReviewStateNone, proto.CheckStatePassing, proto.RunStateSuccess},
}

func samplePullRequests(repo string) []git.PullRequestItem {
	var items []git.PullRequestItem
	for _, p := range samplePulls {
		if p.state.IsOpen() {
			items = append(items, git.PullRequestItem{Number: p.number, Title: p.title, Body: p.body + "\n\n(A made-up pull request: Calin runs in dry run.)", URL: fmt.Sprintf("%s%s/pull/%d", sampleRoot, repo, p.number), Author: new(sampleAuthor), UpdatedAt: sampleTime + int64(p.number)*dayMS, Branch: &p.branch})
		}
	}
	return items
}

func sampleFields(number uint32) git.ProjectFields {
	at := number % 3
	if at == 0 {
		return git.ProjectFields{}
	}
	return git.ProjectFields{
		Sprint:   &proto.IssueSprint{Title: fmt.Sprintf("Sprint %d", 24+at), StartDate: []string{"2026-12-07", "2026-12-21"}[at-1]},
		Priority: &proto.IssueChoice{Name: []string{"High", "Low"}[at-1], Rank: new(at - 1), Color: new([]proto.ChoiceColor{proto.ChoiceColorRed, proto.ChoiceColorGreen}[at-1])},
		Status:   &proto.IssueChoice{Name: []string{"In progress", "In review"}[at-1], Rank: &at, Color: new([]proto.ChoiceColor{proto.ChoiceColorYellow, proto.ChoiceColorPurple}[at-1])},
	}
}
