package importer

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func (j *job) extras(ctx context.Context, src sourceDir, id string, update bool) (int, error) {
	attachments := filepath.Base(j.source.AttachmentsDir(id))
	n, err := j.tree(ctx, src, attachments, j.stage.AttachmentsDir(id), j.target.AttachmentsDir(id), update)
	if err != nil {
		return 0, err
	}
	work, err := src.open(filepath.Base(j.source.WorkDir(id)), true)
	if skippedDir(err) {
		return n, nil
	}
	if err != nil {
		return 0, err
	}
	defer work.Close()
	if update {
		if err := safeTarget(j.target.WorkDir(id), true); err != nil {
			return 0, err
		}
	}
	artifacts := filepath.Base(j.source.ArtifactsDir(id))
	m, err := j.tree(ctx, sourceDir{work}, artifacts, j.stage.ArtifactsDir(id), j.target.ArtifactsDir(id), update)
	return n + m, err
}

func skippedDir(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENOTDIR)
}

func (j *job) tree(ctx context.Context, parent sourceDir, name, stage, target string, update bool) (int, error) {
	f, err := parent.open(name, true)
	if skippedDir(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return 0, err
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), ".git") {
			j.report.Checkouts++
			return 0, nil
		}
	}
	if update {
		if err := safeTarget(target, true); err != nil {
			return 0, err
		}
	}

	return j.children(ctx, sourceDir{f}, entries, stage, target, update)
}

func (j *job) children(ctx context.Context, src sourceDir, entries []os.DirEntry, stage, target string, update bool) (int, error) {
	count := 0
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		name := entry.Name()
		dst := filepath.Join(target, name)
		tmp := filepath.Join(stage, name)
		var n int
		var err error
		switch {
		case entry.IsDir():
			n, err = j.tree(ctx, src, name, tmp, dst, update)
		case entry.Type().IsRegular():
			n, err = j.extra(src, name, tmp, dst, update)
		case entry.Type()&os.ModeSymlink != 0:
			j.report.Links++
		}
		if err != nil {
			return 0, err
		}
		count += n
	}
	return count, nil
}

func (j *job) extra(src sourceDir, name, tmp, dst string, update bool) (int, error) {
	if update {
		if _, err := os.Lstat(dst); err == nil {
			return 0, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
	}
	if err := copyExtra(src, name, tmp); err != nil {
		return 0, err
	}
	if update {
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return 0, err
		}
		if err := j.rename(tmp, dst); err != nil {
			return 0, err
		}
	}
	return 1, nil
}

func copyExtra(src sourceDir, name, path string) error {
	in, err := src.open(name, false)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}
