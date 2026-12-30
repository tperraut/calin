package server

import (
	"encoding/json/v2"

	"calin/internal/proto"
)

func (r *request) getSettings() response { return jsonResponse(200, new(r.app.manager.Settings())) }
func (r *request) updateSettings() response {
	body, bad := readObject[proto.Settings](r.Request, "the settings")
	if bad.code != 0 {
		return bad
	}
	settings, err := r.app.manager.UpdateSettings(r.change(), body)
	r.app.updates.Wake()
	return ok(&settings, err)
}
func (r *request) listRepos() response    { return jsonList(pointers(r.app.manager.ListRepos())) }
func (r *request) listRepoSets() response { return jsonList(pointers(r.app.manager.RepoSets())) }
func (r *request) registerRepo() response {
	body, bad := readJSON[proto.RegisterRepoRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	repo, err := r.app.manager.RegisterRepo(r.change(), body)
	return result(201, &repo, err)
}
func (r *request) removeRepo() response {
	return noContent(r.app.manager.RemoveRepo(r.change(), r.id()))
}
func (r *request) cloneRepo() response    { return accepted(r.app.manager.CloneRepo(r.Context(), r.id())) }
func (r *request) refreshRepos() response { return listResult(r.app.manager.RefreshRepos(r.change())) }
func branches(names []string, err error) response {
	if err != nil {
		return coreFailure(err)
	}
	data, err := json.Marshal(names)
	return encodedResponse(200, data, err)
}
func (r *request) repoBranches() response {
	return branches(r.app.manager.RepoBranches(r.Context(), r.id()))
}
func (r *request) setDefaultBranch() response {
	body, bad := readJSON[proto.DefaultBranchRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	return listResult(r.app.manager.SetDefaultBranch(r.Context(), r.id(), body.Branch))
}
func (r *request) refreshDefaultBranch() response {
	return listResult(r.app.manager.RefreshDefaultBranch(r.Context(), r.id()))
}
