package manager

import (
	"cmp"
	"maps"
	"slices"
	"sync"
	"time"

	"calin/internal/git"
	"calin/internal/proto"
)

type fetched[T any] struct {
	at    time.Time
	items T
}

func (f *fetched[T]) young(keep time.Duration) bool { return f != nil && time.Since(f.at) < keep }

func (f fetched[T]) wasRead() bool { return !f.at.IsZero() }

type workBoard struct {
	mu       sync.Mutex
	repos    map[string]*repoWork
	views    map[string]fetched[git.PullRequestStates]
	viewerMu sync.Mutex
	viewer   *fetched[*string]
	titleMu  sync.Mutex
	title    *fetched[projectCheck]
	mineMu   sync.Mutex
}

func newWorkBoard() *workBoard {
	return &workBoard{repos: map[string]*repoWork{}, views: map[string]fetched[git.PullRequestStates]{}}
}

func (b *workBoard) repo(id string) *repoWork {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.repos[id] == nil {
		b.repos[id] = &repoWork{id: id, latest: map[uint32]proto.WorkPullRequest{}, checked: map[uint32]time.Time{}, issueLists: map[issueKey]*fetched[issueRead]{}}
	}
	return b.repos[id]
}

const viewedFor = 10 * time.Minute

func (b *workBoard) viewed(id string, states git.PullRequestStates) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if last := b.views[id]; last.young(viewedFor) && last.items == git.AllPullRequests {
		states = last.items
	}
	b.views[id] = fetched[git.PullRequestStates]{time.Now(), states}
}

func (b *workBoard) watched(linked map[string]bool) map[string]git.PullRequestStates {
	b.mu.Lock()
	defer b.mu.Unlock()
	result := map[string]git.PullRequestStates{}
	for id, v := range b.views {
		if v.young(viewedFor) {
			result[id] = v.items
		} else {
			delete(b.views, id)
		}
	}
	for id := range linked {
		result[id] = git.AllPullRequests
	}
	return result
}

type repoWork struct {
	id                                        string
	pullRead, runRead, issueRead, methodsRead sync.Mutex
	mu                                        sync.Mutex
	open, all                                 *fetched[[]uint32]
	latest                                    map[uint32]proto.WorkPullRequest
	checked                                   map[uint32]time.Time
	runs                                      *fetched[[]proto.CiRun]
	issueLists                                map[issueKey]*fetched[issueRead]
	methods                                   *fetched[[]proto.MergeMethod]
	failures                                  int
	retryAt                                   time.Time

	// repository is `owner/name` as the clone's origin last said.
	repository string
}

// answering is the list to answer states from, nil when GitHub has to be asked
// (docs/specs/2026-11-29-github-work.md, section 4, "Open ones from two lists").
func (r *repoWork) answering(states git.PullRequestStates, keep time.Duration) *fetched[[]uint32] {
	if states == git.OpenPullRequests && (r.open != nil || keep != keptForever) {
		if r.open.young(keep) {
			return r.open
		}
		return nil
	}
	if r.all.young(keep) {
		return r.all
	}
	return nil
}

func (r *repoWork) pulls(states git.PullRequestStates, keep time.Duration) (fetched[[]proto.WorkPullRequest], bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := r.answering(states, keep)
	var out fetched[[]proto.WorkPullRequest]
	if list == nil {
		return out, false
	}
	out.at = list.at
	for _, n := range list.items {
		out.items = append(out.items, r.latest[n])
	}
	return out, true
}

func (r *repoWork) latestPulls() ([]proto.WorkPullRequest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	pulls := slices.Collect(maps.Values(r.latest))
	slices.SortFunc(pulls, func(a, b proto.WorkPullRequest) int {
		return cmp.Or(cmp.Compare(b.UpdatedAt, a.UpdatedAt), cmp.Compare(a.Number, b.Number))
	})
	return pulls, r.open != nil || r.all != nil
}

func (r *repoWork) storeList(states git.PullRequestStates, items []proto.WorkPullRequest, linked map[uint32]bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	changed := r.observe(items)
	numbers := make([]uint32, len(items))
	for i, p := range items {
		numbers[i] = p.Number
	}
	list := &r.all
	if states == git.OpenPullRequests {
		list = &r.open
	}
	changed = changed || *list == nil || !slices.Equal((*list).items, numbers)
	*list = &fetched[[]uint32]{time.Now(), numbers}
	if states == git.AllPullRequests {
		r.openAmong(items)
	}
	listed := map[uint32]bool{}
	for _, l := range []*fetched[[]uint32]{r.all, r.open} {
		if l != nil {
			for _, n := range l.items {
				listed[n] = true
			}
		}
	}
	maps.DeleteFunc(r.latest, func(n uint32, _ proto.WorkPullRequest) bool { return !listed[n] && !linked[n] })
	maps.DeleteFunc(r.checked, func(n uint32, _ time.Time) bool { return !linked[n] })
	r.failures, r.retryAt = 0, time.Time{}
	return changed
}

