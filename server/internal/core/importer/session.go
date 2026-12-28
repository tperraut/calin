package importer

import (
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"os"
	"path/filepath"

	"calin/internal/core"
	"calin/internal/core/store"
)

func (j *job) previous(id string) (*store.ImportMark, string, error) {
	if _, err := os.Stat(j.target.SessionDir(id)); errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	} else if err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(j.target.ImportedPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, "Go session", nil
	}
	if err != nil {
		return nil, "", err
	}
	var old store.ImportMark
	if json.Unmarshal(data, &old) != nil || old.Version != 1 || old.Source != j.source.Root() || old.SourceID != id {
		return nil, "different import origin", nil
	}
	return &old, "", nil
}

func (j *job) session(ctx context.Context, src sourceDir, id string) (string, error) {
	old, reason, err := j.previous(id)
	if reason != "" || err != nil {
		return reason, err
	}
	return j.copySession(ctx, src, id, old)
}

func (j *job) copySession(ctx context.Context, src sourceDir, id string, old *store.ImportMark) (string, error) {
	data, err := src.read(filepath.Base(j.source.MetaPath(id)))
	if err != nil {
		return "session.json", err
	}
	if !store.ValidMeta(data, id) {
		return "invalid session.json", nil
	}
	if err := os.MkdirAll(j.stage.SessionDir(id), 0700); err != nil {
		return "", err
	}
	mark, reason, err := j.log(ctx, src, id, old)
	if err != nil {
		return "events.ndjson", err
	}
	if reason != "" {
		return reason, err
	}
	if old == nil {
		if err := os.WriteFile(j.stage.MetaPath(id), data, 0600); err != nil {
			return "", err
		}
	}
	files, err := j.extras(ctx, src, id, old != nil)
	if err != nil {
		return "", err
	}
	return j.publish(id, old, mark, files)
}

func (j *job) publish(id string, old *store.ImportMark, mark store.ImportMark, files int) (string, error) {
	if old != nil && old.Bytes == mark.Bytes && maps.Equal(old.RepoIDs, mark.RepoIDs) {
		if files > 0 {
			return "updated", nil
		}
		return "unchanged", nil
	}
	if err := core.WriteJSON(j.stage.ImportedPath(id), mark); err != nil {
		return "", err
	}
	if old == nil {
		return "copied", j.rename(j.stage.SessionDir(id), j.target.SessionDir(id))
	}
	return "updated", j.update(id, old, mark)
}

func (j *job) update(id string, old *store.ImportMark, mark store.ImportMark) error {
	if !maps.Equal(old.RepoIDs, mark.RepoIDs) {
		if err := j.invalidate(id); err != nil {
			return err
		}
	}
	if old.Bytes != mark.Bytes {
		if err := j.rename(j.stage.LogPath(id), j.target.LogPath(id)); err != nil {
			return err
		}
	}
	return j.rename(j.stage.ImportedPath(id), j.target.ImportedPath(id))
}
