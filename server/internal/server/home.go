package server

import "calin/internal/proto"

func (r *request) listFolders() response {
	q := r.query()
	path, hidden := q.nonempty("path"), q.flag("hidden")
	if q.bad.code != 0 {
		return q.bad
	}
	listing, err := r.app.manager.ListFolders(path, hidden)
	return ok(&listing, err)
}
func (r *request) previewHome() response {
	body, bad := readJSON[proto.FolderRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	plan, err := r.app.manager.PreviewHome(body.Path)
	return ok(&plan, err)
}
func (r *request) setUpHome() response {
	body, bad := readJSON[proto.FolderRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	setup, err := r.app.manager.SetUpHome(r.Context(), body.Path)
	return ok(&setup, err)
}
func (r *request) scanFolder() response {
	body, bad := readJSON[proto.FolderRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	scan, err := r.app.manager.ScanFolder(r.Context(), body.Path)
	return ok(&scan, err)
}
func (r *request) addRepos() response {
	body, bad := readJSON[proto.AddReposRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	added, err := r.app.manager.AddRepos(r.change(), body)
	return ok(&added, err)
}
func (r *request) homeStatus() response {
	status, err := r.app.manager.HomeStatus(r.Context())
	return ok(&status, err)
}
func (r *request) commitHome() response {
	if bad := r.redeem(&proto.ConfirmCommitHomeRepos{}); bad.code != 0 {
		return bad
	}
	commit, err := r.app.manager.CommitHomeRepos(r.change())
	return ok(&commit, err)
}
func (r *request) homePullStatus() response {
	return jsonResponse(200, new(r.app.manager.HomePullStatus()))
}
func (r *request) pullHome() response {
	pull, err := r.app.manager.PullHomeNow(r.change())
	return ok(&pull, err)
}
func (r *request) setRepoSettings() response {
	body, bad := readJSON[proto.RepoSettings](r.Request)
	if bad.code != 0 {
		return bad
	}
	saved, err := r.app.manager.SetRepoSettings(r.change(), r.id(), body)
	return ok(&saved, err)
}
func (r *request) repoProposals() response { return listResult(r.app.manager.RepoProposals()) }
func (r *request) acceptRepoProposal() response {
	saved, err := r.app.manager.AcceptRepoProposal(r.change(), r.id())
	return ok(&saved, err)
}
func (r *request) rejectRepoProposal() response {
	return noContent(r.app.manager.RejectRepoProposal(r.id()))
}
