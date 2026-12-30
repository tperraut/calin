package manager

import (
	"cmp"
	"context"
	"slices"
	"time"

	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/proto"
)

const maxPullRequests = 50

func (m *Manager) WorkPullRequests(ctx context.Context, id *string, states git.PullRequestStates, fresh bool) (proto.WorkPullRequests, error) {
	asked, err := m.asked(ctx, id)
	if err != nil {
		return proto.WorkPullRequests{}, err
	}
	m.watchViewed(asked, states)
	before := m.budget.reads.Load()
	answers, err := eachRepo(ctx, m, asked, func(ctx context.Context, a askedRepo) (fetched[[]proto.WorkPullRequest], error) {
		return m.repoPulls(ctx, a, states, fresh, nil)
	})
	if err != nil {
		return proto.WorkPullRequests{}, err
	}
	list := gather(asked, answers)
	slices.SortStableFunc(list.items, func(a, b proto.WorkPullRequest) int { return cmp.Compare(b.UpdatedAt, a.UpdatedAt) })
	limit := m.workLimit(ctx, before, &list.problems)
	return proto.WorkPullRequests{Items: list.items, Problems: list.problems, UpdatedAt: list.at, Viewer: m.githubViewer(ctx), GithubLimit: limit, NextReadAt: m.nextRead(list.at, limit, len(list.problems) > 0)}, nil
}

func (m *Manager) watchViewed(asked []askedRepo, states git.PullRequestStates) {
	if !m.registry.DryRun() {
		for _, a := range asked {
			m.board.viewed(a.repo.ID, states)
		}
	}
}

func (m *Manager) repoPulls(ctx context.Context, a askedRepo, states git.PullRequestStates, fresh bool, after *uint32) (fetched[[]proto.WorkPullRequest], error) {
	id := a.repo.ID
	var list fetched[[]proto.WorkPullRequest]
	var err error
	if m.registry.DryRun() {
		list.items = m.samplePulls(a.repo)
		list.at = time.Now()
	} else {
		r := m.board.repo(id)
		list, err = workRead(m, a, &r.pullRead, fresh, func(keep time.Duration) (fetched[[]proto.WorkPullRequest], bool) { return r.pulls(states, keep) }, func() ([]proto.WorkPullRequest, error) {
			most := uint32(maxPullRequests)
			if states == git.OpenPullRequests {
				most = maxOpenItems
			}
			items, err := m.github.ListPullRequests(ctx, a.dir, states, most)
			if err != nil {
				return nil, fromGitHub(err)
			}
			linked, err := m.receivePulls(ctx, id, items, &states)
			if err == nil && states == git.AllPullRequests && m.budget.mayAsk() {
				if after != nil {
					linked = map[uint32]bool{*after: true}
				}
				m.refreshMissing(ctx, a, r.nextMissing(linked))
			}
			return items, err
		})
	}
	if err != nil && !list.wasRead() {
		return list, err
	}
	if states == git.OpenPullRequests {
		list.items = slices.DeleteFunc(list.items, func(p proto.WorkPullRequest) bool { return !p.State.IsOpen() })
	}
	for i, p := range list.items {
		list.items[i].RepoID = id
		if p.Branch != nil {
			m.linkSeen(ctx, seenPullRequest{id, p.Number, p.URL, p.Title, *p.Branch})
		}
	}
	sessions, sessionsErr := m.sessionsByItem(ctx, id)
	for i, p := range list.items {
		list.items[i].Sessions = sessions[workItem{proto.WorkKindPullRequest, p.Number}]
	}
	return list, cmp.Or(err, sessionsErr)
}

