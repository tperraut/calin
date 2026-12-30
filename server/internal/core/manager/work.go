package manager

import (
	"context"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/proto"
)

type askedRepo struct {
	repo            proto.Repo
	dir, repository string
}

func (m *Manager) askedOne(ctx context.Context, id string) (askedRepo, error) {
	repo, err := m.issueRepo(id)
	if err != nil {
		return askedRepo{}, err
	}
	a := askedRepo{repo: *repo, dir: repo.Path}
	if !m.registry.DryRun() {
		if err := m.checkGitHub(ctx, repo); err != nil {
			return askedRepo{}, err
		}
		a.dir, a.repository, err = git.GitHubOrigin(ctx, repo.Path)
	}
	return a, named(fromGitHub(err), repo)
}

func (m *Manager) githubRepos(ctx context.Context) []askedRepo {
	var asked []askedRepo
	for _, repo := range m.repos.List() {
		if ctx.Err() != nil {
			break
		}
		if !repo.Available || repo.Path == "" {
			continue
		}
		a := askedRepo{repo: repo, dir: repo.Path}
		if !m.registry.DryRun() {
			_, name, err := git.GitHubOrigin(ctx, repo.Path)
			if err != nil {
				continue
			}
			a.repository = name
		}
		asked = append(asked, a)
	}
	return asked
}

func unansweredRepos(asked []askedRepo, reason string) []proto.RepoProblem {
	var problems []proto.RepoProblem
	for _, a := range asked {
		problems = append(problems, proto.RepoProblem{RepoID: a.repo.ID, Name: a.repo.Name, Problem: "GitHub cannot be asked: " + reason})
	}
	return problems
}

func (m *Manager) asked(ctx context.Context, id *string) ([]askedRepo, []proto.RepoProblem, error) {
	if id != nil {
		one, err := m.askedOne(ctx, *id)
		return []askedRepo{one}, nil, err
	}
	asked := m.githubRepos(ctx)
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !m.registry.DryRun() && len(asked) > 0 {
		if reason := m.githubProblem(ctx, true); reason != "" {
			return nil, unansweredRepos(asked, reason), nil
		}
	}
	return asked, nil, nil
}

func (m *Manager) githubViewer(ctx context.Context) *string {
	if m.registry.DryRun() {
		return new(sampleAuthor)
	}
	b := m.board
	b.viewerMu.Lock()
	defer b.viewerMu.Unlock()
	if b.viewer.young(githubStatusTTL) {
		return b.viewer.items
	}
	var login *string
	if name, err := m.github.Viewer(ctx); err == nil && name != "" {
		login = &name
	}
	if ctx.Err() == nil {
		b.viewer = &fetched[*string]{time.Now(), login}
	}
	return login
}

// githubSlot waits for one of the reads that may ask GitHub at a time; release gives it back.
func (m *Manager) githubSlot(ctx context.Context) (release func(), err error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case m.githubSlots <- struct{}{}:
		return func() { <-m.githubSlots }, nil
	}
}

type repoResult[T any] struct {
	value T
	err   error
}

func eachRepo[T any](ctx context.Context, m *Manager, asked []askedRepo, ask func(context.Context, askedRepo) (T, error)) ([]repoResult[T], error) {
	done := make(chan struct{}, len(asked))
	answers := make([]repoResult[T], len(asked))
	for i, a := range asked {
		answers[i].err = conflict("GitHub could not be asked")
		if !m.background.start(func(bg context.Context) {
			defer func() { done <- struct{}{} }()
			select {
			case <-ctx.Done():
				return
			case <-bg.Done():
				return
			case m.githubSlots <- struct{}{}:
				defer func() { <-m.githubSlots }()
			}
			if ctx.Err() == nil {
				answers[i].value, answers[i].err = ask(bg, a)
			}
		}) {
			return nil, context.Canceled
		}
	}
	for range asked {
		select {
		case <-done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return answers, ctx.Err()
}

type workList[T any] struct {
	items    []T
	at       int64
	problems []proto.RepoProblem
}

func gather[T any](asked []askedRepo, answers []repoResult[fetched[[]T]], problems []proto.RepoProblem) workList[T] {
	out := workList[T]{at: nowMS(), problems: problems}
	for i, answer := range answers {
		if answer.err != nil {
			repo := asked[i].repo
			out.problems = append(out.problems, proto.RepoProblem{RepoID: repo.ID, Name: repo.Name, Problem: strings.TrimPrefix(answer.err.Error(), repo.Name+": ")})
			continue
		}
		out.at = min(out.at, answer.value.at.UnixMilli())
		out.items = append(out.items, answer.value.items...)
	}
	return out
}

func (m *Manager) workLimit(ctx context.Context, reads uint64, problems *[]proto.RepoProblem) *proto.GithubLimit {
	limit := m.settleLimit(ctx, reads)
	if limit != nil && limit.Reached {
		*problems = slices.DeleteFunc(*problems, func(p proto.RepoProblem) bool { return isRateLimit(p.Problem) })
	}
	return limit
}

func (m *Manager) refreshInterval() time.Duration {
	if !m.registry.DryRun() {
		if minutes := m.Settings().GithubRefreshMinutes; minutes != nil {
			return time.Duration(*minutes) * time.Minute
		}
	}
	return 0
}

func (m *Manager) keepFor() time.Duration {
	return max(2*time.Minute, m.refreshInterval(), m.budget.stretched())
}

// keptForever asks for whatever was read last, while GitHub cannot be asked.
const keptForever time.Duration = math.MaxInt64

func workRead[T any](m *Manager, r *repoWork, lock *sync.Mutex, fresh bool, cache func(time.Duration) (fetched[T], bool), read func() (T, error)) (fetched[T], error) {
	lock.Lock()
	defer lock.Unlock()
	keep := m.keepFor()
	paused := func() (fetched[T], error) {
		if saved, ok := cache(keptForever); ok {
			return saved, nil
		}
		return fetched[T]{}, conflict("GitHub's rate limit is reached")
	}
	if m.budget.paused() {
		return paused()
	}
	if !fresh {
		if saved, ok := cache(keep); ok {
			return saved, nil
		}
	}
	m.budget.reads.Add(1)
	items, err := read()
	if err != nil {
		r.failed(keep)
		m.budget.failed(err.Error())
		if m.budget.paused() {
			return paused()
		}
	}
	return fetched[T]{time.Now(), items}, err
}

type workItem struct {
	kind   proto.WorkKind
	number uint32
}

func (m *Manager) sessionsByItem(ctx context.Context, id string) (map[workItem][]proto.LinkedSession, error) {
	links, err := m.Links(ctx, store.LinkFilter{RepoID: &id})
	if err != nil || len(links) == 0 {
		return nil, err
	}
	sessions, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]*proto.Session{}
	for i := range sessions {
		byID[sessions[i].ID] = &sessions[i]
	}
	result := map[workItem][]proto.LinkedSession{}
	for _, link := range links {
		if s := byID[link.SessionID]; s != nil {
			key := workItem{link.Kind, link.Number}
			result[key] = append(result[key], linkedSession(s, link.Origin))
		}
	}
	return result, nil
}
