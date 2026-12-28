package manager

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/proto"
)

const reachMS int64 = 2 * 60 * 60 * 1000
const toleranceMS = 2000

type openedChecks struct {
	reading           sync.Mutex
	waiting           atomic.Bool
	mu                sync.Mutex
	since, retrySince *int64
	retryAt           time.Time
	failures          int
}

func earliest(a, b *int64) *int64 {
	if a == nil || b != nil && *b < *a {
		return b
	}
	return a
}

func (o *openedChecks) owe(since int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.since = earliest(o.since, &since)
}

func (o *openedChecks) due() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.since != nil || o.retrySince != nil && !time.Now().Before(o.retryAt)
}

func (o *openedChecks) take() *int64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	since := o.since
	o.since = nil
	if o.retrySince != nil && !time.Now().Before(o.retryAt) {
		since = earliest(since, o.retrySince)
		o.retrySince = nil
	}
	return since
}

func (o *openedChecks) answered() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.retrySince == nil {
		o.failures = 0
	}
}

func (o *openedChecks) retry(since int64, interval time.Duration) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.retrySince = earliest(o.retrySince, &since)
	o.failures++
	o.retryAt = time.Now().Add(backoff(interval, o.failures))
}

func (m *Manager) recoverOpened(ctx context.Context) error {
	if m.registry.DryRun() {
		return nil
	}
	sessions, err := m.List(ctx)
	if err != nil {
		return err
	}
	var last *int64
	for _, s := range sessions {
		if (last == nil || s.UpdatedAt > *last) && m.refuseImported(s.ID) == nil {
			last = &s.UpdatedAt
		}
	}
	if last != nil {
		m.opened.owe(*last)
	}
	return nil
}

func (m *Manager) watchGitHub(ctx context.Context) {
	for ctx.Err() == nil {
		m.wakeOpened()
		m.watchWork(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(max(m.config.PullRequestPoll, time.Millisecond)):
		}
	}
}

func isCall(item *proto.Item) bool { _, ok := item.Content.(*proto.ContentTool); return ok }

func (m *Manager) callEnded(item *proto.Item, started int64) {
	tool, ok := item.Content.(*proto.ContentTool)
	if !ok || tool.Output == nil || m.registry.DryRun() {
		return
	}
	named := git.PullRequestsIn(*tool.Output)
	if len(named) == 0 || !openingOf(item).MayOpen() {
		return
	}
	m.background.start(func(ctx context.Context) {
		slugs := m.catalogSlugs()
		links, _ := m.openedLinks(ctx)
		for _, ref := range named {
			if repoID, ok := slugs[ref.Repository]; ok && !links[pullKey{repoID, ref.Number}] {
				m.turnEnded(started)
				break
			}
		}
	})
}

func (m *Manager) turnEnded(since int64) {
	if !m.registry.DryRun() {
		m.opened.owe(since)
		m.wakeOpened()
	}
}

func (m *Manager) wakeOpened() {
	if m.opened.due() && !m.opened.waiting.Swap(true) {
		if !m.background.start(m.checkOpened) {
			m.opened.waiting.Store(false)
		}
	}
}

func (m *Manager) checkOpened(ctx context.Context) {
	checks := &m.opened
	checks.reading.Lock()
	defer checks.reading.Unlock()
	checks.waiting.Store(false)
	for ctx.Err() == nil && m.budget.mayAsk() {
		since := checks.take()
		if since == nil {
			return
		}
		retry, asked, err := m.linkOpenedSince(ctx, *since)
		switch {
		case err != nil:
			slog.Debug("could not look for the pull requests agents opened", "err", err)
			checks.retry(*since, m.config.PullRequestPoll)
		case !asked:
			checks.owe(*since)
			return
		case retry != nil:
			checks.retry(*retry, m.config.PullRequestPoll)
		default:
			checks.answered()
		}
	}
}

type pullKey struct {
	repoID string
	number uint32
}

func (m *Manager) openedLinks(ctx context.Context) (map[pullKey]bool, error) {
	links, err := m.Links(ctx, store.LinkFilter{Kind: new(proto.WorkKindPullRequest)})
	if err != nil {
		return nil, err
	}
	opened := map[pullKey]bool{}
	for _, l := range links {
		if l.Origin == proto.LinkOriginOpened && m.refuseImported(l.SessionID) == nil {
			opened[pullKey{l.RepoID, l.Number}] = true
		}
	}
	return opened, nil
}

