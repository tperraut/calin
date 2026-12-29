package repos

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

type registered struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Path      string  `json:"path"`
	RemoteURL *string `json:"remote_url"`
}

func (r *registered) UnmarshalJSON(data []byte) error {
	if err := core.CheckObject(data, []string{"id", "name", "path"}); err != nil {
		return err
	}
	type raw registered
	return json.Unmarshal(data, (*raw)(r))
}

type identifiers map[string]string

func (ids *identifiers) UnmarshalJSON(data []byte) error {
	var values map[string]*string
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	out := identifiers{}
	for k, v := range values {
		if v == nil {
			return errors.New("null repo id")
		}
		out[k] = *v
	}
	*ids = out
	return nil
}

type registryFile struct {
	Version  uint32       `json:"version"`
	Repos    []registered `json:"repos"`
	Declared identifiers  `json:"declared,omitempty"`
	Home     identifiers  `json:"home,omitempty"`
}

type Registry struct {
	path            string
	mu              sync.Mutex
	file            registryFile
	catalog         catalog
	defaultBranches map[string]*string
	ids             core.IDs
	cloning         map[string]bool
	problems        map[string]string
	reservedMu      sync.Mutex
	reserved        map[string]int
	refreshMu       sync.Mutex
	jobs            sync.WaitGroup
}

func Load(path string) *Registry {
	r := &Registry{path: path, cloning: map[string]bool{}, problems: map[string]string{}, reserved: map[string]int{}}
	f := registryFile{Declared: identifiers{}, Home: identifiers{}}
	data, err := os.ReadFile(path)
	if err == nil {
		err = core.CheckObject(data, []string{"version", "repos"}, "declared", "home")
	}
	if err == nil {
		err = json.Unmarshal(data, &f)
	}
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("cannot read the repo registry; starting with none", "path", path, "error", err)
		}
		f = registryFile{Declared: identifiers{}, Home: identifiers{}}
	}
	r.file = f
	r.defaultBranches = readDefaultBranches(context.Background(), f.Repos)
	return r
}

func readDefaultBranches(ctx context.Context, repos []registered) map[string]*string {
	branches := make(map[string]*string, len(repos))
	for _, repo := range repos {
		info, err := git.InspectClone(ctx, repo.Path)
		if err != nil {
			branches[repo.Path] = nil
			continue
		}
		branches[repo.Path] = info.DefaultBranch
	}
	return branches
}

func (r *Registry) save() error {
	r.file.Version = 1
	return core.WriteJSON(r.path, r.file)
}
func (r *Registry) Register(ctx context.Context, path, name string) (proto.Repo, error) {
	var zero proto.Repo
	if !filepath.IsAbs(path) {
		return zero, core.Errorf(core.Invalid, "the path of a repo must be absolute")
	}
	info, err := git.InspectClone(ctx, path)
	if err != nil {
		return zero, core.GitFailure(err)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = filepath.Base(info.Root)
		if name == "/" || !utf8.ValidString(name) {
			return zero, core.Errorf(core.Invalid, "this folder has no usable name; give the repo one")
		}
	}
	if why := nameProblem(name); why != "" {
		return zero, core.Errorf(core.Invalid, "the name of a repo %s", why)
	}
	if !utf8.ValidString(info.Root) {
		return zero, core.Errorf(core.Invalid, "the path of a repo must be valid UTF-8")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	id, err := r.registerID(name, info.Root)
	if err != nil {
		return zero, err
	}
	before := r.file.Repos
	r.file.Repos = append(before, registered{id, name, info.Root, info.RemoteURL})
	if err = r.save(); err != nil {
		r.file.Repos = before
		return zero, err
	}
	r.defaultBranches[info.Root] = info.DefaultBranch
	return *r.get(id), nil
}
func (r *Registry) registerID(name, path string) (string, error) {
	for _, v := range r.file.Repos {
		if v.Path == path {
			return "", core.Errorf(core.Conflict, "%s is already registered as %s", path, v.Name)
		}
	}
	for _, v := range r.entries() {
		if v.Name != name {
			continue
		}
		if r.registered(v.ID) {
			return "", core.Errorf(core.Conflict, "a repo named %s is already registered", name)
		}
		if v.Declared || v.Path == path {
			return v.ID, nil
		}
		return "", core.Errorf(core.Conflict, "the home repo is already listed as %s", name)
	}
	return r.ids.Next(), nil
}
func (r *Registry) registered(id string) bool {
	return slices.ContainsFunc(r.file.Repos, func(v registered) bool { return v.ID == id })
}
func (r *Registry) Remove(ctx context.Context, id string, inUse func(context.Context, string) (bool, error)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	v := r.get(id)
	if v == nil {
		return core.Errorf(core.Missing, "unknown repo %s", id)
	}
	if v.Declared {
		return core.Errorf(core.Conflict, "%s is declared by the home repo; remove it from %s instead", v.Name, HomeFilePath)
	}
	if !r.registered(id) {
		return core.Errorf(core.Conflict, "%s is the home repo; choose another one in the settings instead", v.Name)
	}
	r.reservedMu.Lock()
	busy := r.reserved[id] > 0
	r.reservedMu.Unlock()
	if !busy {
		var err error
		busy, err = inUse(ctx, id)
		if err != nil {
			return err
		}
	}
	if busy {
		return core.Errorf(core.Conflict, "%s is attached to a session that is still open", v.Name)
	}
	before := slices.Clone(r.file.Repos)
	r.file.Repos = slices.DeleteFunc(r.file.Repos, func(v registered) bool { return v.ID == id })
	if v.Home {
		r.file.Home[v.Path] = id
	}
	if err := r.save(); err != nil {
		r.file.Repos = before
		return err
	}
	return nil
}

func (r *Registry) CloneOf(id string) (string, error) {
	v := r.Get(id)
	if v == nil {
		return "", core.Errorf(core.Missing, "unknown repo %s", id)
	}
	if !v.Available {
		return "", notAvailable(*v)
	}
	return v.Path, nil
}

func notAvailable(v proto.Repo) error {
	hint := "register its clone first"
	if v.URL != nil {
		hint = "clone it first"
	}
	return core.Errorf(core.Conflict, "%s has no clone on this machine yet; %s", v.Name, hint)
}

// Reserve returns a release function for the caller to defer until the session owns its repos.
func (r *Registry) Reserve(ids []string) (func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	byID := map[string]proto.Repo{}
	for _, v := range r.entries() {
		byID[v.ID] = v
	}
	held := map[string]bool{}
	for _, id := range ids {
		v, ok := byID[id]
		if !ok {
			return nil, core.Errorf(core.Invalid, "unknown repo %s", id)
		}
		if held[id] {
			return nil, core.Errorf(core.Invalid, "repo %s is attached more than once", id)
		}
		if !v.Available {
			return nil, notAvailable(v)
		}
		held[id] = true
	}
	r.reservedMu.Lock()
	for id := range held {
		r.reserved[id]++
	}
	r.reservedMu.Unlock()
	return sync.OnceFunc(func() {
		r.reservedMu.Lock()
		defer r.reservedMu.Unlock()
		for id := range held {
			r.reserved[id]--
			if r.reserved[id] == 0 {
				delete(r.reserved, id)
			}
		}
	}), nil
}
