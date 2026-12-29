package workspace

import (
	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	MaxFileBytes = 1 << 20
	MaxEditBytes = 5 << 20
)

type Session struct {
	Detail    *proto.SessionDetail
	ClonePath func(repoID string) *string
	SeenPulls func(repoID string) []proto.WorkPullRequest
	// Refuse is asked where a save would land, before anything is written.
	Refuse func(path string) error
}

func (s Session) imported() bool {
	return s.Detail.Session.Imported != nil && *s.Detail.Session.Imported
}

func (s Session) Repo(id string) (proto.SessionRepo, error) {
	for _, r := range s.Detail.Repos {
		if r.ID == id {
			return r, nil
		}
	}
	return proto.SessionRepo{}, core.Errorf(core.Missing, "session %s has no repo %s", s.Detail.Session.ID, id)
}
func (s Session) Tree(ctx context.Context, id, path string) ([]proto.TreeEntry, error) {
	r, e := s.Repo(id)
	if e != nil {
		return nil, e
	}
	list, err := git.ListDir(ctx, r.Path, path)
	return list, core.GitFailure(err)
}
func (s Session) ReadFile(id, path string) (proto.FileContent, error) {
	r, e := s.Repo(id)
	if e != nil {
		return proto.FileContent{}, e
	}
	v, err := git.ReadFile(r.Path, path, MaxEditBytes)
	return v, core.GitFailure(err)
}

type UserSave func(proto.SessionRepo, func() (proto.FileContent, error)) (proto.FileContent, error)

func (s Session) WriteFile(id, path string, request proto.WriteFileRequest, record func(proto.EventFileChanged) error, track UserSave) (proto.FileContent, error) {
	if s.imported() {
		return proto.FileContent{}, core.ReadOnlyImport()
	}
	r, e := s.Repo(id)
	if e != nil {
		return proto.FileContent{}, e
	}
	if r.Mode == proto.RepoModeRead {
		return proto.FileContent{}, core.Errorf(core.Conflict, "%s is attached read-only", r.Name)
	}
	if len(request.Text) > MaxEditBytes {
		return proto.FileContent{}, core.Errorf(core.Invalid, "the text is larger than 5 MB, the most the editor saves")
	}
	save := func() (proto.FileContent, error) {
		target, e := git.ResolvePath(r.Path, path)
		if e != nil {
			return proto.FileContent{}, core.GitFailure(e)
		}
		if s.Refuse != nil {
			if e := s.Refuse(target); e != nil {
				return proto.FileContent{}, e
			}
		}
		content, e := git.WriteFile(r.Path, path, request.Text, request.ExpectedHash)
		if e != nil {
			return proto.FileContent{}, core.GitFailure(e)
		}
		op := proto.FileOpCreate
		if request.ExpectedHash != nil {
			op = proto.FileOpEdit
		}
		if e = record(proto.EventFileChanged{SessionRepoID: &r.ID, Path: content.Path, Op: op}); e != nil {
			return proto.FileContent{}, e
		}
		return content, nil
	}
	if track != nil {
		return track(r, save)
	}
	return save()
}
func (s Session) TerminalDir(home core.Home, id *string) (string, error) {
	if s.imported() {
		return "", core.ReadOnlyImport()
	}
	if id != nil {
		repo, e := s.Repo(*id)
		return repo.Path, e
	}
	return WorkingDirectory(home.WorkDir(s.Detail.Session.ID), s.Detail.Repos)
}
func Primary(repos []proto.SessionRepo) *proto.SessionRepo {
	for i, r := range repos {
		if r.Primary {
			return &repos[i]
		}
	}
	return nil
}
func WorkingDirectory(work string, repos []proto.SessionRepo) (string, error) {
	if p := Primary(repos); p != nil {
		return p.Path, nil
	}
	return work, core.Storage(os.MkdirAll(work, 0777))
}
func MakeArtifactsDir(dir string) (string, error) {
	for _, p := range []string{dir, filepath.Dir(dir)} {
		if info, e := os.Lstat(p); e == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", core.Errorf(core.Conflict, "%s is a link", p)
		}
	}
	return dir, core.Storage(os.MkdirAll(dir, 0777))
}
func components(path string) []string {
	var parts []string
	if filepath.IsAbs(path) {
		parts = append(parts, "")
	}
	for part := range strings.SplitSeq(path, "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	return parts
}
func Locate(repos []proto.SessionRepo, location string) (*string, string) {
	path := components(location)
	var id *string
	depth := 0
	for _, repo := range repos {
		root := components(repo.Path)
		if len(root) > depth && len(root) < len(path) && slices.Equal(root, path[:len(root)]) {
			id = &repo.ID
			depth = len(root)
		}
	}
	if id == nil {
		return nil, location
	}
	return id, strings.Join(path[depth:], "/")
}
