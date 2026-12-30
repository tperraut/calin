package manager

import (
	"context"
	"slices"
	"time"

	"calin/internal/git"
	"calin/internal/proto"
)

func (m *Manager) githubDetail(ctx context.Context, a askedRepo, n uint32) (proto.PullRequestDetail, error) {
	detail, err := m.github.PullRequestDetail(ctx, a.dir, n)
	if err != nil {
		return detail, fromGitHub(err)
	}
	one := []proto.WorkPullRequest{detail.PullRequest}
	_, err = m.receivePulls(ctx, a.repo.ID, one, nil)
	detail.PullRequest = one[0]
	return detail, err
}

func (m *Manager) PullRequestDetail(ctx context.Context, id string, n uint32) (proto.PullRequestDetail, error) {
	a, err := m.askedOne(ctx, id)
	var detail proto.PullRequestDetail
	if err != nil {
		return detail, err
	}
	if m.registry.DryRun() {
		detail, err = m.sampleDetail(a.repo, n)
		m.overlay.onDetail(&detail)
	} else {
		detail, err = m.githubDetail(ctx, a, n)
		err = named(err, &a.repo)
	}
	if err != nil {
		return detail, err
	}
	sessions, err := m.sessionsByItem(ctx, a.repo.ID)
	detail.PullRequest.RepoID = a.repo.ID
	detail.PullRequest.Sessions = sessions[workItem{proto.WorkKindPullRequest, detail.PullRequest.Number}]
	return detail, err
}

func (m *Manager) PullRequestDiff(ctx context.Context, id string, n uint32) (proto.PullRequestDiff, error) {
	a, err := m.askedOne(ctx, id)
	if err != nil {
		return proto.PullRequestDiff{}, err
	}
	if m.registry.DryRun() {
		if _, err := m.sampleDetail(a.repo, n); err != nil {
			return proto.PullRequestDiff{}, err
		}
		return git.ParsePullRequestDiff(sampleDiff), nil
	}
	diff, err := m.github.PullRequestDiff(ctx, a.dir, n)
	return diff, named(fromGitHub(err), &a.repo)
}

func (m *Manager) PullRequestPage(ctx context.Context, id string, n uint32) (proto.PullRequestDetail, error) {
	if m.registry.DryRun() {
		return m.PullRequestDetail(ctx, id, n)
	}
	a, err := m.askedOne(ctx, id)
	if err != nil {
		return proto.PullRequestDetail{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(m.background.ctx, cancel)()
	methods := pageRead(m.background, func() ([]proto.MergeMethod, error) { return m.mergeMethods(ctx, a) })
	activity := pageRead(m.background, func() (git.ReviewActivity, error) { return m.github.ReviewActivity(ctx, a.dir, n) })
	detail, err := m.PullRequestDetail(ctx, id, n)
	if allowed, ok := <-methods; ok {
		detail.AllowedMergeMethods = allowed
	}
	if read, ok := <-activity; ok {
		detail.ReviewThreads = read.Threads
		detail.ReviewRequests = withMissing(detail.ReviewRequests, read.AskedBots)
	} else {
		detail.ReviewThreadsProblem = new("The line comments could not be read.")
	}
	return detail, err
}

func withMissing(names, more []string) []string {
	for _, name := range more {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

func pageRead[T any](tasks *background, read func() (T, error)) <-chan T {
	answer := make(chan T, 1)
	if !tasks.start(func(context.Context) {
		defer close(answer)
		if result, err := read(); err == nil {
			answer <- result
		}
	}) {
		close(answer)
	}
	return answer
}

func (m *Manager) mergeMethods(ctx context.Context, a askedRepo) ([]proto.MergeMethod, error) {
	r := m.board.repo(a.repo.ID)
	r.methodsRead.Lock()
	defer r.methodsRead.Unlock()
	if r.methods.young(5 * time.Minute) {
		return slices.Clone(r.methods.items), nil
	}
	methods, err := m.github.MergeMethods(ctx, a.dir)
	if err != nil {
		return nil, err
	}
	r.methods = &fetched[[]proto.MergeMethod]{time.Now(), slices.Clone(methods)}
	return methods, nil
}
