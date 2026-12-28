package repos

import (
	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
	"context"
	"slices"
	"strings"
)

func (r *Registry) StartClone(ctx context.Context, id string, s proto.Settings) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	v := r.get(id)
	switch {
	case v == nil:
		return core.Errorf(core.Missing, "unknown repo %s", id)
	case !v.Declared:
		return core.Errorf(core.Conflict, "%s is not declared by the home repo, so there is nothing to clone it from", v.Name)
	case v.Available:
		return core.Errorf(core.Conflict, "%s already has a clone at %s", v.Name, v.Path)
	case v.URL == nil:
		return core.Errorf(core.Conflict, "the home repo declares no url for %s", v.Name)
	case v.Cloning:
		return core.Errorf(core.Conflict, "%s is already being cloned", v.Name)
	}
	dest := v.Name
	if s.CloneRoot != nil {
		s.CloneRoot = new(*s.CloneRoot)
		if *s.CloneRoot != "" {
			dest = *s.CloneRoot + "/" + dest
		}
	}
	if s.HomeRepo != nil {
		s.HomeRepo = new(*s.HomeRepo)
	}
	s.ScanRoots = slices.Clone(s.ScanRoots)
	r.cloning[v.Name] = true
	delete(r.problems, v.Name)
	ctx = context.WithoutCancel(ctx)
	r.jobs.Go(func() {
		_, err := git.CloneRepo(ctx, *v.URL, dest)
		if err == nil {
			err = r.Refresh(ctx, s)
		} else {
			err = core.GitFailure(err)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.cloning, v.Name)
		if err != nil {
			why := err.Error()
			if _, msg, ok := strings.Cut(why, "` failed: "); ok {
				why = msg
			}
			r.problems[v.Name] = strings.TrimSpace(why)
		}
	})
	return nil
}

func (r *Registry) Wait() { r.jobs.Wait() }
