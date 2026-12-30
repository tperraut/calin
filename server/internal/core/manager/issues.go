package manager

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"calin/internal/core"
	"calin/internal/core/briefing"
	"calin/internal/git"
	"calin/internal/proto"
)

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

const (
	maxIssues     = 50
	maxOpenItems  = 1000
	triggerWindow = 100
)

func (m *Manager) Issue(ctx context.Context, repoID string, number uint32) (*proto.IssueDetail, error) {
	return m.issue(ctx, repoID, number)
}

func (m *Manager) issue(ctx context.Context, repoID string, number uint32) (*proto.IssueDetail, error) {
	repo, err := m.issueRepo(repoID)
	if err != nil {
		return nil, err
	}
	if m.registry.DryRun() {
		for _, item := range m.sampleIssues(*repo) {
			if item.Issue.Number == number {
				return &item, nil
			}
		}
		return nil, missing("%s has no issue #%d", repo.Name, number)
	}
	if err := m.checkGitHub(ctx, repo); err != nil {
		return nil, err
	}
	item, err := m.github.Issue(ctx, repo.Path, number)
	if err != nil {
		return nil, named(fromGitHub(err), repo)
	}
	return &item, nil
}

func (m *Manager) ListIssues(ctx context.Context, repoID string, state proto.IssueState, q *string) ([]proto.Issue, error) {
	if q != nil && isBlank(*q) {
		q = nil
	}
	items, err := m.findIssues(ctx, repoID, git.IssueQuery{State: state, Search: q, Limit: maxIssues})
	if err != nil {
		return nil, err
	}
	issues := make([]proto.Issue, len(items))
	for i, item := range items {
		issues[i] = item.Issue
	}
	return issues, nil
}

func (m *Manager) openIssues(ctx context.Context, repoID string, label *string) ([]proto.IssueDetail, error) {
	return m.findIssues(ctx, repoID, git.IssueQuery{State: proto.IssueStateOpen, Label: label, Limit: triggerWindow})
}

func (m *Manager) findIssues(ctx context.Context, repoID string, query git.IssueQuery) ([]proto.IssueDetail, error) {
	repo, err := m.issueRepo(repoID)
	if err != nil {
		return nil, err
	}
	if m.registry.DryRun() {
		return filteredSamples(m.sampleIssues(*repo), query), nil
	}
	if err := m.checkGitHub(ctx, repo); err != nil {
		return nil, err
	}
	found, err := m.github.ListIssues(ctx, repo.Path, query)
	return found, named(fromGitHub(err), repo)
}

func (m *Manager) openPullRequests(ctx context.Context, repoID string) ([]git.PullRequestItem, error) {
	repo, err := m.issueRepo(repoID)
	if err != nil {
		return nil, err
	}

	var items []git.PullRequestItem
	if m.registry.DryRun() {
		items = samplePullRequests(repo.Name)
	} else {
		if err := m.checkGitHub(ctx, repo); err != nil {
			return nil, err
		}
		items, err = m.github.ListOpenPullRequests(ctx, repo.Path, triggerWindow)
		if err != nil {
			return nil, fromGitHub(err)
		}
	}
	for _, p := range items {
		if p.Branch != nil {
			m.linkSeen(ctx, seenPullRequest{repo.ID, p.Number, p.URL, p.Title, *p.Branch})
		}
	}
	return items, nil
}

func (m *Manager) pullRequestItem(ctx context.Context, repoID string, number uint32) (*git.PullRequestItem, error) {
	repo, err := m.issueRepo(repoID)
	if err != nil {
		return nil, err
	}
	if m.registry.DryRun() {
		for _, item := range samplePullRequests(repo.Name) {
			if item.Number == number {
				return &item, nil
			}
		}
		return nil, missing("%s has no pull request #%d", repo.Name, number)
	}
	if err := m.checkGitHub(ctx, repo); err != nil {
		return nil, err
	}
	item, err := m.github.PullRequestItem(ctx, repo.Path, number)
	if err != nil {
		return nil, named(fromGitHub(err), repo)
	}
	return &item, nil
}

func (m *Manager) issueRepo(id string) (*proto.Repo, error) {
	repo := m.repos.Get(id)
	if repo == nil {
		name := core.LowerASCII(id)
		for _, candidate := range m.repos.List() {
			if (name != "" && repoSlug(candidate) == name) || (m.registry.DryRun() && core.LowerASCII(sampleRepository(candidate)) == name) {
				repo = &candidate
				if candidate.Available {
					break
				}
			}
		}
	}
	if repo == nil {
		return nil, missing("unknown repo %s", id)
	}
	if !repo.Available || repo.Path == "" {
		return nil, conflict("%s has no clone on this machine to ask GitHub about", repo.Name)
	}
	return repo, nil
}

func repoSlug(repo proto.Repo) string {
	url := repo.RemoteURL
	if url == nil {
		url = repo.URL
	}
	path := strings.TrimRight(strings.TrimSpace(orEmpty(url)), "/")
	for strings.HasSuffix(path, ".git") {
		path = strings.TrimSuffix(path, ".git")
	}
	last := strings.LastIndexAny(path, ":/")
	if last < 0 {
		return ""
	}
	owner := path[:last]
	return core.LowerASCII(owner[strings.LastIndexAny(owner, ":/")+1:] + "/" + path[last+1:])
}

func (m *Manager) checkGitHub(ctx context.Context, repo *proto.Repo) error {
	if reason := m.githubProblem(ctx, true); reason != "" {
		return conflict("GitHub cannot be asked about %s: %s", repo.Name, reason)
	}
	return nil
}

func fromGitHub(err error) error {
	switch e := err.(type) {
	case nil:
		return nil
	case *git.NotFoundError:
		if strings.HasPrefix(e.What, "issue #") || strings.HasPrefix(e.What, "pull request #") {
			return missing("there is no %s", e.What)
		}
	case *git.ConflictError:
		return conflict("%s", e.Why)
	case *git.IOError:
		return core.Errorf(core.Git, "this machine could not start a process: %s", e)
	}
	return conflict("GitHub could not be asked: %s", err)
}

func named(err error, repo *proto.Repo) error {
	if core.IsKind(err, core.Missing) {
		return missing("%s on %s", err, repo.Name)
	}
	if core.IsKind(err, core.Conflict) {
		return conflict("%s: %s", repo.Name, err)
	}
	return err
}
