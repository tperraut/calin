package manager

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"calin/internal/core"
	"calin/internal/core/workspace"
	"calin/internal/files"
	"calin/internal/git"
	"calin/internal/proto"
)

// This file removes and recreates a session's worktrees, and deletes a merged branch (workspace
// spec, section 2). The driver does it, so that no turn starts while one is going away.

const (
	// remote is where a session's branch is pushed.
	remote = "origin"
	// freshBranch is told to an agent whose branch the clean-up deleted.
	freshBranch = "[Calin] Cleanup removed a task branch. Calin recreated it from the default branch. Verify each worktree against the handoff, or review the task history and current code if there is no handoff."
	// liveEvery is how often what a setup printed is recorded while it runs.
	liveEvery = 500 * time.Millisecond
	// liveCap is the most one of those records carries: the end of what came.
	liveCap = 8 * 1024
)

// worktreeRepo is that repo of the session, if it has a worktree to manage: attached `write`, on a
// branch.
func (d *driver) worktreeRepo(id string) (proto.SessionRepo, error) {
	at := slices.IndexFunc(d.repos, func(repo proto.SessionRepo) bool { return repo.ID == id })
	if at < 0 {
		return proto.SessionRepo{}, missing("this session has no repo %s", id)
	}
	repo := d.repos[at]
	if repo.Branch == nil || repo.Mode != proto.RepoModeWrite {
		return proto.SessionRepo{}, conflict("%s is not attached with a worktree of its own", repo.Name)
	}
	return repo, nil
}

// ownFolder is true for a folder Calin made for the session: in the repo's own `.worktrees/`, or,
// for one made before 2026-11-30, in the session's `work` folder of the data directory (workspace
// spec, section 2). Never a link, nor what a link there points to.
func ownFolder(path, work, clone, sessionID string) bool {
	if found, err := os.Lstat(path); err == nil && found.Mode()&os.ModeSymlink != 0 {
		return false
	}
	// The stored path is canonical; the data directory and the clone may not be.
	realWork, err := filepath.EvalSymlinks(work)
	if files.Within(work, path) || err == nil && files.Within(realWork, path) {
		return true
	}
	// In the repo's `.worktrees/`, only a folder named for this session.
	suffix := git.SessionFolderSuffix(sessionID)
	return suffix != "" && strings.HasSuffix(filepath.Base(path), suffix) && inRepoWorktrees(clone, path)
}

