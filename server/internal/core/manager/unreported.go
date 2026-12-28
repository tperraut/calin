package manager

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"

	"calin/internal/git"
	"calin/internal/proto"
)

// maxChangesPerTurn is the most `file_changed` per repo per turn. A turn that touched more (a
// vendored tree, a mass rename) gets one `error` that points at the Changes view, which lists them
// all: thousands of events would bury the transcript and the graph without telling more.
const maxChangesPerTurn = 500

// fingerprint is what a path's difference from the base is, precisely enough that any change to the
// file changes it. The content is compared by hash rather than by size and time: an edit that keeps
// the size and lands within the filesystem's timestamp tick would slip past a stat check.
type fingerprint struct {
	kind changeKind
	disk git.FileState
}

// changeKind is how a path differs from the base. `untracked` counts as `added`: it only says that
// the agent did not run `git add`.
type changeKind struct {
	status  proto.ChangeStatus
	oldPath string
}

func kindOf(status proto.ChangeStatus, oldPath *string) changeKind {
	switch {
	case status == proto.ChangeStatusUntracked:
		return changeKind{status: proto.ChangeStatusAdded}
	case status == proto.ChangeStatusRenamed && oldPath != nil:
		return changeKind{status: status, oldPath: *oldPath}
	default:
		return changeKind{status: status}
	}
}

// snapshot is a repo's change list: path to fingerprint.
type snapshot map[string]fingerprint

type repoPath struct{ sessionRepoID, path string }

// tracker finds the changes an agent made without a tool call that names them: through its shell
// (`sed -i`, a redirect, `git merge`, a generator). It compares a snapshot of each repo taken when
// a turn begins, or when a repo is attached, with one taken when the turn ends.
//
// It lives in memory only, from the agent's start to its end. A restart loses it on purpose: the
// log cannot say who made a change while the server was down.
type tracker struct {
	// mu makes a turn's end and the user's saves wait for each other, so a save is never half seen.
	mu sync.Mutex
	// repos are by session repo id. A repo that could not be read has none until a later snapshot
	// of it succeeds.
	repos map[string]snapshot
	// reported are the paths a tool call reported during the current turn, with their state on disk
	// when it was reported.
	reported map[repoPath]git.FileState
}

func newTracker() *tracker {
	return &tracker{repos: map[string]snapshot{}, reported: map[repoPath]git.FileState{}}
}

// trackers are those of the sessions whose agent is running.
type trackers struct {
	mu   sync.Mutex
	live map[string]*tracker
}

func (t *trackers) find(sessionID string) *tracker {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.live[sessionID]
}

// fresh gives a new, empty tracker for the session, replacing any older one, locked: the caller
// fills it before a save can see it, then unlocks it. A save in flight on the older one finishes
// first, so the new snapshot includes it.
func (t *trackers) fresh(sessionID string) *tracker {
	if older := t.find(sessionID); older != nil {
		older.mu.Lock()
		defer older.mu.Unlock()
	}
	next := newTracker()
	next.mu.Lock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.live == nil {
		t.live = map[string]*tracker{}
	}
	t.live[sessionID] = next
	return next
}

// current is the session's tracker, locked, while it is still the current one: a save that waited
// on a tracker that was replaced or forgotten meanwhile moves on to the new one, or to none.
func (t *trackers) current(sessionID string) *tracker {
	for {
		found := t.find(sessionID)
		if found == nil {
			return nil
		}
		found.mu.Lock()
		if t.find(sessionID) == found {
			return found
		}
		found.mu.Unlock()
	}
}

func (t *trackers) forget(sessionID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.live, sessionID)
}

// isTracked is true for a repo whose changes are measured: it has a base and the agent may write it.
func isTracked(repo *proto.SessionRepo) bool {
	return repo.BaseRef != nil && repo.Mode != proto.RepoModeRead
}

func takeSnapshot(ctx context.Context, repo *proto.SessionRepo) (snapshot, error) {
	if repo.BaseRef == nil {
		return snapshot{}, nil
	}
	files, err := git.Changes(ctx, repo.Path, *repo.BaseRef)
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(files))
	for i, file := range files {
		paths[i] = file.Path
	}
	states, err := git.FileStates(repo.Path, paths)
	if err != nil {
		return nil, err
	}
	taken := make(snapshot, len(files))
	for i, file := range files {
		taken[file.Path] = fingerprint{kind: kindOf(file.Status, file.OldPath), disk: states[i]}
	}
	return taken, nil
}

// baseline takes the snapshot of every tracked repo of repos. A repo that cannot be read is
// skipped, with a warning.
func (t *tracker) baseline(ctx context.Context, sessionID string, repos []proto.SessionRepo) {
	for i := range repos {
		repo := &repos[i]
		if !isTracked(repo) {
			continue
		}
		taken, err := takeSnapshot(ctx, repo)
		if err != nil {
			slog.Warn("could not take a snapshot of the repo's changes", "session", sessionID, "repo", repo.Name, "err", err)
			continue
		}
		t.repos[repo.ID] = taken
	}
}

// stateOf is the state on disk of one path of a repo; unknown when the repo is gone.
func stateOf(repo *proto.SessionRepo, path string) (state git.FileState, known bool) {
	states, err := git.FileStates(repo.Path, []string{path})
	if err != nil || len(states) != 1 {
		return nil, false
	}
	return states[0], true
}

// saved brings one path of a repo up to date after the user saved it: what the user did is never
// the agent's at the next turn end.
func (t *tracker) saved(ctx context.Context, repo *proto.SessionRepo, path string) error {
	known, tracked := t.repos[repo.ID]
	if !tracked {
		return nil
	}
	now, err := takeSnapshot(ctx, repo)
	if err != nil {
		return err
	}
	if saved, changed := now[path]; changed {
		known[path] = saved
	} else {
		delete(known, path)
	}
	return nil
}

