package importer

import (
	"maps"

	"calin/internal/core/repos"
	"calin/internal/core/store"
)

func repoIDs(from, to repos.RegistryFile) store.RepoIDs {
	ids := store.RepoIDs{}
	names, paths := map[string]string{}, map[string]string{}
	maps.Copy(names, to.Declared)
	maps.Copy(paths, to.Home)
	for _, r := range to.Repos {
		names[r.Name] = r.ID
		paths[r.Path] = r.ID
	}
	match := func(id, found string) {
		if found != "" && found != id {
			ids[id] = found
		}
	}
	for _, r := range from.Repos {
		found := paths[r.Path]
		if found == "" {
			found = to.Declared[r.Name]
		}
		match(r.ID, found)
	}
	for name, id := range from.Declared {
		match(id, names[name])
	}
	for path, id := range from.Home {
		match(id, paths[path])
	}
	return ids
}

func (j *job) registry(src, dst []byte) (any, error) {
	from, to, err := merge[repos.RegistryFile](src, dst, "version", "repos")
	if err != nil {
		return nil, err
	}
	if dst == nil {
		return from, nil
	}
	j.repos = repoIDs(from, to)
	existing := map[string]bool{}
	for _, r := range to.Repos {
		existing[r.ID] = true
	}
	for _, r := range from.Repos {
		r.ID = j.repos.Resolve(r.ID)
		if !existing[r.ID] {
			to.Repos = append(to.Repos, r)
		}
	}
	before := len(to.Declared) + len(to.Home)
	to.Declared = j.addMissing(to.Declared, from.Declared)
	to.Home = j.addMissing(to.Home, from.Home)
	if before == len(to.Declared)+len(to.Home) && len(existing) == len(to.Repos) {
		return nil, nil
	}
	return to, nil
}

func (j *job) addMissing(dst, src map[string]string) map[string]string {
	if dst == nil {
		dst = map[string]string{}
	}
	for key, id := range src {
		if _, ok := dst[key]; !ok {
			dst[key] = j.repos.Resolve(id)
		}
	}
	return dst
}
