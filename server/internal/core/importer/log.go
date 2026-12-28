package importer

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"calin/internal/core"
	"calin/internal/core/store"
)

func (j *job) log(ctx context.Context, src sourceDir, id string, old *store.ImportMark) (store.ImportMark, string, error) {
	mark := store.ImportMark{Version: 1, Source: j.source.Root(), SourceID: id, ImportedAt: time.Now().UnixMilli(), RepoIDs: j.repos}
	if j.repos == nil && old != nil {
		mark.RepoIDs = old.RepoIDs
	}
	f, err := src.open(filepath.Base(j.source.LogPath(id)), false)
	if err != nil {
		return mark, "", fromSource(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return mark, "", fromSource(err)
	}
	input := io.LimitReader(sourceReader{f}, info.Size())
	if old == nil {
		return j.stageLog(ctx, input, mark, 0)
	}
	return j.extendLog(ctx, input, info.Size(), mark, old)
}

func (j *job) extendLog(ctx context.Context, input io.Reader, size int64, mark store.ImportMark, old *store.ImportMark) (store.ImportMark, string, error) {
	prev, err := os.Open(j.target.LogPath(mark.SourceID))
	if err != nil {
		return mark, "", err
	}
	defer prev.Close()
	n, match, err := prefix(prev, input, old)
	if err != nil || !match {
		return mark, "log is not a prefix", err
	}
	if n == size && n == old.Bytes {
		mark.Bytes, mark.SHA256 = n, old.SHA256
		return mark, "", nil
	}
	return j.stageLog(ctx, io.MultiReader(io.NewSectionReader(prev, 0, n), input), mark, n)
}

func prefix(prev, src io.Reader, old *store.ImportMark) (int64, bool, error) {
	hash := sha256.New()
	size, err := io.Copy(hash, prev)
	if err != nil {
		return 0, false, err
	}
	digest := fmt.Sprintf("%x", hash.Sum(nil))
	if size < old.Bytes || size == old.Bytes && digest != old.SHA256 {
		return 0, false, nil
	}
	hash.Reset()
	n, err := io.Copy(hash, io.LimitReader(src, size))
	return size, n == size && digest == fmt.Sprintf("%x", hash.Sum(nil)), err
}

func (j *job) stageLog(ctx context.Context, input io.Reader, mark store.ImportMark, prior int64) (store.ImportMark, string, error) {
	out, err := os.OpenFile(j.stage.LogPath(mark.SourceID), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return mark, "", err
	}
	defer out.Close()
	hash := sha256.New()
	mark.Bytes, err = store.CopyLog(ctx, mark.SourceID, io.MultiWriter(out, hash), input)
	if core.IsKind(err, core.Corrupt) {
		return mark, "invalid event log", nil
	}
	if err != nil {
		return mark, "", err
	}
	if mark.Bytes < prior {
		return mark, "log is not a complete prefix", nil
	}
	mark.SHA256 = fmt.Sprintf("%x", hash.Sum(nil))
	return mark, "", out.Sync()
}