func (m *Manager) myPullRequests(ctx context.Context) ([]git.MyPullRequest, bool, error) {
	select {
	case <-ctx.Done():
		return nil, false, ctx.Err()
	case m.githubSlots <- struct{}{}:
		defer func() { <-m.githubSlots }()
	}
	if !m.budget.mayAsk() {
		return nil, false, nil
	}
	reads := m.budget.reads.Add(1) - 1
	pulls, err := m.github.MyPullRequests(ctx)
	if err != nil {
		m.budget.failed(err.Error())
	}
	m.settleLimit(ctx, reads)
	return pulls, true, fromGitHub(err)
}

type sought struct {
	repoID string
	pull   git.MyPullRequest
}

func (s sought) concerns(session proto.Session) bool {
	return session.CreatedAt <= s.pull.CreatedAt+toleranceMS && session.UpdatedAt >= s.pull.CreatedAt-reachMS
}

func (m *Manager) linkOpenedSince(ctx context.Context, since int64) (*int64, bool, error) {
	slugs := m.catalogSlugs()
	if len(slugs) == 0 {
		return nil, true, nil
	}
	mine, asked, err := m.myPullRequests(ctx)
	if err != nil || !asked {
		return nil, asked, err
	}
	links, err := m.openedLinks(ctx)
	if err != nil {
		return nil, true, err
	}
	var wanted []sought
	for _, pull := range mine {
		id, ok := slugs[pull.Repository]
		if ok && pull.CreatedAt >= since-reachMS && !links[pullKey{id, pull.Number}] {
			wanted = append(wanted, sought{id, pull})
		}
	}
	if len(wanted) == 0 {
		return nil, true, nil
	}
	claims, err := m.claims(ctx, wanted)
	if err != nil {
		return nil, true, err
	}
	var undecided []int64
	for i, s := range wanted {
		if claims[i] == nil {
			undecided = append(undecided, s.pull.CreatedAt)
			continue
		}
		winner := opener(claims[i])
		if winner == nil || winner.call == nil {
			continue
		}
		pull := s.pull
		l := proto.WorkLink{SessionID: winner.id, RepoID: s.repoID, Kind: proto.WorkKindPullRequest, Number: pull.Number, URL: pull.URL, Title: pull.Title, Origin: proto.LinkOriginOpened, LinkedAt: nowMS()}
		if !pull.FromFork {
			l.Branch = &pull.Branch
		}
		if _, err := m.recordLink(ctx, l, winner.call.agentID, &winner.call.eventID); err != nil {
			return nil, true, err
		}
	}
	return worthRetrying(undecided, nowMS()), true, nil
}

func worthRetrying(undecided []int64, now int64) *int64 {
	var result *int64
	for _, at := range undecided {
		if at >= now-reachMS {
			result = earliest(result, &at)
		}
	}
	return result
}

func (m *Manager) claims(ctx context.Context, wanted []sought) ([][]claim, error) {
	sessions, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	claims := make([][]claim, len(wanted))
	for i := range claims {
		claims[i] = []claim{}
	}
	for _, session := range sessions {
		if !slices.ContainsFunc(wanted, func(s sought) bool { return s.concerns(session) }) || m.refuseImported(session.ID) != nil {
			continue
		}
		found, err := m.evidenceOf(ctx, session, wanted)
		if err != nil {
			slog.Warn("could not read what the session opened", "session", session.ID, "err", err)
		}
		for i, s := range wanted {
			if !s.concerns(session) || claims[i] == nil {
				continue
			}
			if err != nil {
				claims[i] = nil
				continue
			}
			if e := found[i]; e.named {
				claims[i] = append(claims[i], claim{session.ID, e.strength, e.call})
			}
		}
	}
	return claims, nil
}

func (m *Manager) evidenceOf(ctx context.Context, session proto.Session, wanted []sought) ([]evidence, error) {
	reader := callReader{wanted: wanted, running: map[string]openingStart{}, accounted: map[string]int{}}
	if err := m.store.FoldLog(session.ID, session.HeadSeq, reader.read); err != nil {
		return nil, err
	}
	found := reader.finish()
	detail, err := m.Get(ctx, session.ID)
	if err != nil {
		return nil, err
	}
	for _, repo := range detail.Repos {
		if repo.Mode != proto.RepoModeWrite || !slices.ContainsFunc(wanted, func(s sought) bool { return s.repoID == repo.RepoID }) {
			continue
		}
		var branch string
		if _, err := os.Stat(repo.Path); err == nil {
			branch, err = git.CurrentBranch(ctx, repo.Path)
			if err != nil {
				return nil, err
			}
		}
		for i, s := range wanted {
			if repo.RepoID == s.repoID && !s.pull.FromFork && (branch == s.pull.Branch || orEmpty(repo.Branch) == s.pull.Branch) {
				found[i].named = true
			}
		}
	}
	return found, nil
}
