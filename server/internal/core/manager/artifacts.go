package manager

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

// maxArtifactBytes is the largest artifact the server sends.
const maxArtifactBytes = 25 << 20

// artifactRoot is a folder a session's artifacts are looked for in: one of its repos, or its work
// folder, where one folder is for the user.
type artifactRoot struct {
	repo       *proto.SessionRepo
	dir        string
	userFolder *string
}

func keepMostRecent(found []proto.Artifact) []proto.Artifact {
	return git.KeepMostRecent(found, func(one proto.Artifact) (bool, int64, string) {
		return one.ForUser, one.Modified, one.Path
	})
}

// Artifacts are those of the session and of every session it dispatched, newest first (design spec,
// "Artifacts"): what they produced, found on disk in each session's work directories.
func (m *Manager) Artifacts(ctx context.Context, sessionID string) ([]proto.Artifact, error) {
	detail, err := m.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	below, err := m.descendants(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	found := []proto.Artifact{}
	for _, session := range slices.Concat([]proto.Session{detail.Session}, below) {
		detail, err := m.Get(ctx, session.ID)
		if err != nil {
			return nil, err
		}
		found = append(found, m.sessionArtifacts(ctx, detail)...)
	}
	return keepMostRecent(found), ctx.Err()
}

// ArtifactFile is the bytes of one artifact and its `Content-Type`. No sessionRepoID means the
// session's work folder. Only a file of an artifact kind inside the session's own directories is
// ever read.
func (m *Manager) ArtifactFile(ctx context.Context, sessionID string, sessionRepoID *string, path string) (string, []byte, error) {
	dir, err := m.workRoot(ctx, sessionID, sessionRepoID)
	if err != nil {
		return "", nil, err
	}
	contentType, known := proto.ArtifactContentType(path)
	if !known {
		return "", nil, invalid("%s is not an artifact", path)
	}
	if sessionRepoID == nil && isLink(dir) {
		return "", nil, conflict("%s is a link", dir)
	}
	data, err := git.ReadArtifact(dir, path, maxArtifactBytes)
	return contentType, data, core.GitFailure(err)
}

func isLink(path string) bool {
	found, err := os.Lstat(path)
	return err == nil && found.Mode()&os.ModeSymlink != 0
}

// workRoot is the directory of a repo of the session, or its work folder.
func (m *Manager) workRoot(ctx context.Context, sessionID string, sessionRepoID *string) (string, error) {
	detail, err := m.Get(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if sessionRepoID == nil {
		return m.store.Home().WorkDir(sessionID), nil
	}
	at := slices.IndexFunc(detail.Repos, func(repo proto.SessionRepo) bool { return repo.ID == *sessionRepoID })
	if at < 0 {
		return "", missing("session %s has no repo %s", sessionID, *sessionRepoID)
	}
	// The list skips a repo attached `read`, so the file route must too.
	if repo := detail.Repos[at]; repo.Mode == proto.RepoModeRead {
		return "", conflict("%s is attached read-only", repo.Name)
	}
	return detail.Repos[at].Path, nil
}

func (m *Manager) sessionArtifacts(ctx context.Context, detail *proto.SessionDetail) []proto.Artifact {
	home, session := m.store.Home(), &detail.Session
	var roots []artifactRoot
	for _, repo := range detail.Repos {
		// A repo attached `read` is not the session's to change.
		if repo.Mode != proto.RepoModeRead {
			roots = append(roots, artifactRoot{repo: &repo, dir: repo.Path})
		}
	}
	userFolder := filepath.Base(home.ArtifactsDir(session.ID))
	roots = append(roots, artifactRoot{dir: home.WorkDir(session.ID), userFolder: &userFolder})
	var found []proto.Artifact
	for _, root := range roots {
		// A deleted worktree or an unused work folder has nothing to show.
		if at, err := os.Stat(root.dir); err != nil || !at.IsDir() || root.repo == nil && isLink(root.dir) {
			continue
		}
		files, err := git.FindArtifacts(ctx, root.dir, root.userFolder, session.CreatedAt)
		if err != nil {
			slog.Warn("no artifacts listed", "session", session.ID, "dir", root.dir, "err", err)
			continue
		}
		for _, file := range files {
			found = append(found, artifactOf(session, root.repo, file))
		}
	}
	return keepMostRecent(found)
}

func artifactOf(session *proto.Session, repo *proto.SessionRepo, file git.FoundArtifact) proto.Artifact {
	artifact := proto.Artifact{
		SessionID:    session.ID,
		SessionTitle: session.Title,
		Path:         file.Path,
		Kind:         file.Kind,
		Size:         file.Size,
		Modified:     file.Modified,
		ForUser:      file.ForUser,
	}
	if repo != nil {
		artifact.SessionRepoID, artifact.Repo = &repo.ID, &repo.Name
	}
	return artifact
}
