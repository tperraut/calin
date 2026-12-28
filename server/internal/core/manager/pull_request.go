package manager

import (
	"context"
	"slices"
	"sync"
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
		detail, err = m.sampleDetail(ctx, a.repo, n)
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
		if _, err := m.sampleDetail(ctx, a.repo, n); err != nil {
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
	var methods []proto.MergeMethod
	var threads []proto.ReviewThread
	var threadsErr error
	var wg sync.WaitGroup
	wg.Go(func() { methods = m.mergeMethods(ctx, a) })
	wg.Go(func() { threads, threadsErr = m.github.ReviewThreads(ctx, a.dir, n) })
	detail, err := m.PullRequestDetail(ctx, id, n)
	wg.Wait()
	detail.AllowedMergeMethods = methods
	if threadsErr != nil {
		detail.ReviewThreadsProblem = new("The line comments could not be read.")
	} else {
		detail.ReviewThreads = threads
	}
	return detail, err
}

func (m *Manager) mergeMethods(ctx context.Context, a askedRepo) []proto.MergeMethod {
	r := m.board.repo(a.repo.ID)
	r.methodsRead.Lock()
	defer r.methodsRead.Unlock()
	if r.methods.young(5 * time.Minute) {
		return slices.Clone(r.methods.items)
	}
	methods, err := m.github.MergeMethods(ctx, a.dir)
	if err != nil {
		return nil
	}
	r.methods = &fetched[[]proto.MergeMethod]{time.Now(), slices.Clone(methods)}
	return methods
}