func inRepoWorktrees(clone, path string) bool {
	if git.InWorktreesDir(clone, path) {
		return true
	}
	resolved, err := filepath.EvalSymlinks(clone)
	return err == nil && git.InWorktreesDir(resolved, path)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func hasWorktree(repo *proto.SessionRepo) bool { return exists(filepath.Join(repo.Path, ".git")) }

// refuseIfBusy refuses while an agent may be in the worktrees: by its status, or by a ship, a turn
// or a preparation at work in them whatever the status says.
func (d *driver) refuseIfBusy() error {
	if d.status.IsActive() || d.status == proto.SessionStatusQueued || d.status == proto.SessionStatusWaiting {
		return conflict("the session is %s: stop it or let it finish first", d.status)
	}
	if d.turn.running || d.shipping.isShipping() || d.preparation != nil {
		return conflict("the session is working in its worktrees: wait until it is done")
	}
	return nil
}

// cloneOf is the clone a repo of the session was checked out from.
func (d *driver) cloneOf(repo *proto.SessionRepo) (*proto.Repo, error) {
	clone := d.m.repos.Get(repo.RepoID)
	if clone == nil {
		return nil, conflict("%s is no longer a registered repo", repo.Name)
	}
	return clone, nil
}

// ownWorktree is a repo of the session whose folder may be changed now, with its clone.
func (d *driver) ownWorktree(sessionRepoID string) (repo proto.SessionRepo, clone *proto.Repo, err error) {
	if err = d.refuseIfBusy(); err != nil {
		return repo, clone, err
	}
	if repo, err = d.worktreeRepo(sessionRepoID); err != nil {
		return repo, clone, err
	}
	if clone, err = d.cloneOf(&repo); err != nil {
		return repo, clone, err
	}
	if !ownFolder(repo.Path, d.m.store.Home().WorkDir(d.id), clone.Path, d.id) {
		return repo, clone, conflict("the worktree of %s is not a folder of this session", repo.Name)
	}
	return repo, clone, nil
}

// removeWorktree deletes a worktree that holds no more unsaved work than discard. The commits of
// its branch do not count when they are kept elsewhere.
func (d *driver) removeWorktree(sessionRepoID string, discard workspace.Unsaved, commitsKept bool) error {
	repo, clone, err := d.ownWorktree(sessionRepoID)
	if err != nil {
		return err
	}
	status, err := git.StatusOfWorktree(d.ctx, clone.Path, repo.Path, *repo.Branch, repo.BaseRef)
	if err != nil {
		return core.GitFailure(err)
	}
	if !status.Exists {
		return conflict("the worktree of %s is already gone", repo.Name)
	}
	unsaved := workspace.Unsaved{Uncommitted: status.Uncommitted, Commits: status.Stray}
	if !commitsKept {
		unsaved.Commits = max(unsaved.Commits, unsaved.Commits+status.Unpushed)
	}
	if lost := unsaved.WordsIfOverLimit(discard); lost != "" {
		return conflict("the worktree of %s holds %s", repo.Name, lost)
	}
	d.m.sizes.Forget(repo.Path)
	if err := git.RemoveWorktree(d.ctx, clone.Path, repo.Path); err != nil {
		return core.GitFailure(err)
	}
	return d.record(&proto.EventWorktreeRemoved{SessionRepoID: sessionRepoID})
}

// deleteBranch deletes the session's branch of one repo at tip, and on `origin` at remoteTip when
// given, then records `branch_deleted`. The caller decided that it is merged and the user confirmed
// these commits; this refuses while an agent may work, while the worktree is still there, and
// whatever git.DeleteSessionBranch refuses.
func (d *driver) deleteBranch(sessionRepoID, tip string, remoteTip *string) (git.RemoteDeletion, error) {
	var none git.RemoteDeletion
	if err := d.refuseIfBusy(); err != nil {
		return none, err
	}
	repo, err := d.worktreeRepo(sessionRepoID)
	if err != nil {
		return none, err
	}
	if !git.IsSessionBranch(*repo.Branch, d.id) {
		return none, conflict("%s is not a branch Calin created for this task", *repo.Branch)
	}
	if hasWorktree(&repo) {
		return none, conflict("the worktree of %s is still there", repo.Name)
	}
	clone, err := d.cloneOf(&repo)
	if err != nil {
		return none, err
	}
	deletion := git.BranchDeletion{Clone: clone.Path, Remote: remote, Branch: *repo.Branch, Tip: tip, RemoteTip: remoteTip}
	onRemote, err := git.DeleteSessionBranch(d.ctx, deletion, d.m.config.PushTimeout)
	if err != nil {
		return none, core.GitFailure(err)
	}
	return onRemote, d.record(&proto.EventBranchDeleted{
		SessionRepoID: sessionRepoID,
		Branch:        *repo.Branch,
		Tip:           tip,
		Local:         true,
		Remote:        onRemote.State == git.RemoteDeleted,
	})
}

// restoreWorktree puts a deleted worktree back. When the session goes on, a branch the clean-up
// deleted comes back too, from the default branch.
func (d *driver) restoreWorktree(sessionRepoID string, goesOn bool) (proto.SessionRepo, error) {
	var none proto.SessionRepo
	repo, err := d.worktreeRepo(sessionRepoID)
	if err != nil {
		return none, err
	}
	if hasWorktree(&repo) {
		return none, conflict("%s already has its worktree", repo.Name)
	}
	clone, err := d.cloneOf(&repo)
	if err != nil {
		return none, err
	}
	if err := d.m.refuseHeld(d.ctx, clone, repo.Mode, *repo.Branch); err != nil {
		return none, err
	}
	_, named := d.setup.Branches[repo.RepoID]
	mayBranch := goesOn && !named && git.IsSessionBranch(*repo.Branch, d.id)
	outcome, err := d.recreate(clone.Path, &repo, mayBranch)
	if err != nil {
		return none, err
	}
	if err := d.record(&proto.EventWorktreeRestored{SessionRepoID: sessionRepoID}); err != nil {
		return none, err
	}
	d.m.sizes.Forget(repo.Path)
	// A recreated worktree is a new one: the repo's setup command runs in it again, as on a first
	// attach (design spec, section 3), shown the same way.
	if clone.Setup != nil {
		if err := d.setupWithProgress(&repo, *clone.Setup); err != nil {
			return none, err
		}
	}
	if outcome == git.WorktreeCreated && !slices.Contains(d.inbox.notes, freshBranch) {
		d.inbox.notes = append(d.inbox.notes, freshBranch)
	}
	return repo, nil
}

func (d *driver) recreate(clone string, repo *proto.SessionRepo, mayBranch bool) (git.WorktreeOutcome, error) {
	branch := *repo.Branch
	status, err := git.StatusOfWorktree(d.ctx, clone, repo.Path, branch, nil)
	if err != nil {
		return 0, core.GitFailure(err)
	}
	var start *string
	if !status.BranchExists {
		if !mayBranch {
			return 0, conflict("the branch %s is gone: the worktree cannot come back", branch)
		}
		tip, err := git.DefaultBranchTip(d.ctx, clone, remote)
		if err != nil {
			return 0, core.GitFailure(err)
		}
		if tip == "" {
			return 0, conflict("cannot recreate %s: the default branch is unknown", branch)
		}
		start = &tip
	}
	if inRepoWorktrees(clone, repo.Path) {
		if err := git.PrepareWorktreesDir(d.ctx, clone); err != nil {
			return 0, core.GitFailure(err)
		}
	}
	made, err := git.CreateWorktree(d.ctx, clone, repo.Path, branch, start)
	return made.Outcome, core.GitFailure(err)
}

// setupWithProgress runs command as the setup of repo while the session waits for it, with what it
// prints recorded as it comes (workspace spec, section 2: setup progress). A failure is said and
// the session goes on.
func (d *driver) setupWithProgress(repo *proto.SessionRepo, command string) error {
	item := d.m.toolItem("setup", repo.Name, command)
	if err := d.setupStarted(item); err != nil {
		return err
	}
	heard := make(chan []byte)
	left := make(chan struct{})
	defer close(left)
	ended := make(chan setupEnded, 1)
	limit := d.m.config.SetupLimit
	d.m.background.start(func(context.Context) {
		live := func(printed []byte) {
			select {
			case heard <- slices.Clone(printed):
			case <-left:
			}
		}
		ended <- runSetup(d.ctx, item, repo.Name, repo.Path, command, limit, live)
	})
	tick := time.NewTicker(liveEvery)
	defer tick.Stop()
	var tail liveTail
	for {
		select {
		case done := <-ended:
			return d.setupEnded(done)
		case printed := <-heard:
			tail.push(printed)
		case <-tick.C:
			if len(tail) == 0 {
				continue
			}
			delta := &proto.EventItemDelta{ItemID: item.ID, Delta: &proto.DeltaOutput{Text: tail.take()}}
			if err := d.record(delta); err != nil {
				return err
			}
		}
	}
}

// rerunSetup is the Retry of a setup that failed (workspace spec, section 2).
func (d *driver) rerunSetup(sessionRepoID string) error {
	repo, err := d.worktreeRepo(sessionRepoID)
	if err != nil {
		return err
	}
	if !hasWorktree(&repo) {
		return conflict("the worktree of %s is gone: recreate it first", repo.Name)
	}
	clone := d.m.repos.Get(repo.RepoID)
	if clone == nil || clone.Setup == nil {
		return conflict("%s has no setup command", repo.Name)
	}
	return d.setupWithProgress(&repo, *clone.Setup)
}

// freedWorktree is what was done to free the build folders of a worktree.
type freedWorktree struct {
	clean   *proto.CleanOutcome
	folders git.BuildFolders
}

// freeBuildFolders deletes the build folders of one repo's worktree, as git.FreeBuildFolders
// decides (workspace spec, section 5, "Freeing build folders"). It is refused while an agent may be
// in it, and for a folder that is not the session's own worktree.
func (d *driver) freeBuildFolders(sessionRepoID string) (freedWorktree, error) {
	var freed freedWorktree
	repo, clone, err := d.ownWorktree(sessionRepoID)
	if err != nil || !hasWorktree(&repo) {
		return freed, err
	}
	d.m.sizes.Forget(repo.Path)
	if clone.Clean != nil {
		freed.clean = new(d.clean(&repo, *clone.Clean))
	}
	if freed.folders, err = git.FreeBuildFolders(d.ctx, repo.Path); err != nil {
		// A git failure is this worktree's, not the driver's: said as a refusal.
		return freedWorktree{}, conflict("%s: %v", repo.Name, err)
	}
	return freed, nil
}

// clean runs a repo's clean command in its worktree. Its failure is logged and recorded, never the
// job's: the folder rule runs after it all the same.
func (d *driver) clean(repo *proto.SessionRepo, command string) proto.CleanOutcome {
	outcome := proto.CleanOutcome{Command: command, End: proto.CleanEndSucceeded, ChangedTracked: []string{}}
	ran, err := git.RunClean(d.ctx, repo.Path, command, d.m.config.CleanLimit)
	if err != nil {
		slog.Warn("the clean command could not run", "repo", repo.Name, "err", err)
		outcome.End, outcome.Detail = proto.CleanEndFailed, new(err.Error())
		return outcome
	}
	if ran.ChangedTracked != nil {
		outcome.ChangedTracked = ran.ChangedTracked
	}
	switch {
	case ran.Succeeded():
		return outcome
	case ran.End == git.Exited:
		outcome.End, outcome.Detail = proto.CleanEndFailed, new(ran.Status.String())
	default:
		outcome.End = proto.CleanEndTimedOut
	}
	slog.Warn("the clean command did not succeed", "repo", repo.Name, "end", outcome.End, "output", ran.Output)
	return outcome
}

// restoreMissing brings back every worktree of the session that is not on disk.
func (d *driver) restoreMissing() error {
	for _, repo := range slices.Clone(d.repos) {
		if repo.Mode != proto.RepoModeWrite || repo.Branch == nil || exists(repo.Path) {
			continue
		}
		if _, err := d.restoreWorktree(repo.ID, true); err != nil {
			return err
		}
	}
	return nil
}

// liveTail is what a running setup printed since it was last recorded, its last liveCap bytes.
type liveTail []byte

func (t *liveTail) push(printed []byte) {
	all := append(*t, printed...)
	*t = all[max(len(all)-liveCap, 0):]
}

func (t *liveTail) take() string {
	said := strings.ToValidUTF8(string(*t), "\uFFFD")
	*t = nil
	return said
}
