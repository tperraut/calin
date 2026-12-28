package store

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"os"

	"calin/internal/core"
	"calin/internal/proto"
)

type ImportMark struct {
	Version    int     `json:"version"`
	Source     string  `json:"source"`
	SourceID   string  `json:"source_id"`
	ImportedAt int64   `json:"imported_at"`
	Bytes      int64   `json:"bytes"`
	SHA256     string  `json:"sha256"`
	RepoIDs    RepoIDs `json:"repo_ids,omitempty"`
}

type RepoIDs map[string]string

func (ids RepoIDs) Resolve(id string) string {
	if mapped, ok := ids[id]; ok {
		return mapped
	}
	return id
}

func (ids RepoIDs) Attachments(requests []proto.AttachRepoRequest) {
	for i := range requests {
		requests[i].RepoID = ids.Resolve(requests[i].RepoID)
	}
}

func (ids RepoIDs) byRepo(values map[string]string) map[string]string {
	if len(ids) == 0 || len(values) == 0 {
		return values
	}
	out := make(map[string]string, len(values))
	for id, v := range values {
		out[ids.Resolve(id)] = v
	}
	return out
}

func (ids RepoIDs) event(e *proto.Event) {
	if len(ids) == 0 {
		return
	}
	if b, ok := e.Body.(*proto.EventRepoAttached); ok {
		b.Repo.RepoID = ids.Resolve(b.Repo.RepoID)
	}
	if b, ok := e.Body.(*proto.EventWorkLinked); ok {
		b.Link.RepoID = ids.Resolve(b.Link.RepoID)
	}
	if b, ok := e.Body.(*proto.EventWorkUnlinked); ok {
		b.Item.RepoID = ids.Resolve(b.Item.RepoID)
	}
}

func (s *Store) readImport(id string) error {
	data, err := os.ReadFile(s.home.ImportedPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return core.Storage(err)
	}
	var mark ImportMark
	if json.Unmarshal(data, &mark) != nil {
		return core.CorruptLog(id, "invalid imported.json")
	}
	s.imports[id] = mark.RepoIDs
	return s.db.exec("INSERT INTO imported VALUES (?1)", text(id))
}

func (s *Store) writable(id string) error {
	if _, err := os.Lstat(s.home.ImportedPath(id)); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return core.Storage(err)
	}
	return core.Errorf(core.Conflict, "imported sessions are read-only")
}

func ValidMeta(data []byte, id string) bool {
	session, _, err := decodeMeta(data)
	return err == nil && session.ID == id
}

func CopyLog(ctx context.Context, id string, dst io.Writer, src io.Reader) (int64, error) {
	lines := newLineReader(src)
	var size int64
	for seq := uint64(1); ; seq++ {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		line, whole, err := lines.next()
		if errors.Is(err, io.EOF) || err == nil && !whole {
			return size, nil
		}
		if err != nil {
			return 0, err
		}
		if _, err := RepoIDs(nil).parseLine(line, id, seq); err != nil {
			return 0, core.CorruptLog(id, "invalid event")
		}
		n, err := dst.Write(append(line, '\n'))
		if err != nil {
			return 0, err
		}
		size += int64(n)
	}
}
