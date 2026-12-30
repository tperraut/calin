package manager

import (
	"os"
	"path/filepath"
	"testing"

	"calin/internal/proto"
)

func settledTree(t *testing.T) (*tree, string) {
	t.Helper()
	f := newTree(t)
	child := f.dispatch("Build it")
	child.endLastTurn()
	f.untilLabel(f.root.id, 0, "message_received:report")
	f.root.endTurn()
	f.root.message()
	f.root.endLastTurn()
	return f, child.id
}

func (f *fixture) declareAPI(entry string) string {
	f.t.Helper()
	home := gitRepo(f.t, f.t.TempDir(), "home")
	writeFile(f.t, home, ".calin/repos.yaml", "repos:\n  api: "+entry+"\n")
	f.configure(proto.Settings{HomeRepo: &home})
	return home
}

func (f *tree) archiveBuilt(child string) []*proto.EventBuildFoldersFreed {
	f.t.Helper()
	id := f.root.id
	before := f.head(id)
	check(f.t, f.m.SetArchived(f.ctx, id, true))
	f.root.obeyStop(f.t)
	first := f.untilLabel(id, before, "build_folders_freed")
	second := f.untilLabel(id, first[len(first)-1].Seq, "build_folders_freed")
	events := append(first, second...)
	wantLabels(f.t, events, "session_archived:true", "session_status:done", "agent_status:done", "build_folders_freed", "build_folders_freed")
	freed := bodiesOf[*proto.EventBuildFoldersFreed](events)
	for i, session := range []string{id, child} {
		equal(f.t, freed[i].WorktreeSessionID, session)
		equal(f.t, freed[i].RepoName, "api")
		equal(f.t, freed[i].SessionRepoID, f.get(session).Repos[0].ID)
	}
	return freed
}

func TestArchivingCleansFirstAndReportsChangedTrackedFiles(t *testing.T) {
	f, child := settledTree(t)
	paths := []string{f.get(f.root.id).Repos[0].Path, f.get(child).Repos[0].Path}
	for _, path := range paths {
		built(t, path)
	}
	const command = "test -d target && echo cleaned > cleaned.txt && rm README.md"
	f.declareAPI(`{ clean: "` + command + `" }`)
	for i, ev := range f.archiveBuilt(child) {
		equal(t, ev.Clean, &proto.CleanOutcome{Command: command, End: proto.CleanEndSucceeded, ChangedTracked: []string{"README.md"}})
		equal(t, ev.Folders, []string{"node_modules", "target"})
		for name, stays := range map[string]bool{"cleaned.txt": true, "README.md": false, "target": false, ".env": true} {
			equal(t, exists(filepath.Join(paths[i], name)), stays)
		}
	}
}

func TestFailingCleanStillFreesFolders(t *testing.T) {
	f, child := settledTree(t)
	path := f.get(f.root.id).Repos[0].Path
	built(t, path)
	f.declareAPI(`{ clean: "echo no >&2; exit 3" }`)
	freed := f.archiveBuilt(child)
	for _, ev := range freed {
		equal(t, ev.Clean, &proto.CleanOutcome{Command: "echo no >&2; exit 3", End: proto.CleanEndFailed, Detail: new("exit status: 3"), ChangedTracked: []string{}})
	}
	equal(t, freed[0].Folders, []string{"node_modules", "target"})
	equal(t, freed[1].Folders, []string{})
	equal(t, exists(filepath.Join(path, "target")), false)
}

func TestArchiveFreesWholeTreeAndUnarchiveRunsSetup(t *testing.T) {
	f, child := settledTree(t)
	ids := []string{f.root.id, child}
	for _, id := range ids {
		built(t, f.get(id).Repos[0].Path)
	}
	f.declareAPI(`{ setup: "echo again > setup.txt" }`)
	before := map[string]uint64{}
	for i, ev := range f.archiveBuilt(child) {
		equal(t, ev.Folders, []string{"node_modules", "target"})
		equal(t, ev.Bytes > 0, true)
		equal(t, ev.Clean, (*proto.CleanOutcome)(nil))
		path := f.get(ids[i]).Repos[0].Path
		for name, stays := range map[string]bool{"node_modules": false, "target": false, ".env": true, "notes/todo.md": true, ".gitignore": true, "README.md": true} {
			equal(t, exists(filepath.Join(path, name)), stays)
		}
		before[ids[i]] = f.head(ids[i])
	}
	check(t, f.m.SetArchived(f.ctx, f.root.id, false))
	for _, id := range ids {
		f.untilLabel(id, before[id], "item_completed")
		data, err := os.ReadFile(filepath.Join(f.get(id).Repos[0].Path, "setup.txt"))
		check(t, err)
		equal(t, string(data), "again\n")
	}
}

func TestOpenTerminalOrUnarchivedKeepsBuildFolders(t *testing.T) {
	f, child := settledTree(t)
	paths := []string{f.get(f.root.id).Repos[0].Path, f.get(child).Repos[0].Path}
	for _, path := range paths {
		built(t, path)
	}
	f.declareAPI(`{ clean: "touch cleaned.txt" }`)
	check(t, f.m.freeBuildFolders(f.ctx, f.root.id))
	f.m.SetTerminalCheck(func(string) bool { return true })
	check(t, f.m.SetArchived(f.ctx, f.root.id, true))
	check(t, f.m.freeBuildFolders(f.ctx, f.root.id))
	for _, path := range paths {
		for name, stays := range map[string]bool{"target/debug/app": true, "node_modules/left-pad/index.js": true, "cleaned.txt": false} {
			equal(t, exists(filepath.Join(path, name)), stays)
		}
	}
	equal(t, len(bodiesOf[*proto.EventBuildFoldersFreed](f.log(f.root.id))), 0)
}

func TestBuildFoldersSkipImportedArchive(t *testing.T) {
	f, child := settledTree(t)
	root := f.root.id
	path := f.get(child).Repos[0].Path
	built(t, path)
	f.append(root, &proto.EventSessionArchived{Archived: true})
	writeFile(t, f.m.store.Home().SessionDir(root), "imported.json", "{}")
	check(t, f.m.freeBuildFolders(f.ctx, root))
	equal(t, exists(filepath.Join(path, "target/debug/app")), true)
}

func TestArchiveLeavesFolderSharedWithImportedTask(t *testing.T) {
	s := startSettled(t)
	other := s.session("other", "mock")
	s.until(other, 0, proto.SessionStatusReview)
	borrowed := s.repo
	borrowed.ID, borrowed.SessionID, borrowed.Primary = "borrowed", other, false
	borrowed.Mode, borrowed.Branch = proto.RepoModeLive, nil
	s.append(other, &proto.EventRepoAttached{Repo: borrowed})
	s.append(s.id, &proto.EventSessionArchived{Archived: true})
	s.shutdown()
	writeFile(t, s.m.store.Home().SessionDir(other), "imported.json", "{}")
	f := s.restart(options{})
	built(t, s.repo.Path)
	check(t, f.m.freeBuildFolders(f.ctx, s.id))
	equal(t, exists(filepath.Join(s.repo.Path, "target/debug/app")), true)
}