func (m *Manager) receivePulls(ctx context.Context, id string, items []proto.WorkPullRequest, states *git.PullRequestStates) (map[uint32]bool, error) {
	r := m.board.repo(id)
	linked := map[uint32]bool{}
	if states != nil {
		links, err := m.Links(ctx, store.LinkFilter{RepoID: &id, Kind: new(proto.WorkKindPullRequest)})
		if err != nil {
			return nil, err
		}
		for _, link := range links {
			if m.refuseImported(link.SessionID) == nil {
				linked[link.Number] = true
			}
		}
	}
	var changed bool
	if states == nil {
		changed = r.storeDetails(items)
	} else {
		changed = r.storeList(*states, items, linked)
	}
	if changed {
		m.store.WorkChanged(id)
	}
	return linked, nil
}

func (m *Manager) refreshMissing(ctx context.Context, a askedRepo, numbers []uint32) {
	if len(numbers) == 0 {
		return
	}
	m.budget.reads.Add(1)
	var err error
	if len(numbers) == 1 {
		_, err = m.githubDetail(ctx, a, numbers[0])
	} else {
		var pulls []proto.WorkPullRequest
		pulls, err = m.github.PullRequestsByNumber(ctx, a.dir, numbers)
		if err == nil {
			_, err = m.receivePulls(ctx, a.repo.ID, pulls, nil)
		} else {
			err = fromGitHub(err)
		}
	}
	if err != nil {
		m.budget.failed(err.Error())
	}
}

func (m *Manager) WorkRuns(ctx context.Context, id *string, fresh bool) (proto.WorkRuns, error) {
	asked, err := m.asked(ctx, id)
	if err != nil {
		return proto.WorkRuns{}, err
	}
	m.watchViewed(asked, git.AllPullRequests)
	before := m.budget.reads.Load()
	answers, err := eachRepo(ctx, m, asked, func(ctx context.Context, a askedRepo) (fetched[[]proto.CiRun], error) {
		return m.repoRuns(ctx, a, fresh)
	})
	if err != nil {
		return proto.WorkRuns{}, err
	}
	list := gather(asked, answers)
	slices.SortStableFunc(list.items, func(a, b proto.CiRun) int { return cmp.Compare(b.UpdatedAt, a.UpdatedAt) })
	limit := m.workLimit(ctx, before, &list.problems)
	return proto.WorkRuns{Items: list.items, Problems: list.problems, UpdatedAt: list.at, GithubLimit: limit}, nil
}

func (m *Manager) repoRuns(ctx context.Context, a askedRepo, fresh bool) (fetched[[]proto.CiRun], error) {
	var runs fetched[[]proto.CiRun]
	pulls, pullsErr := m.repoPulls(ctx, a, git.AllPullRequests, false, nil)
	if pullsErr != nil && !pulls.wasRead() {
		return runs, pullsErr
	}
	var err error
	if m.registry.DryRun() {
		runs.items = m.sampleRuns(a.repo, pulls.items)
		runs.at = time.Now()
	} else {
		r := m.board.repo(a.repo.ID)
		runs, err = workRead(m, a, &r.runRead, fresh, r.keptRuns, func() ([]proto.CiRun, error) {
			items, err := m.github.ListRuns(ctx, a.dir, 30)
			if err == nil {
				r.storeRuns(items)
			}
			return items, fromGitHub(err)
		})
	}
	for i := range runs.items {
		run := &runs.items[i]
		run.RepoID = a.repo.ID
		var best *proto.WorkPullRequest
		for _, p := range pulls.items {
			if p.Branch == nil || !samePtr(p.Branch, run.Branch) {
				continue
			}
			if best == nil || p.State.IsOpen() && !best.State.IsOpen() || p.State.IsOpen() == best.State.IsOpen() && p.UpdatedAt > best.UpdatedAt {
				best = &p
			}
		}
		if best != nil {
			run.PullRequest, run.Sessions = &best.Number, best.Sessions
		}
	}
	if pullsErr != nil && runs.wasRead() && pulls.at.Before(runs.at) {
		runs.at = pulls.at
	}
	return runs, cmp.Or(err, pullsErr)
}