type fileOp struct {
	path string
	op   proto.FileOp
}

type repoOps struct {
	repo    *proto.SessionRepo
	changes []fileOp
}

// endTurn takes a new snapshot of every tracked repo of repos, and gives per repo what changed
// since the last one without a report, in path order. The new snapshots replace the old ones.
func (t *tracker) endTurn(ctx context.Context, sessionID string, repos []proto.SessionRepo) []repoOps {
	reported := t.reported
	t.reported = map[repoPath]git.FileState{}
	var found []repoOps
	for i := range repos {
		repo := &repos[i]
		if !isTracked(repo) {
			continue
		}
		old, tracked := t.repos[repo.ID]
		now, left, err := t.compare(ctx, repo, old)
		if err != nil {
			// The old snapshot stays: the repo may come back.
			slog.Warn("could not look for unreported changes in the repo", "session", sessionID, "repo", repo.Name, "err", err)
			continue
		}
		// A repo without an old snapshot starts being tracked here.
		t.repos[repo.ID] = now
		if !tracked {
			continue
		}
		already := func(path string) git.FileState { return reported[repoPath{repo.ID, path}] }
		if changes := unreportedChanges(old, now, left, already); len(changes) > 0 {
			found = append(found, repoOps{repo, changes})
		}
	}
	return found
}

// compare gives the repo's snapshot now and the state on disk of the paths that left the list:
// reverted to the base, or removed when they were not in it.
func (t *tracker) compare(ctx context.Context, repo *proto.SessionRepo, old snapshot) (now snapshot, left map[string]git.FileState, err error) {
	now, err = takeSnapshot(ctx, repo)
	if err != nil {
		return nil, nil, err
	}
	var gone []string
	for path := range old {
		if _, stays := now[path]; !stays {
			gone = append(gone, path)
		}
	}
	states, err := git.FileStates(repo.Path, gone)
	if err != nil {
		return nil, nil, err
	}
	left = make(map[string]git.FileState, len(gone))
	for i, path := range gone {
		left[path] = states[i]
	}
	return now, left, nil
}

// unreportedChanges is what changed between two snapshots of one repo, in path order, leaving out
// what a tool call already reported in the state it is in now. left holds the state on disk of each
// path of before missing from after.
func unreportedChanges(before, after snapshot, left map[string]git.FileState, already func(string) git.FileState) []fileOp {
	paths := slices.Collect(maps.Keys(before))
	paths = slices.AppendSeq(paths, maps.Keys(after))
	slices.Sort(paths)
	var found []fileOp
	for _, path := range slices.Compact(paths) {
		op, disk, changed := changeOf(path, before, after, left)
		if changed && already(path) != disk {
			found = append(found, fileOp{path, op})
		}
	}
	return found
}

// changeOf is how one path changed between two snapshots, with its state on disk now. False when it
// did not change, or left with no state to show.
func changeOf(path string, before, after snapshot, left map[string]git.FileState) (proto.FileOp, git.FileState, bool) {
	was, listed := before[path]
	is, stays := after[path]
	switch {
	case listed && stays && was == is:
		return "", nil, false
	case listed && stays:
		return changed(was.kind, is.kind), is.disk, true
	case stays:
		return appeared(is.kind), is.disk, true
	}
	disk, known := left[path]
	if !known {
		return "", nil, false
	}
	// Back to the base when it is still there; otherwise a file the base never had was removed.
	if disk == (git.FileAbsent{}) {
		return proto.FileOpDelete, disk, true
	}
	return proto.FileOpEdit, disk, true
}

// appeared is the change of a path that was not in the list before.
func appeared(kind changeKind) proto.FileOp {
	switch kind.status {
	case proto.ChangeStatusAdded, proto.ChangeStatusUntracked:
		return proto.FileOpCreate
	case proto.ChangeStatusModified:
		return proto.FileOpEdit
	case proto.ChangeStatusDeleted:
		return proto.FileOpDelete
	case proto.ChangeStatusRenamed:
		return proto.FileOpRename
	}
	return proto.FileOpEdit
}

// changed is the change of a path that was in the list and still is, differently.
func changed(before, after changeKind) proto.FileOp {
	switch {
	case after.status == proto.ChangeStatusDeleted:
		return proto.FileOpDelete
	case after.status == proto.ChangeStatusRenamed && before != after:
		return proto.FileOpRename
	default:
		return proto.FileOpEdit
	}
}

// UserSave runs save, the user's write of a file of repo and its record, apart from the end of the
// agent's turn, then brings the snapshot of that file up to date: the agent is never credited with
// the user's save. It is the `workspace.UserSave` of a session.
func (m *Manager) UserSave(ctx context.Context, sessionID string) func(proto.SessionRepo, func() (proto.FileContent, error)) (proto.FileContent, error) {
	return func(repo proto.SessionRepo, save func() (proto.FileContent, error)) (proto.FileContent, error) {
		if err := m.refuseImported(sessionID); err != nil {
			return proto.FileContent{}, err
		}
		tracker := m.trackers.current(sessionID)
		if tracker == nil {
			return save()
		}
		defer tracker.mu.Unlock()
		saved, err := save()
		if err != nil {
			return saved, err
		}
		if err := tracker.saved(context.WithoutCancel(ctx), &repo, saved.Path); err != nil {
			slog.Warn("could not take the user's save into the snapshot", "session", sessionID, "repo", repo.Name, "err", err)
		}
		return saved, nil
	}
}
