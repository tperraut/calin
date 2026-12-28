package server

import "calin/internal/proto"

func (r *request) worktrees() response { return listResult(r.app.manager.Worktrees(r.Context())) }
func (r *request) removeWorktrees() response {
	body, bad := readJSON[proto.RemoveWorktreesRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	if bad = r.redeem(&proto.ConfirmRemoveWorktrees{Worktrees: body.Worktrees, DiscardUnsaved: body.DiscardUnsaved, DeleteAttachments: body.DeleteAttachments}); bad.code != 0 {
		return bad
	}
	removed, err := r.app.manager.RemoveWorktrees(r.change(), body)
	return ok(&removed, err)
}
func (r *request) cleanupPlan() response {
	q := r.query()
	task := q.nonempty("task")
	if q.bad.code != 0 {
		return q.bad
	}
	plan, err := r.app.manager.CleanupPlan(r.Context(), task)
	return ok(&plan, err)
}
func (r *request) cleanUp() response {
	body, bad := readJSON[proto.CleanupRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	if bad = r.redeem(&proto.ConfirmCleanUp{Scope: body.Scope, Items: body.Items, DiscardUnsaved: body.DiscardUnsaved}); bad.code != 0 {
		return bad
	}
	cleaned, err := r.app.manager.CleanUp(r.change(), body)
	return ok(&cleaned, err)
}
func (r *request) restoreWorktree() response {
	repo, err := r.app.manager.RestoreWorktree(r.change(), r.id(), r.repoID())
	return result(201, &repo, err)
}
func (r *request) rerunSetup() response {
	return noContent(r.app.manager.RerunSetup(r.change(), r.id(), r.repoID()))
}
