package git

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"calin/internal/proto"
)

const (
	issueFields = "number,title,state,stateReason,labels,author,assignees,createdAt,updatedAt,url,body"

	issueDetailFields = issueFields + ",comments"

	pullRequestItemFields = "number,title,body,url,author,updatedAt,headRefName,isCrossRepository"

	// noSuchNumber is what `gh` says when the number names nothing in the repository.
	noSuchNumber = "Could not resolve to"

	// issuesOff is what `gh issue list` says of a repository whose issues are turned off (seen
	// with gh 2.x).
	issuesOff = "has disabled issues"
)

type IssueQuery struct {
	State proto.IssueState

	// Search is GitHub's search syntax; plain words match the title and the body.
	Search *string

	Label *string

	AssigneeMe bool

	// Limit is how many at most, newest first.
	Limit uint32
}

type PullRequestItem struct {
	Number uint32
	Title  string

	Body   string
	URL    string
	Author *string

	// UpdatedAt is in Unix milliseconds.
	UpdatedAt int64

	// Branch is the head branch, when it is a branch of the repository itself: a fork's branch of
	// the same name is not one of its own.
	Branch *string
}

// ListIssues are the issues of the repository dir is a clone of, with their bodies, newest first.
func (g GitHub) ListIssues(ctx context.Context, dir string, query IssueQuery) ([]proto.IssueDetail, error) {
	state := "--state=open"
	if query.State == proto.IssueStateClosed {
		state = "--state=closed"
	}
	args := []string{"issue", "list", state, limitFlag(query.Limit), "--json=" + issueFields}
	if search := strings.TrimSpace(orZero(query.Search)); search != "" {
		args = append(args, "--search="+search)
	}
	if label := strings.TrimSpace(orZero(query.Label)); label != "" {
		args = append(args, "--label="+label)
	}
	if query.AssigneeMe {
		args = append(args, "--assignee=@me")
	}
	listed, err := askInClone[[]rawIssue](ctx, g, dir, args...)
	if ghSaid(err, issuesOff) {
		return []proto.IssueDetail{}, nil
	}
	if err != nil {
		return nil, err
	}
	issues, err := tryMapped(listed, func(raw rawIssue) (proto.IssueDetail, error) { return raw.detail("issue list") })
	slices.SortStableFunc(issues, func(a, b proto.IssueDetail) int { return cmp.Compare(b.Issue.Number, a.Issue.Number) })
	return issues, err
}

func limitFlag(limit uint32) string { return "--limit=" + decimal(max(limit, 1)) }

func ghSaid(err error, words string) bool {
	failed, is := errors.AsType[*CommandError](err)
	return is && strings.Contains(failed.Stderr, words)
}

// Issue is issue number of the repository dir is a clone of, a [NotFoundError] when there is no
// such issue, or the number is a pull request's.
func (g GitHub) Issue(ctx context.Context, dir string, number uint32) (proto.IssueDetail, error) {
	raw, err := viewItem[rawIssue](ctx, g, dir, "issue", number, issueDetailFields)
	if err != nil {
		return proto.IssueDetail{}, err
	}
	if raw.Number != number || strings.Contains(raw.URL, "/pull/") {
		_, err := raw.detail("issue view")
		return proto.IssueDetail{}, cmp.Or(err, noSuchItem("issue", number))
	}
	return raw.detail("issue view")
}

// ListOpenPullRequests are the open pull requests of the repository dir is a clone of, forks'
// included, newest first.
func (g GitHub) ListOpenPullRequests(ctx context.Context, dir string, limit uint32) ([]PullRequestItem, error) {
	listed, err := askInClone[[]rawPullRequestItem](ctx, g, dir,
		"pr", "list", "--state=open", limitFlag(limit), "--json="+pullRequestItemFields)
	if err != nil {
		return nil, err
	}
	items, err := tryMapped(listed, func(raw rawPullRequestItem) (PullRequestItem, error) { return raw.item("pr list") })
	slices.SortStableFunc(items, func(a, b PullRequestItem) int { return cmp.Compare(b.Number, a.Number) })
	return items, err
}

// PullRequestItem is pull request number, as an automation sees it, a [NotFoundError] when there
// is none.
func (g GitHub) PullRequestItem(ctx context.Context, dir string, number uint32) (PullRequestItem, error) {
	raw, err := viewItem[rawPullRequestItem](ctx, g, dir, "pr", number, pullRequestItemFields)
	if err != nil {
		return PullRequestItem{}, err
	}
	item, err := raw.item("pr view")
	if err == nil && item.Number != number {
		err = noSuchItem("pr", number)
	}
	return item, err
}

func viewItem[T any](ctx context.Context, g GitHub, dir, command string, number uint32, fields string) (T, error) {
	raw, err := askInClone[T](ctx, g, dir, command, "view", decimal(number), "--json="+fields)
	return raw, itemError(err, command, number)
}

