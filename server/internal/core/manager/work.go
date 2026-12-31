package manager

import (
	"context"
	"errors"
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

	// refused is why GitHub cannot be asked now; what was kept answers.
	refused string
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
			r := m.board.repo(repo.ID)
			var elsewhere *git.ConflictError
			if errors.As(err, &elsewhere) || err != nil && r.lastName() == "" {
				continue
			}
			if err != nil {
				a.repository, a.refused = r.lastName(), cannotAsk(err.Error())
			} else {
				a.repository = name
				r.named(name)
			}
		}
		asked = append(asked, a)
	}
	return asked
}

func cannotAsk(reason string) string { return "GitHub cannot be asked: " + reason }

func refuse(asked []askedRepo, reason string) {
	for i := range asked {
		if asked[i].refused == "" {
			asked[i].refused = cannotAsk(reason)
		}
	}
}

func (m *Manager) asked(ctx context.Context, id *string) ([]askedRepo, error) {
	if id != nil {
		one, err := m.askedOne(ctx, *id)
		return []askedRepo{one}, err
	}
	asked := m.githubRepos(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !m.registry.DryRun() && len(asked) > 0 {
		if reason := m.githubProblem(ctx, true); reason != "" {
			refuse(asked, reason)
		}
	}
	return asked, nil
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
	if b.viewer != nil {
		login = b.viewer.items
	}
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

func gather[T any](asked []askedRepo, answers []repoResult[fetched[[]T]]) workList[T] {
	out := workList[T]{at: nowMS()}
	unread := 0
	for i, answer := range answers {
		if answer.err != nil {
			repo := asked[i].repo
			problem := proto.RepoProblem{RepoID: repo.ID, Name: repo.Name, Problem: strings.TrimPrefix(answer.err.Error(), repo.Name+": ")}
			if answer.value.wasRead() {
				problem.KeptAt = new(answer.value.at.UnixMilli())
			}
			out.problems = append(out.problems, problem)
			if !answer.value.wasRead() {
				unread++
				continue
			}
		}
		out.at = min(out.at, answer.value.at.UnixMilli())
		out.items = append(out.items, answer.value.items...)
	}
	if unread > 0 && unread == len(asked) {
		out.at = 0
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
	return max(m.shortestKeep(), m.budget.stretched())
}

func (m *Manager) shortestKeep() time.Duration { return max(2*time.Minute, m.refreshInterval()) }

// nextRead is when a list read at readAt is due again, nil in dry run, which never asks GitHub. A
// list with a repo that failed is due at once.
func (m *Manager) nextRead(readAt int64, limit *proto.GithubLimit, failed bool) *int64 {
	if m.registry.DryRun() {
		return nil
	}
	next := readAt + m.shortestKeep().Milliseconds()
	if limit != nil && limit.Reached {
		next = max(next, limit.ResumesAt)
	} else if failed {
		next = 0
	} else if limit != nil {
		// The keeping time is what is left of the window: a list is due once it is as old as that.
		next = max(next, readAt+(limit.ResumesAt-readAt)/2)
	}
	return new(max(next, nowMS()))
}

// keptForever asks for whatever was read last, while GitHub cannot be asked.
const keptForever time.Duration = math.MaxInt64

// workRead answers from the kept list or asks GitHub. When GitHub cannot answer, the error comes with
// the kept list of any age, when there is one.
func workRead[T any](m *Manager, a askedRepo, lock *sync.Mutex, fresh bool, cache func(time.Duration) (fetched[T], bool), read func() (T, error)) (fetched[T], error) {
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
	if a.refused != "" {
		saved, _ := cache(keptForever)
		return saved, conflict("%s", a.refused)
	}
	if !fresh {
		if saved, ok := cache(keep); ok {
			return saved, nil
		}
	}
	m.budget.reads.Add(1)
	items, err := read()
	if err != nil {
		m.board.repo(a.repo.ID).failed(keep)
		m.budget.failed(err.Error())
		if m.budget.paused() {
			return paused()
		}
		saved, _ := cache(keptForever)
		return saved, err
	}
	return fetched[T]{time.Now(), items}, nil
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
