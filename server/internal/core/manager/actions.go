package manager

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"calin/internal/git"
	"calin/internal/proto"
	"calin/internal/text"
)

var (
	confirmedCommitID = regexp.MustCompile("^[0-9a-f]{40}([0-9a-f]{24})?$")
	reviewerName      = regexp.MustCompile("^[a-zA-Z0-9]([a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?(/[a-zA-Z0-9_.-]{1,100})?$")
)

func isReviewer(s string) bool { return reviewerName.MatchString(s) }
func (m *Manager) itemURL(ctx context.Context, item proto.WorkRef) (string, error) {
	switch item.Kind {
	case proto.WorkKindIssue:
		detail, err := m.issue(ctx, item.RepoID, item.Number)
		if err != nil {
			return "", err
		}
		return detail.Issue.URL, nil
	case proto.WorkKindPullRequest:
		detail, err := m.PullRequestDetail(ctx, item.RepoID, item.Number)
		return detail.PullRequest.URL, err
	}
	return "", invalid("unknown kind of work")
}

func (m *Manager) onGitHub(ctx context.Context, repo *proto.Repo, act func(context.Context, string) error) error {
	if err := m.checkGitHub(ctx, repo); err != nil {
		return err
	}
	return named(fromGitHub(act(context.WithoutCancel(ctx), repo.Path)), repo)
}

func (m *Manager) Comment(ctx context.Context, id string, kind proto.WorkKind, n uint32, body string) (proto.WorkComment, error) {
	body = strings.TrimSpace(body)
	if body == "" || utf8.RuneCountInString(body) > proto.MaxCommentChars {
		return proto.WorkComment{}, invalid("a comment has 1 to %d characters", proto.MaxCommentChars)
	}
	repo, err := m.issueRepo(id)
	if err != nil {
		return proto.WorkComment{}, err
	}
	item := proto.WorkRef{RepoID: repo.ID, Kind: kind, Number: n}
	comment := proto.WorkComment{Body: body, CreatedAt: nowMS()}
	if _, err := m.itemURL(ctx, item); err != nil {
		return proto.WorkComment{}, err
	}
	if m.registry.DryRun() {
		comment.Author = new("you")
		m.overlay.change(item, func(c *sampleChange) { c.comments = append(c.comments, comment) })
		return comment, nil
	}
	err = m.onGitHub(ctx, repo, func(ctx context.Context, dir string) error {
		return m.github.Comment(ctx, dir, kind == proto.WorkKindPullRequest, n, body)
	})
	return comment, err
}

func (m *Manager) MarkReady(ctx context.Context, id string, n uint32) error {
	repo, err := m.issueRepo(id)
	if err != nil {
		return err
	}
	detail, err := m.PullRequestDetail(ctx, repo.ID, n)
	if err != nil {
		return err
	}
	if detail.PullRequest.State != proto.PullRequestStateDraft {
		return conflict("pull request #%d is not a draft", n)
	}
	if m.registry.DryRun() {
		m.overlay.change(proto.WorkRef{RepoID: repo.ID, Kind: proto.WorkKindPullRequest, Number: n}, func(c *sampleChange) { c.state = proto.PullRequestStateOpen })
	} else if err := m.onGitHub(ctx, repo, func(ctx context.Context, dir string) error { return m.github.MarkReady(ctx, dir, n) }); err != nil {
		return err
	}
	m.watchRepo(context.WithoutCancel(ctx), repo.ID, git.AllPullRequests, &n)
	return nil
}

func (m *Manager) RequestReview(ctx context.Context, id string, n uint32, reviewer string) error {
	reviewer = strings.TrimSpace(reviewer)
	if reviewer != "@copilot" {
		reviewer = strings.TrimLeft(reviewer, "@")
		if !isReviewer(reviewer) {
			return invalid("%s is not a GitHub login or org/team", text.Quote(reviewer))
		}
	}
	repo, err := m.issueRepo(id)
	if err != nil {
		return err
	}
	item := proto.WorkRef{RepoID: repo.ID, Kind: proto.WorkKindPullRequest, Number: n}
	if _, err := m.itemURL(ctx, item); err != nil {
		return err
	}
	if m.registry.DryRun() {
		m.overlay.change(item, func(c *sampleChange) { c.reviewers = append(c.reviewers, reviewer) })
		return nil
	}
	return m.onGitHub(ctx, repo, func(ctx context.Context, dir string) error { return m.github.RequestReview(ctx, dir, n, reviewer) })
}

func (m *Manager) SetIssueState(ctx context.Context, id string, n uint32, state proto.IssueState) error {
	repo, err := m.issueRepo(id)
	if err != nil {
		return err
	}
	item := proto.WorkRef{RepoID: repo.ID, Kind: proto.WorkKindIssue, Number: n}
	if _, err := m.itemURL(ctx, item); err != nil {
		return err
	}
	if m.registry.DryRun() {
		m.overlay.change(item, func(c *sampleChange) { c.issue = state })
		return nil
	}
	return m.onGitHub(ctx, repo, func(ctx context.Context, dir string) error { return m.github.SetIssueState(ctx, dir, n, state) })
}

func (m *Manager) RerunFailed(ctx context.Context, id string, run uint64) error {
	repo, err := m.issueRepo(id)
	if err != nil {
		return err
	}
	if m.registry.DryRun() {
		m.overlay.rerun(repo.ID, run)
		return nil
	}
	return m.onGitHub(ctx, repo, func(ctx context.Context, dir string) error { return m.github.RerunFailed(ctx, dir, run) })
}

func (m *Manager) Merge(ctx context.Context, id string, n uint32, request proto.MergeRequest) error {
	if request.Confirm != n {
		return invalid("the confirmation names pull request #%d, not #%d", request.Confirm, n)
	}
	sha := orEmpty(request.HeadSHA)
	if !confirmedCommitID.MatchString(sha) {
		return invalid("the confirmation names no head commit, or not a commit id")
	}
	repo, err := m.issueRepo(id)
	if err != nil {
		return err
	}
	detail, err := m.PullRequestDetail(ctx, repo.ID, n)
	if err != nil {
		return err
	}
	p := detail.PullRequest
	if p.State != proto.PullRequestStateOpen {
		return conflict("pull request #%d can only be merged while it is open and not a draft", n)
	}
	if orEmpty(detail.HeadSHA) != sha {
		return conflict("pull request #%d changed since the dialog opened: look at it again", n)
	}
	if m.registry.DryRun() {
		var head *string
		if p.Branch != nil {
			if state, err := git.StateOfBranch(ctx, repo.Path, "origin", *p.Branch, nil, nil); err == nil {
				head = state.LocalTip
			}
		}
		m.overlay.change(proto.WorkRef{RepoID: repo.ID, Kind: proto.WorkKindPullRequest, Number: n}, func(c *sampleChange) { c.state, c.head, c.mergedAt = proto.PullRequestStateMerged, head, new(nowMS()) })
		m.store.WorkChanged(repo.ID)
	} else if err := m.onGitHub(ctx, repo, func(ctx context.Context, dir string) error { return m.github.Merge(ctx, dir, n, request.Method, sha) }); err != nil {
		return err
	}
	m.watchRepo(context.WithoutCancel(ctx), repo.ID, git.AllPullRequests, &n)
	return nil
}
