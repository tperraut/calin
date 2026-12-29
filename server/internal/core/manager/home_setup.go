package manager

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"calin/internal/core"
	"calin/internal/core/repos"
	"calin/internal/files"
	"calin/internal/git"
	"calin/internal/proto"
)

func (m *Manager) ListFolders(path *string, hidden bool) (proto.FolderListing, error) {
	return repos.ListFolders(path, hidden)
}

func (m *Manager) PreviewHome(path string) (proto.HomeSetupPlan, error) { return repos.Plan(path) }

func (m *Manager) SetUpHome(ctx context.Context, path string) (proto.HomeSetup, error) {
	ctx = context.WithoutCancel(ctx)
	if filepath.IsAbs(path) {
		if err := m.refusePath(ctx, path); err != nil {
			return proto.HomeSetup{}, err
		}
	}
	report, err := repos.Init(ctx, path, nil)
	if err != nil {
		return proto.HomeSetup{}, err
	}
	settings, err := m.ModifySettings(ctx, func(s *proto.Settings) { s.HomeRepo = &report.Root })
	if err != nil {
		return proto.HomeSetup{}, err
	}
	return proto.HomeSetup{Path: report.Root, Initialized: report.Initialized, Created: report.Created, Kept: report.Kept, Settings: settings}, nil
}

func (m *Manager) homeRepoPath() (string, error) {
	path := m.Settings().HomeRepo
	if path == nil {
		return "", conflict("no home repo is set: set one up in Settings first")
	}
	return *path, nil
}

// writableHome is the home repo for what changes a file in it.
func (m *Manager) writableHome(ctx context.Context) (string, error) {
	path, err := m.homeRepoPath()
	if err != nil {
		return "", err
	}
	return path, m.refusePath(context.WithoutCancel(ctx), path)
}

func (m *Manager) HomeTerminalDir() (string, error) {
	path, err := m.homeRepoPath()
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return "", missing("the home repo %s is not a folder any more", path)
	}
	return path, nil
}

func scanned(ctx context.Context, folder, home string) (proto.FolderScan, []repos.Found, error) {
	var scan proto.FolderScan
	if err := repos.Absolute(folder); err != nil {
		return scan, nil, err
	}
	root, err := files.Canonicalize(folder)
	if info, e := os.Stat(root); err != nil || e != nil || !info.IsDir() {
		return scan, nil, invalid("%s does not exist or is not a folder.", folder)
	}
	resolved, _ := files.Canonicalize(home)
	found, notes, err := repos.Scan(ctx, []string{root}, resolved)
	if err != nil {
		return scan, nil, err
	}
	var declared []repos.Declared
	if home != "" {
		if file, err := repos.ReadHomeFile(home); err == nil {
			declared = file.Repos
		}
	}
	scan = proto.FolderScan{Path: root, Notes: notes, Repos: []proto.FoundRepo{}}
	for _, repo := range found {
		scan.Repos = append(scan.Repos, proto.FoundRepo{Name: repo.Name, URL: repo.URL, Path: repo.Path, Declared: repos.IsDeclared(repo, declared)})
	}
	return scan, found, nil
}

func (m *Manager) ScanFolder(ctx context.Context, path string) (proto.FolderScan, error) {
	scan, _, err := scanned(ctx, path, orEmpty(m.Settings().HomeRepo))
	return scan, err
}

func (m *Manager) AddRepos(ctx context.Context, request proto.AddReposRequest) (proto.AddedRepos, error) {
	ctx = context.WithoutCancel(ctx)
	var result proto.AddedRepos
	home, err := m.writableHome(ctx)
	if err != nil {
		return result, err
	}
	scan, found, err := scanned(ctx, request.Folder, home)
	if err != nil {
		return result, err
	}
	chosen, err := selectedRepos(request.Paths, scan, found)
	if err != nil {
		return result, err
	}
	if len(chosen) > 0 {
		result.Added, err = repos.AddToFile(home, chosen, []string{scan.Path})
		if err != nil {
			return result, err
		}
	}
	_, err = m.ModifySettings(ctx, func(s *proto.Settings) {
		if !slices.Contains(s.ScanRoots, scan.Path) {
			s.ScanRoots = append(s.ScanRoots, scan.Path)
		}
	})
	if err != nil {
		return result, err
	}
	result.Status, err = statusOf(ctx, home)
	return result, err
}

func selectedRepos(paths []string, scan proto.FolderScan, found []repos.Found) ([]repos.Found, error) {
	for _, path := range paths {
		if !slices.ContainsFunc(found, func(r repos.Found) bool { return r.Path == path }) {
			return nil, invalid("%s is not a git clone directly under the scanned folder.", path)
		}
	}
	var chosen []repos.Found
	for i, r := range found {
		if !scan.Repos[i].Declared && slices.Contains(paths, r.Path) {
			chosen = append(chosen, r)
		}
	}
	return chosen, nil
}

func statusOf(ctx context.Context, home string) (proto.HomeStatus, error) {
	dirty, err := git.HasUncommitted(ctx, home, repos.HomeFilePath)
	if err != nil {
		return proto.HomeStatus{}, core.GitFailure(err)
	}
	return proto.HomeStatus{HomeRepo: &home, ReposFileUncommitted: dirty}, nil
}

func (m *Manager) HomeStatus(ctx context.Context) (proto.HomeStatus, error) {
	home := m.Settings().HomeRepo
	if home == nil {
		return proto.HomeStatus{}, nil
	}
	return statusOf(ctx, *home)
}

func (m *Manager) CommitHomeRepos(ctx context.Context) (proto.HomeCommit, error) {
	ctx = context.WithoutCancel(ctx)
	home, err := m.writableHome(ctx)
	if err != nil {
		return proto.HomeCommit{}, err
	}
	hash, err := git.CommitFile(ctx, home, repos.HomeFilePath, "chore(home): add repos", time.Minute)
	if err != nil {
		return proto.HomeCommit{}, core.GitFailure(err)
	}
	var result proto.HomeCommit
	if hash != "" {
		result.Commit = &hash
	}
	result.Status, err = statusOf(ctx, home)
	return result, err
}
