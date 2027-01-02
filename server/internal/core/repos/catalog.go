package repos

import (
	"calin/internal/git"
	"calin/internal/proto"
	"cmp"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

type catalog struct {
	HomeFile
	home  *proto.Repo
	found []clone

	branchProblems map[string]string
}

func readCatalog(ctx context.Context, s proto.Settings) catalog {
	var c catalog
	if s.HomeRepo != nil {
		h := &proto.Repo{Home: true, Path: *s.HomeRepo}
		info, err := git.InspectClone(ctx, h.Path)
		if err == nil {
			h.Available = true
			h.DefaultBranch, h.RemoteURL = info.DefaultBranch, info.RemoteURL
			c.HomeFile, err = ReadHomeFile(info.Root)
			if len(c.Skipped) > 0 {
				h.Problem = new(HomeFilePath + ": " + strings.Join(c.Skipped, "; "))
			}
		}
		if err != nil {
			h.Problem = new(err.Error())
		}
		c.home = h
	}
	roots := slices.Clone(s.ScanRoots)
	if s.CloneRoot != nil {
		roots = append(roots, *s.CloneRoot)
	}
	c.found = scan(ctx, roots)
	return c
}

func (r *Registry) Refresh(ctx context.Context, s proto.Settings) error {
	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()
	r.mu.Lock()
	snapshot := slices.Clone(r.file.Repos)
	r.mu.Unlock()
	c := readCatalog(ctx, s)
	c.applyBranches(ctx, snapshot)
	branches := readDefaultBranches(ctx, snapshot)
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.catalog = c
	// Preserve clones registered during the scan.
	maps.Copy(r.defaultBranches, branches)
	changed := false
	for _, d := range c.Repos {
		if _, ok := r.file.Declared[d.Name]; !ok && !slices.ContainsFunc(r.file.Repos, func(v registered) bool { return v.Name == d.Name }) {
			r.file.Declared[d.Name] = r.ids.Next()
			changed = true
		}
	}
	if h := c.home; h != nil {
		if _, ok := r.file.Home[h.Path]; !ok && !slices.ContainsFunc(r.file.Repos, func(v registered) bool { return v.Path == h.Path }) {
			r.file.Home[h.Path] = r.ids.Next()
			changed = true
		}
	}
	missing := map[string]bool{}
	for _, v := range r.entries() {
		if v.Declared && !v.Available {
			missing[v.Name] = true
		}
	}
	maps.DeleteFunc(r.problems, func(name, _ string) bool { return !missing[name] })
	if changed {
		return r.save()
	}
	return nil
}
func (r *Registry) List() []proto.Repo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.entries()
}
func (r *Registry) Get(id string) *proto.Repo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.get(id)
}
func (r *Registry) get(id string) *proto.Repo {
	for _, v := range r.entries() {
		if v.ID == id {
			return &v
		}
	}
	return nil
}
func (r *Registry) Sets() []proto.RepoSet {
	r.mu.Lock()
	defer r.mu.Unlock()
	byName := map[string]string{}
	for _, v := range r.entries() {
		byName[v.Name] = v.ID
	}
	var out []proto.RepoSet
	for _, s := range r.catalog.Sets {
		set := proto.RepoSet{Name: s.Name}
		for _, name := range s.Members {
			if id, ok := byName[name]; ok && !slices.Contains(set.RepoIDs, id) {
				set.RepoIDs = append(set.RepoIDs, id)
			}
		}
		out = append(out, set)
	}
	return out
}
func (r *Registry) entries() []proto.Repo {
	var out []proto.Repo
	byName := map[string]int{}
	for _, v := range r.file.Repos {
		byName[v.Name] = len(out)
		out = append(out, proto.Repo{ID: v.ID, Name: v.Name, Path: v.Path, DefaultBranch: r.defaultBranches[v.Path], RemoteURL: v.RemoteURL, Available: true})
	}
	for _, d := range r.catalog.Repos {
		i, ok := byName[d.Name]
		if !ok {
			id, known := r.file.Declared[d.Name]
			if !known {
				continue
			}
			i = len(out)
			byName[d.Name] = i
			out = append(out, r.resolve(id, d))
		}
		v := &out[i]
		v.Declared = true
		v.URL, v.Setup, v.Checks, v.Clean = d.URL, d.Setup, slices.Clone(d.Checks), d.Clean
		v.DeclaredDefaultBranch, v.DevBranch, v.ProdBranch = d.Default, d.Dev, d.Prod
		if why, ok := r.catalog.branchProblems[d.Name]; ok && v.Problem == nil {
			v.Problem = &why
		}
	}
	if h := r.catalog.home; h != nil {
		out = r.withHome(out, *h, byName)
	}
	for i := range out {
		v := &out[i]
		for _, p := range []**string{&v.DefaultBranch, &v.DeclaredDefaultBranch, &v.DevBranch, &v.ProdBranch, &v.RemoteURL, &v.URL, &v.Setup, &v.Clean, &v.Problem} {
			if *p != nil {
				*p = new(**p)
			}
		}
	}
	slices.SortFunc(out, func(a, b proto.Repo) int {
		if a.Home != b.Home {
			if a.Home {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return out
}
func (c *catalog) cloneOf(d Declared) *clone {
	var key string
	if d.URL != nil {
		key = URLKey(*d.URL)
	}
	for i := range c.found {
		f := &c.found[i]
		if d.URL != nil && key == f.key || d.URL == nil && f.direct && f.name == d.Name {
			return f
		}
	}
	return nil
}
func (r *Registry) resolve(id string, d Declared) proto.Repo {
	v := proto.Repo{ID: id, Name: d.Name, DefaultBranch: d.Default}
	if c := r.catalog.cloneOf(d); c != nil {
		v.Path, v.DefaultBranch, v.RemoteURL, v.Available = c.Root, c.DefaultBranch, c.RemoteURL, true
		return v
	}
	v.Cloning = r.cloning[d.Name]
	if s, ok := r.problems[d.Name]; ok {
		v.Problem = &s
	}
	return v
}
func (r *Registry) withHome(out []proto.Repo, h proto.Repo, names map[string]int) []proto.Repo {
	for i, v := range out {
		if v.Available && v.Path == h.Path {
			out[i].Home = true
			if h.Problem != nil {
				out[i].Problem = h.Problem
			}
			return out
		}
	}
	id, ok := r.file.Home[h.Path]
	if !ok {
		return out
	}
	base := filepath.Base(h.Path)
	if nameProblem(base) != "" {
		base = "home"
	}
	h.ID, h.Name = id, base
	if _, ok := names[base]; ok {
		h.Name = base + "-home"
		for n := 2; ; n++ {
			if _, ok := names[h.Name]; !ok {
				break
			}
			h.Name = fmt.Sprintf("%s-home-%d", base, n)
		}
	}
	return append(out, h)
}
