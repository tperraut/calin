package manager

import (
	"context"
	"fmt"
	"slices"

	"calin/internal/git"
	"calin/internal/proto"
)

func sampleHead(n uint32) string { return fmt.Sprintf("%040x", 0xca110000+uint64(n)) }
func (s samplePull) summary(repo proto.Repo) proto.WorkPullRequest {
	label := "enhancement"
	if s.number%2 == 0 {
		label = "bug"
	}
	at := sampleTime + int64(s.number)*dayMS
	p := proto.WorkPullRequest{RepoID: repo.ID, Number: s.number, Title: s.title, State: s.state, Author: new(sampleAuthor),
		CreatedAt: new(at - dayMS), UpdatedAt: at, Assignees: &[]string{sampleAuthor}, Labels: &[]string{label}, URL: fmt.Sprintf("%s%s/pull/%d", sampleRoot, repo.Name, s.number), Branch: &s.branch, Base: new("main"), HeadSHA: new(sampleHead(s.number)), Checks: s.checks, Review: s.review, Repository: new(sampleRepository(repo)), Additions: &s.file.Additions, Deletions: &s.file.Deletions}
	if issues := git.IssueReferences(*p.Repository, s.number, nil, s.title, s.body); len(issues) > 0 {
		p.Issues = &issues
	}
	return p
}

func (m *Manager) samplePulls(ctx context.Context, repo proto.Repo) ([]proto.WorkPullRequest, error) {
	recorded, err := m.store.RecordedPullRequests(ctx, repo.ID)
	if err != nil {
		return nil, err
	}
	var pulls []proto.WorkPullRequest
	for _, one := range recorded {
		p := one.PullRequest
		pulls = append(pulls, proto.WorkPullRequest{RepoID: repo.ID, Number: p.Number, Title: p.Title, State: p.State, UpdatedAt: p.UpdatedAt, URL: p.URL, Branch: one.Branch, Base: new("main"), Checks: p.Checks, Review: p.Review, Repository: new(sampleRepository(repo)), Additions: new(12 + p.Number*37%300), Deletions: new(3 + p.Number*11%60)})
	}
	for _, s := range samplePulls {
		if !slices.ContainsFunc(pulls, func(p proto.WorkPullRequest) bool { return p.Number == s.number }) {
			pulls = append(pulls, s.summary(repo))
		}
	}
	m.overlay.onPulls(pulls)
	return pulls, nil
}

func (m *Manager) sampleDetail(ctx context.Context, repo proto.Repo, n uint32) (proto.PullRequestDetail, error) {
	pulls, err := m.samplePulls(ctx, repo)
	if err != nil {
		return proto.PullRequestDetail{}, err
	}
	for _, p := range pulls {
		if p.Number != n {
			continue
		}
		detail := proto.PullRequestDetail{PullRequest: p, HeadSHA: new(sampleHead(n)), Additions: *p.Additions, Deletions: *p.Deletions, AllowedMergeMethods: []proto.MergeMethod{proto.MergeMethodMerge, proto.MergeMethodSquash, proto.MergeMethodRebase}}
		if p.Author == nil {
			detail.Body = "(Opened by a Calin session in dry run: nothing was pushed.)"
			return detail, nil
		}
		for _, s := range samplePulls {
			if s.number != n {
				continue
			}
			detail.Body = s.body + "\n\n(A made-up pull request: Calin runs in dry run.)"
			detail.Files = []proto.ChangedPath{s.file}
			detail.Comments = []proto.WorkComment{{Author: new(sampleAuthor), Body: "Ready for a look when **CI** is green.", CreatedAt: p.UpdatedAt}}
			if s.state.IsOpen() {
				detail.ReviewRequests = []string{"sample-reviewer"}
			}
			if s.review == proto.ReviewStateApproved {
				detail.Reviews = []proto.WorkReview{{Author: new("sample-reviewer"), State: proto.WorkReviewStateApproved, Body: "Looks good.", SubmittedAt: &p.UpdatedAt}}
			}
			if n == 5 {
				sampleFeedback(&detail, p.UpdatedAt)
			}
			url := sampleRunURL(repo, 9000+uint64(n))
			detail.Checks = []proto.CiCheck{{Name: "ci / test", Workflow: new("CI"), State: s.run, URL: &url}, {Name: "ci / lint", Workflow: new("CI"), State: proto.RunStateSuccess, URL: &url}}
			return detail, nil
		}
	}
	return proto.PullRequestDetail{}, missing("%s has no pull request #%d", repo.Name, n)
}