// openAmong brings the open list up to date with a new list of every state. A pull request that list
// lacks stays until the open list is read again; a whole list that lacks none counts as that read
// (GitHub work spec, section 4).
func (r *repoWork) openAmong(items []proto.WorkPullRequest) {
	listed := func(n uint32) bool { return slices.Contains(r.all.items, n) }
	whole := len(items) < maxPullRequests
	if whole && (r.open == nil || !slices.ContainsFunc(r.open.items, func(n uint32) bool { return !listed(n) })) {
		r.open = &fetched[[]uint32]{at: r.all.at}
	}
	if r.open == nil {
		return
	}
	for _, p := range items {
		if p.State.IsOpen() && !slices.Contains(r.open.items, p.Number) {
			r.open.items = append(r.open.items, p.Number)
		}
	}
}

func (r *repoWork) storeDetails(items []proto.WorkPullRequest) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.observe(items)
}

func (r *repoWork) observe(items []proto.WorkPullRequest) bool {
	changed := false
	for i, p := range items {
		p.RepoID = r.id
		prev, ok := r.latest[p.Number]
		if ok && prev.URL == p.URL && !supersedes(p, prev.State, prev.UpdatedAt) {
			items[i] = prev
			continue
		}
		if !ok || prev.URL != p.URL || prev.State != p.State || prev.Checks != p.Checks || prev.Review != p.Review || prev.Title != p.Title {
			changed = true
		}
		r.latest[p.Number], items[i] = p, p
	}
	return changed
}

func supersedes(p proto.WorkPullRequest, state proto.PullRequestState, updated int64) bool {
	if p.State != state {
		if p.State == proto.PullRequestStateMerged {
			return true
		}
		if state == proto.PullRequestStateMerged {
			return false
		}
	}
	return p.UpdatedAt >= updated
}

func (r *repoWork) nextMissing(linked map[uint32]bool) []uint32 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.all == nil {
		return nil
	}
	var missing []uint32
	for n := range linked {
		if p, ok := r.latest[n]; (!ok || p.State.IsOpen()) && !slices.Contains(r.all.items, n) {
			missing = append(missing, n)
		}
	}
	slices.SortFunc(missing, func(a, b uint32) int {
		if c := r.checked[a].Compare(r.checked[b]); c != 0 {
			return c
		}
		_, knownA := r.latest[a]
		_, knownB := r.latest[b]
		if knownA != knownB {
			if knownA {
				return 1
			}
			return -1
		}
		return cmp.Compare(a, b)
	})
	missing = missing[:min(len(missing), maxPullRequests)]
	now := time.Now()
	for _, n := range missing {
		r.checked[n] = now
	}
	return missing
}

func (r *repoWork) storeRuns(runs []proto.CiRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs = &fetched[[]proto.CiRun]{time.Now(), slices.Clone(runs)}
}

func (r *repoWork) keptRuns(keep time.Duration) (fetched[[]proto.CiRun], bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.runs.young(keep) {
		return fetched[[]proto.CiRun]{}, false
	}
	return fetched[[]proto.CiRun]{r.runs.at, slices.Clone(r.runs.items)}, true
}

func (r *repoWork) storeIssues(key issueKey, read issueRead) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.issueLists[key] = &fetched[issueRead]{time.Now(), read}
}

func (r *repoWork) issues(key issueKey, project *git.ProjectRef, keep time.Duration) (fetched[issueRead], bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if list := r.issueLists[key]; list.young(keep) && samePtr(list.items.project, project) {
		return *list, true
	}
	return fetched[issueRead]{}, false
}

func (r *repoWork) named(repository string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.repository = repository
}

func (r *repoWork) lastName() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.repository
}

func (r *repoWork) keepsFields(key issueKey, project *git.ProjectRef) bool {
	kept, ok := r.issues(key, project, keptForever)
	return ok && len(kept.items.fields) > 0
}

func (r *repoWork) failed(interval time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failures++
	r.retryAt = time.Now().Add(backoff(interval, r.failures))
}

func (r *repoWork) pullsDue(states git.PullRequestStates, interval time.Duration) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !time.Now().Before(r.retryAt) && r.answering(states, interval) == nil
}

func (r *repoWork) runsDue(interval time.Duration) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !time.Now().Before(r.retryAt) && !r.runs.young(interval)
}
