package manager

import (
	"path/filepath"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/core/workspace"
	"calin/internal/git"
	"calin/internal/proto"
)

func (s *settled) deleteBranch(tip string, remoteTip *string) (git.RemoteDeletion, error) {
	return ask(s.ctx, s.m, s.id, func(d *driver) (git.RemoteDeletion, error) {
		return d.deleteBranch(s.repo.ID, tip, remoteTip)
	})
}

func (s *settled) freeBuildFolders() (freedWorktree, error) {
	return ask(s.ctx, s.m, s.id, func(d *driver) (freedWorktree, error) { return d.freeBuildFolders(s.repo.ID) })
}

// onDriver changes what the session's driver knows of its repo.
func (s *settled) onDriver(change func(*proto.SessionRepo)) {
	s.t.Helper()
	check(s.t, s.m.tell(s.ctx, s.id, func(d *driver) error {
		change(&d.repos[0])
		return nil
	}))
}

func (s *settled) hasBranch(repo string) bool {
	s.t.Helper()
	return runGit(s.t, repo, "branch", "--list", *s.repo.Branch) != ""
}

// withOrigin gives the clone an origin that has the session's branch, and gives the origin's path.
func (s *settled) withOrigin() string {
	s.t.Helper()
	origin := s.t.TempDir()
	runGit(s.t, origin, "init", "-q", "--bare", "-b", "main")
	runGit(s.t, s.clone, "remote", "add", "origin", origin)
	runGit(s.t, s.clone, "push", "-q", "origin", "main", *s.repo.Branch)
	return origin
}

func TestPreparationKeepsTheWorktreeInReview(t *testing.T) {
	s := startSettled(t)
	err := s.m.tell(s.ctx, s.id, func(d *driver) error {
		d.preparation = &preparation{}
		defer func() { d.preparation = nil }()
		return d.removeWorktree(s.repo.ID, workspace.Unsaved{}, false)
	})
	refused(t, err, core.Conflict, "the session is working in its worktrees: wait until it is done")
}

func TestABranchIsDeletedAtTheConfirmedCommitOnceItsWorktreeIsGone(t *testing.T) {
	s := startSettled(t)
	writeFile(t, s.repo.Path, "notes.md", "draft\n")
	commitAll(t, s.repo.Path, "notes")
	tip := runGit(t, s.repo.Path, "rev-parse", "HEAD")
	before := s.headOf(s.id)

	_, err := s.deleteBranch(tip, nil)
	refused(t, err, core.Conflict, "the worktree of api is still there")
	equal(t, s.remove(true, false), "")
	// Only at the commit the user confirmed.
	_, err = s.deleteBranch(*s.repo.BaseRef, nil)
	refused(t, err, core.Conflict, "")
	_, err = ask(s.ctx, s.m, s.id, func(d *driver) (git.RemoteDeletion, error) { return d.deleteBranch("nope", tip, nil) })
	refused(t, err, core.Missing, "this session has no repo nope")
	equal(t, s.hasBranch(s.clone), true)
	wantLabels(t, s.after(s.id, before), "worktree_removed")

	remote, err := s.deleteBranch(tip, nil)
	check(t, err)
	equal(t, remote, git.RemoteDeletion{})
	equal(t, s.hasBranch(s.clone), false)
	events := s.after(s.id, before)
	wantLabels(t, events, "worktree_removed", "branch_deleted:"+*s.repo.Branch)
	equal(t, events[1].Body, proto.EventBody(&proto.EventBranchDeleted{
		SessionRepoID: s.repo.ID, Branch: *s.repo.Branch, Tip: tip, Local: true, Remote: false,
	}))
	// Without its branch the worktree cannot come back on the user's word alone.
	_, err = s.m.RestoreWorktree(s.ctx, s.id, s.repo.ID)
	refused(t, err, core.Conflict, "the branch "+*s.repo.Branch+" is gone: the worktree cannot come back")
}

func TestABranchIsDeletedOnOriginTooAndARefusalThereKeepsNothingBackHere(t *testing.T) {
	for _, refuses := range []bool{false, true} {
		s := startSettled(t)
		origin := s.withOrigin()
		if refuses {
			runGit(t, origin, "config", "receive.denyDeletes", "true")
		}
		tip := *s.repo.BaseRef
		equal(t, s.remove(true, false), "")
		before := s.headOf(s.id)

		remote, err := s.deleteBranch(tip, &tip)
		check(t, err)
		if refuses {
			equal(t, remote.State, git.RemoteRefused)
			equal(t, remote.Reason != "", true)
		} else {
			equal(t, remote, git.RemoteDeletion{State: git.RemoteDeleted})
		}
		equal(t, s.hasBranch(origin), refuses)
		equal(t, s.hasBranch(s.clone), false)
		events := s.after(s.id, before)
		equal(t, len(events), 1)
		equal(t, events[0].Body, proto.EventBody(&proto.EventBranchDeleted{
			SessionRepoID: s.repo.ID, Branch: *s.repo.Branch, Tip: tip, Local: true, Remote: !refuses,
		}))
	}
}