func sampleFeedback(d *proto.PullRequestDetail, at int64) {
	const author = "copilot-pull-request-reviewer"
	const id = "PRR_sample_copilot"
	comment := func(body string) proto.WorkComment {
		return proto.WorkComment{Author: new(author), Body: body, CreatedAt: at}
	}
	d.Reviews = []proto.WorkReview{{Author: new(author), State: proto.WorkReviewStateCommented, Body: "## Pull request overview\n\nBumps the dependencies. **Two** things to look at:\n\n- a pinned version that `cargo update` moved\n- a lockfile entry with no user", SubmittedAt: &at, ID: new(id)}}
	d.ReviewThreads = []proto.ReviewThread{
		{Path: "crates/calin-server/src/some/very/long/path/to/a/handler/that/keeps/going.rs", Line: new(uint32(42)), ReviewID: new(id), Comments: []proto.WorkComment{comment("This `unwrap` can panic when the request has no body:\n\n```rust\nlet body = request.body().unwrap();\n```"), comment("Return a 400 instead.")}},
		{Path: "Cargo.toml", Line: new(uint32(7)), ReviewID: new(id), Resolved: true, Comments: []proto.WorkComment{comment("The version is pinned: is that on purpose?")}},
	}
}

func sampleRunURL(repo proto.Repo, id uint64) string {
	return fmt.Sprintf("%s%s/actions/runs/%d", sampleRoot, repo.Name, id)
}

func (m *Manager) sampleRuns(repo proto.Repo, pulls []proto.WorkPullRequest) []proto.CiRun {
	var runs []proto.CiRun
	add := func(n uint32, title, branch, event string, state proto.RunState) {
		id := 9000 + uint64(n)
		runs = append(runs, proto.CiRun{RepoID: repo.ID, ID: id, Workflow: "CI", Title: title, Branch: &branch, SHA: fmt.Sprintf("%07x", id), Event: event, State: state, URL: sampleRunURL(repo, id), UpdatedAt: sampleTime + int64(n)*dayMS})
	}
	for _, s := range samplePulls {
		if slices.ContainsFunc(pulls, func(p proto.WorkPullRequest) bool { return orEmpty(p.Branch) == s.branch }) {
			add(s.number, s.title, s.branch, "pull_request", s.run)
		}
	}
	add(0, "Sample run on main", "main", "push", proto.RunStateSuccess)
	m.overlay.onRuns(runs)
	return runs
}

const sampleDiff = `diff --git a/src/greeting.rs b/src/greeting.rs
index 3f2a9c1..8b7d4e0 100644
--- a/src/greeting.rs
+++ b/src/greeting.rs
@@ -1,7 +1,8 @@
 /// Says hello.
-pub fn greet(name: &str) -> String {
-    format!("Hello, {name}")
+pub fn greet(name: &str, shout: bool) -> String {
+    let text = format!("Hello, {name}! Welcome to the sample repository, where every pull request is made up and nothing is ever sent to GitHub.");
+    if shout { text.to_uppercase() } else { text }
 }

 #[cfg(test)]
 mod tests {
diff --git a/docs/notes.md b/docs/notes.md
new file mode 100644
index 0000000..5d1e7a2
--- /dev/null
+++ b/docs/notes.md
@@ -0,0 +1,3 @@
+# Notes
+
+The greeting can shout now.
diff --git a/src/legacy.rs b/src/legacy.rs
deleted file mode 100644
index 9c0b1f4..0000000
--- a/src/legacy.rs
+++ /dev/null
@@ -1,2 +0,0 @@
-// Replaced by greeting.rs.
-pub fn old() {}
`
