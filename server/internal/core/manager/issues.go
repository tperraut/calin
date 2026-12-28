package manager

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"calin/internal/core"
	"calin/internal/core/briefing"
	"calin/internal/proto"
)

// issue is one issue of a repo with its text and comments.
func (m *Manager) issue(_ context.Context, _ string, _ uint32) (*proto.IssueDetail, error) {
	return nil, notPorted("starting from an issue")
}

// issuesAsked are the issues a request names, in order: `issue` first, then `issues`, each once.
func issuesAsked(request *proto.CreateSessionRequest) ([]proto.FromIssue, error) {
	var asked []proto.FromIssue
	if request.Issue != nil {
		asked = append(asked, *request.Issue)
	}
	for _, one := range request.Issues {
		if !slices.Contains(asked, one) {
			asked = append(asked, one)
		}
	}
	if len(asked) > proto.MaxFromIssues {
		return nil, invalid("a session starts from at most %d issues, not %d", proto.MaxFromIssues, len(asked))
	}
	return asked, nil
}

// startFromIssues fetches the issues a request names, puts their repos first (the first issue's
// ahead of the others) unless the request lists them, and gives a blank prompt something to show.
// It returns the issues in order and their text for the agent.
func (m *Manager) startFromIssues(ctx context.Context, from []proto.FromIssue, request *proto.CreateSessionRequest) ([]proto.IssueRef, *string, error) {
	if len(from) == 0 {
		return nil, nil, nil
	}
	details := make([]proto.IssueDetail, len(from))
	issues := make([]proto.IssueRef, len(from))
	for i, one := range from {
		detail, err := m.issue(ctx, one.RepoID, one.Number)
		if core.IsKind(err, core.Missing) {
			// The request names something that is not there: its fault, not the state's.
			return nil, nil, invalid("%s", err.Error())
		}
		if err != nil {
			return nil, nil, err
		}
		details[i] = *detail
		issues[i] = proto.IssueRef{RepoID: one.RepoID, Number: detail.Issue.Number, Title: detail.Issue.Title, URL: detail.Issue.URL}
	}
	request.Repos = withFirst(request.Repos, from)
	if isBlank(request.Prompt) {
		request.Prompt = workOn(issues)
	}
	return issues, new(briefing.IssuesContext(details)), nil
}

// withFirst adds the issues' repos first, in order, unless the list has one already: then it stays
// where it is.
func withFirst(repos []proto.AttachRepoRequest, from []proto.FromIssue) []proto.AttachRepoRequest {
	at := 0
	for _, one := range from {
		if slices.ContainsFunc(repos, func(repo proto.AttachRepoRequest) bool { return repo.RepoID == one.RepoID }) {
			continue
		}
		repos = slices.Insert(repos, at, proto.AttachRepoRequest{RepoID: one.RepoID})
		at++
	}
	return repos
}

// workOn is the prompt of a session that was given issues and no words.
func workOn(issues []proto.IssueRef) string {
	names := make([]string, len(issues))
	for i, issue := range issues {
		names[i] = fmt.Sprintf("#%d: %s", issue.Number, issue.Title)
	}
	if len(names) == 1 {
		return "Work on issue " + names[0]
	}
	return "Work on issues " + strings.Join(names, ", ")
}

// linkStartedFrom records the issues beyond the first, which the session itself holds, as
// `started_from` links that nobody can remove (GitHub work spec, section 1).
func (m *Manager) linkStartedFrom(ctx context.Context, sessionID string, issues []proto.IssueRef) error {
	for i, issue := range issues {
		if i == 0 {
			continue
		}
		link := proto.WorkLink{
			SessionID: sessionID,
			RepoID:    issue.RepoID,
			Kind:      proto.WorkKindIssue,
			Number:    issue.Number,
			URL:       issue.URL,
			Title:     issue.Title,
			Origin:    proto.LinkOriginStartedFrom,
			LinkedAt:  nowMS(),
		}
		if _, err := m.store.Append(ctx, sessionID, byCalin(&proto.EventWorkLinked{Link: link}, nil)); err != nil {
			return err
		}
	}
	return nil
}