func TestABranchIsKeptWhileItsSessionWorksAndWhenCalinDidNotMakeIt(t *testing.T) {
	s := startSettled(t)
	tip := *s.repo.BaseRef
	equal(t, s.remove(true, false), "")
	runGit(t, s.clone, "branch", "theirs")
	before := s.headOf(s.id)
	ours := s.repo.Branch
	s.onDriver(func(repo *proto.SessionRepo) { repo.Branch = new("theirs") })
	_, err := s.deleteBranch(tip, nil)
	refused(t, err, core.Conflict, "theirs is not a branch Calin created for this task")
	s.onDriver(func(repo *proto.SessionRepo) { repo.Branch, repo.Mode = ours, proto.RepoModeLive })
	_, err = s.deleteBranch(tip, nil)
	refused(t, err, core.Conflict, "api is not attached with a worktree of its own")
	s.onDriver(func(repo *proto.SessionRepo) { repo.Mode = proto.RepoModeWrite })
	equal(t, s.headOf(s.id), before)

	s.send(s.id, "go on")
	s.agent.input(t)
	_, err = s.deleteBranch(tip, nil)
	refused(t, err, core.Conflict, "the session is running: stop it or let it finish first")
	equal(t, s.hasBranch(s.clone), true)
	equal(t, runGit(t, s.clone, "branch", "--list", "theirs") != "", true)
}

// built is what a build and an install leave in a worktree, beside a secret and work of the user's.
func built(t *testing.T, worktree string) {
	t.Helper()
	writeFile(t, worktree, ".gitignore", "target/\nnode_modules/\n.env\n")
	writeFile(t, worktree, "target/CACHEDIR.TAG", "Signature: 8a477f597d28d172789f06886806bc55\n")
	writeFile(t, worktree, "target/debug/app", "binary")
	writeFile(t, worktree, "node_modules/left-pad/index.js", "x")
	writeFile(t, worktree, ".env", "TOKEN=1\n")
	writeFile(t, worktree, "notes/todo.md", "not ignored\n")
}

// wantFreed checks that the build folders are gone and nothing else is.
func (s *settled) wantFreed(freed freedWorktree) {
	s.t.Helper()
	var paths []string
	for _, folder := range freed.folders.Freed {
		paths = append(paths, folder.Path)
		equal(s.t, folder.Bytes > 0, true)
	}
	equal(s.t, paths, []string{"node_modules", "target"})
	equal(s.t, len(freed.folders.Kept), 0)
	for name, stays := range map[string]bool{"target": false, "node_modules": false, ".env": true, "notes/todo.md": true, ".gitignore": true} {
		equal(s.t, exists(filepath.Join(s.repo.Path, name)), stays)
	}
}

func TestBuildFoldersAreFreedAfterTheReposCleanCommand(t *testing.T) {
	for _, one := range []struct {
		command string
		want    proto.CleanOutcome
	}{
		{"echo cleaned > cleaned.txt && rm README.md", proto.CleanOutcome{End: proto.CleanEndSucceeded, ChangedTracked: []string{"README.md"}}},
		{"echo no >&2; exit 3", proto.CleanOutcome{End: proto.CleanEndFailed, Detail: new("exit status: 3"), ChangedTracked: []string{}}},
		{"sleep 30", proto.CleanOutcome{End: proto.CleanEndTimedOut, ChangedTracked: []string{}}},
	} {
		f, api := declaring(t, "{ clean: '"+one.command+"' }", func(config *Config) {
			config.CleanLimit = patience
			if one.want.End == proto.CleanEndTimedOut {
				config.CleanLimit = 200 * time.Millisecond
			}
		})
		s := f.settledOn(api)
		built(t, s.repo.Path)
		before := s.headOf(s.id)
		freed, err := s.freeBuildFolders()
		check(t, err)
		one.want.Command = one.command
		equal(t, freed.clean, &one.want)
		s.wantFreed(freed)
		// Ran in the worktree, and nothing it deleted was put back.
		succeeded := one.want.End == proto.CleanEndSucceeded
		equal(t, exists(filepath.Join(s.repo.Path, "cleaned.txt")), succeeded)
		equal(t, exists(filepath.Join(s.repo.Path, "README.md")), !succeeded)
		// The caller records it, once for the whole task.
		equal(t, s.headOf(s.id), before)
	}
}

func TestBuildFoldersAreFreedOnlyInAWorktreeOfTheSessionAtRest(t *testing.T) {
	s := startSettled(t)
	built(t, s.repo.Path)
	s.send(s.id, "go on")
	s.agent.input(t)
	_, err := s.freeBuildFolders()
	refused(t, err, core.Conflict, "the session is running: stop it or let it finish first")
	s.settleTurn(s.agent)

	elsewhere := gitRepo(t, t.TempDir(), "elsewhere")
	built(t, elsewhere)
	s.onDriver(func(repo *proto.SessionRepo) { repo.Path = elsewhere })
	_, err = s.freeBuildFolders()
	refused(t, err, core.Conflict, "the worktree of api is not a folder of this session")
	equal(t, exists(filepath.Join(elsewhere, "target/debug/app")), true)
	s.onDriver(func(repo *proto.SessionRepo) { repo.Path = s.repo.Path })
	equal(t, exists(filepath.Join(s.repo.Path, "target/debug/app")), true)

	// Without a clean command the folders go all the same.
	freed, err := s.freeBuildFolders()
	check(t, err)
	equal(t, freed.clean, (*proto.CleanOutcome)(nil))
	s.wantFreed(freed)

	// Nothing to free where there is no worktree any more.
	equal(t, s.remove(true, false), "")
	freed, err = s.freeBuildFolders()
	check(t, err)
	equal(t, freed.clean == nil && len(freed.folders.Freed)+len(freed.folders.Kept) == 0, true)
}
