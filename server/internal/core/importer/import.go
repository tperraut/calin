package importer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/files"
	"calin/internal/text"
)

type Options struct {
	OverwriteSettings bool
}

type Report struct {
	Copied, Updated, Unchanged, Skipped int
	Links, Checkouts                    int
	Unreadable                          int
	Details                             []string
}

func (r Report) String() string {
	summary := fmt.Sprintf("Sessions: %d copied, %d updated, %d unchanged, %d skipped", r.Copied, r.Updated, r.Unchanged, r.Skipped)
	if r.Links+r.Checkouts > 0 {
		summary += fmt.Sprintf("\nSkipped %d links and %d git checkout(s)", r.Links, r.Checkouts)
	}
	return strings.Join(append([]string{summary}, r.Details...), "\n")
}
func (r *Report) note(message string) { r.Details = append(r.Details, message) }

type job struct {
	source, target, stage core.Home
	root                  sourceDir
	report                Report
	repos                 store.RepoIDs
	rename                func(string, string) error
	invalidate            func(string) error
}

func Run(ctx context.Context, source, target core.Home, options Options) (Report, error) {
	return runWithRename(ctx, source, target, options, os.Rename)
}

func runWithRename(ctx context.Context, source, target core.Home, options Options, rename func(string, string) error) (Report, error) {
	source, target, err := homesForImport(source, target)
	if err != nil {
		return Report{}, err
	}
	root, err := os.Open(source.Root())
	if err != nil {
		return Report{}, err
	}
	defer root.Close()
	if err := checkTarget(target); err != nil {
		return Report{}, err
	}
	j := job{source: source, target: target, root: sourceDir{root}, rename: rename}
	err = store.Import(target, func(invalidate func(string) error) error {
		j.invalidate = invalidate
		if err := ctx.Err(); err != nil {
			return err
		}
		dir, err := os.OpenRoot(target.Root())
		if err != nil {
			return err
		}
		defer dir.Close()
		tmp, err := os.MkdirTemp(target.Root(), ".import-")
		if err != nil {
			return err
		}
		defer files.RemoveFolder(dir, filepath.Base(tmp))
		j.stage = core.NewHome(tmp)
		if err := j.configure(options); err != nil {
			return err
		}
		return j.sessions(ctx)
	})
	return j.report, err
}

func (j *job) sessions(ctx context.Context) error {
	sessions, err := j.root.open(filepath.Base(j.source.SessionsDir()), true)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer sessions.Close()
	entries, err := sessions.ReadDir(-1)
	if err != nil {
		return err
	}
	return j.copySessions(ctx, sourceDir{sessions}, entries)
}

func (j *job) copySessions(ctx context.Context, sessions sourceDir, entries []os.DirEntry) error {
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := entry.Name()
		if !core.IsULID(id) || !entry.IsDir() {
			continue
		}
		dir, err := sessions.open(id, true)
		if err != nil {
			j.report.record(id, "session folder: "+text.OSError(err))
			continue
		}
		before := j.report.Unreadable
		reason, err := j.session(ctx, sourceDir{dir}, id)
		dir.Close()
		if failedSource(err) {
			reason += ": " + text.OSError(err)
		} else if err != nil {
			return fmt.Errorf("session %s: %w", id, err)
		}
		j.report.record(id, reason)
		j.report.unreadable(id, j.report.Unreadable-before)
	}
	return nil
}

func (r *Report) record(id, reason string) {
	switch reason {
	case "copied":
		r.Copied++
	case "updated":
		r.Updated++
	case "unchanged":
		r.Unchanged++
	default:
		r.Skipped++
		r.note(id + " skipped: " + reason)
	}
}

func (r *Report) unreadable(id string, n int) {
	if n == 1 {
		r.note(id + " 1 file could not be read")
	} else if n > 1 {
		r.note(fmt.Sprintf("%s %d files could not be read", id, n))
	}
}