func itemError(err error, command string, number uint32) error {
	if ghSaid(err, noSuchNumber) {
		return noSuchItem(command, number)
	}
	return err
}

func noSuchItem(command string, number uint32) error {
	noun := "issue"
	if command == "pr" {
		noun = "pull request"
	}
	return &NotFoundError{fmt.Sprintf("%s #%d", noun, number)}
}

type rawIssue struct {
	Number uint32        `json:"number"`
	Title  string        `json:"title"`
	State  rawIssueState `json:"state"`

	// StateReason is `COMPLETED`, `NOT_PLANNED`, `REOPENED` or empty; an older `gh` may leave it
	// out.
	StateReason *string    `json:"stateReason"`
	Labels      []rawLabel `json:"labels"`

	// Author is null for a deleted account.
	Author *rawAuthor `json:"author"`

	// An older `gh` may leave these two out.
	Assignees *[]rawAuthor `json:"assignees"`
	CreatedAt *string      `json:"createdAt"`

	UpdatedAt string  `json:"updatedAt"`
	URL       string  `json:"url"`
	Body      *string `json:"body"`

	Comments []rawComment `json:"comments" absent:"ok"`
}

type rawIssueState proto.IssueState

func (s *rawIssueState) UnmarshalText(word []byte) error {
	state, known := issueState(string(word))
	if !known {
		return fmt.Errorf("unknown variant `%s`, expected `OPEN` or `CLOSED`", word)
	}
	*s = rawIssueState(state)
	return nil
}

func issueState(word string) (state proto.IssueState, known bool) {
	switch word {
	case "OPEN":
		return proto.IssueStateOpen, true
	case "CLOSED":
		return proto.IssueStateClosed, true
	}
	return "", false
}

func issueStateReason(word *string) *proto.IssueStateReason {
	switch orZero(word) {
	case "COMPLETED":
		return new(proto.IssueStateReasonCompleted)
	case "NOT_PLANNED":
		return new(proto.IssueStateReasonNotPlanned)
	}
	return nil
}

type rawLabel struct {
	Name string `json:"name"`
}

func labelNames(labels []rawLabel) []string {
	return mapped(labels, func(label rawLabel) string { return label.Name })
}

type rawAuthor struct {
	Login string `json:"login"`
}

func (a *rawAuthor) login() *string {
	if a == nil {
		return nil
	}
	return &a.Login
}

func logins(assignees *[]rawAuthor) *[]string {
	if assignees == nil {
		return nil
	}
	return new(mapped(*assignees, func(one rawAuthor) string { return one.Login }))
}

func (raw rawIssue) detail(what string) (proto.IssueDetail, error) {
	createdAt, errCreated := optionalTimestamp(what, raw.CreatedAt)
	updatedAt, errUpdated := timestamp(what, raw.UpdatedAt)
	comments, errComments := workComments(what, raw.Comments)
	if err := cmp.Or(errCreated, errUpdated, errComments); err != nil {
		return proto.IssueDetail{}, err
	}
	return proto.IssueDetail{
		Issue: proto.Issue{
			Number:      raw.Number,
			Title:       raw.Title,
			State:       proto.IssueState(raw.State),
			StateReason: issueStateReason(raw.StateReason),
			Labels:      labelNames(raw.Labels),
			Author:      raw.Author.login(),
			CreatedAt:   createdAt,
			Assignees:   logins(raw.Assignees),
			UpdatedAt:   updatedAt,
			URL:         raw.URL,
		},
		Body:     orZero(raw.Body),
		Comments: comments,
	}, nil
}

type rawPullRequestItem struct {
	Number    uint32     `json:"number"`
	Title     string     `json:"title"`
	Body      *string    `json:"body"`
	URL       string     `json:"url"`
	Author    *rawAuthor `json:"author"`
	UpdatedAt string     `json:"updatedAt"`

	// An older `gh` may leave these two out.
	HeadRefName       *string `json:"headRefName"`
	IsCrossRepository bool    `json:"isCrossRepository" absent:"ok"`
}

func (raw rawPullRequestItem) item(what string) (PullRequestItem, error) {
	updatedAt, err := timestamp(what, raw.UpdatedAt)
	return PullRequestItem{
		Number:    raw.Number,
		Title:     raw.Title,
		Body:      orZero(raw.Body),
		URL:       raw.URL,
		Author:    raw.Author.login(),
		UpdatedAt: updatedAt,
		Branch:    ownBranch(raw.HeadRefName, raw.IsCrossRepository),
	}, err
}

func ownBranch(head *string, fromFork bool) *string {
	if fromFork {
		return nil
	}
	return filled(head)
}
