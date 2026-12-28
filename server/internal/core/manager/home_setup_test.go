package manager

import (
	"os"
	"path/filepath"
	"testing"

	"calin/internal/core"
	"calin/internal/proto"
)

func TestHomeSetupAndSelectedRepos(t *testing.T) {
	f := newFixture(t)
	parent := t.TempDir()
	path := filepath.Join(parent, "home")
	api := gitRepo(t, parent, "api")
	_, err := f.m.HomeTerminalDir()
	refused(t, err, core.Conflict, "no home repo is set: set one up in Settings first")
	initial, err := f.m.HomeStatus(f.ctx)
	check(t, err)
	equal(t, initial, proto.HomeStatus{})
	preview, err := f.m.PreviewHome(path)
	check(t, err)
	equal(t, exists(path), false)
	setup, err := f.m.SetUpHome(f.ctx, path)
	check(t, err)
	equal(t, setup.Created, preview.Create)
	equal(t, setup.Initialized, true)
	home, err := f.m.HomeTerminalDir()
	check(t, err)
	equal(t, *setup.Settings.HomeRepo, home)
	listing, err := f.m.ListFolders(&parent, false)
	check(t, err)
	equal(t, listing.Folders, []proto.FolderEntry{{Name: "api", Git: true}, {Name: "home", Git: true}})
	scan, err := f.m.ScanFolder(f.ctx, parent)
	check(t, err)
	equal(t, scan.Repos, []proto.FoundRepo{{Name: "api", Path: api}})
	_, err = f.m.AddRepos(f.ctx, proto.AddReposRequest{Folder: parent, Paths: []string{api, home}})
	refused(t, err, core.Invalid, home+" is not a git clone directly under the scanned folder.")
	request := proto.AddReposRequest{Folder: parent, Paths: []string{api}}
	added, err := f.m.AddRepos(f.ctx, request)
	check(t, err)
	equal(t, added, proto.AddedRepos{Added: []string{"api"}, Status: proto.HomeStatus{HomeRepo: &home, ReposFileUncommitted: true}})
	again, err := f.m.AddRepos(f.ctx, request)
	check(t, err)
	equal(t, len(again.Added), 0)
	equal(t, f.m.Settings().ScanRoots, []string{scan.Path})
	runGit(t, home, "config", "user.name", "Test")
	runGit(t, home, "config", "user.email", "test@calin.invalid")
	runGit(t, home, "add", "README.md")
	result, err := f.m.CommitHomeRepos(f.ctx)
	check(t, err)
	equal(t, *result.Commit, runGit(t, home, "rev-parse", "HEAD"))
	equal(t, result.Status, proto.HomeStatus{HomeRepo: &home})
	equal(t, runGit(t, home, "log", "-1", "--format=%s"), "chore(home): add repos")
	equal(t, runGit(t, home, "diff", "--cached", "--name-only"), "README.md")
	unchanged, err := f.m.CommitHomeRepos(f.ctx)
	check(t, err)
	equal(t, unchanged.Commit, (*string)(nil))
	check(t, os.Rename(home, home+"-moved"))
	_, err = f.m.HomeTerminalDir()
	refused(t, err, core.Missing, "the home repo "+home+" is not a folder any more")
}
