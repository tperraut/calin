package server

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"calin/internal/core/workspace"
	"calin/internal/proto"
)

func (r *request) attachRepo() response {
	body, bad := readJSON[proto.AttachRepoRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	repo, err := r.app.manager.AttachRepo(r.change(), r.id(), body)
	return result(201, &repo, err)
}

func (r *request) sessionChanges() response {
	q := r.query()
	raw := q.optional("targets")
	if q.bad.code != 0 {
		return q.bad
	}
	var targets map[string]string
	if raw != nil {
		var pairs map[string]jsontext.Value
		if json.Unmarshal([]byte(*raw), &pairs) != nil || pairs == nil {
			return invalidTargets()
		}
		targets = make(map[string]string, len(pairs))
		for id, v := range pairs {
			var branch string
			if v.Kind() != '"' || json.Unmarshal(v, &branch) != nil {
				return invalidTargets()
			}
			targets[id] = branch
		}
	}
	files, err := r.app.manager.Files(r.Context(), r.id())
	if err != nil {
		return coreFailure(err)
	}
	return listResult(files.Changes(r.Context(), targets))
}

func invalidTargets() response {
	return failure(400, "expected a map of session repo IDs to branch names")
}
func (r *request) repoID() string { return r.PathValue("session_repo_id") }

func (r *request) comparisonBranches() response {
	files, err := r.app.manager.Files(r.Context(), r.id())
	if err != nil {
		return coreFailure(err)
	}
	return branches(files.ComparisonBranches(r.Context(), r.repoID()))
}

func (r *request) fileDiff() response {
	q := r.query()
	path, target := q.required("path"), q.optional("target")
	if q.bad.code != 0 {
		return q.bad
	}
	files, err := r.app.manager.Files(r.Context(), r.id())
	if err != nil {
		return coreFailure(err)
	}
	diff, err := files.FileDiff(r.Context(), r.repoID(), path, target)
	return ok(&diff, err)
}

func (r *request) tree() response {
	q := r.query()
	path := q.text("path")
	if q.bad.code != 0 {
		return q.bad
	}
	files, err := r.app.manager.Files(r.Context(), r.id())
	if err != nil {
		return coreFailure(err)
	}
	return listResult(files.Tree(r.Context(), r.repoID(), path))
}

func (r *request) readFile() response {
	q := r.query()
	path := q.text("path")
	if q.bad.code != 0 {
		return q.bad
	}
	files, err := r.app.manager.Files(r.Context(), r.id())
	if err != nil {
		return coreFailure(err)
	}
	file, err := files.ReadFile(r.repoID(), path)
	return ok(&file, err)
}

func (r *request) writeFile() response {
	q := r.query()
	path := q.text("path")
	if q.bad.code != 0 {
		return q.bad
	}
	body, bad := readLimitedJSON[proto.WriteFileRequest](r.Request, 2*workspace.MaxEditBytes)
	if bad.code != 0 {
		return bad
	}
	file, err := r.app.manager.WriteFile(r.change(), r.id(), r.repoID(), path, body)
	return ok(&file, err)
}
