package server

import "calin/internal/proto"

func (r *request) workflows() response { return jsonList(pointers(r.app.manager.Workflows())) }
func (r *request) checkWorkflow() response {
	body, bad := readJSON[proto.WorkflowCheckRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	check, err := r.app.manager.CheckWorkflow(body)
	return ok(&check, err)
}
func (r *request) workflowSource() response {
	source, err := r.app.manager.WorkflowSource(r.id())
	return ok(&source, err)
}
func (r *request) saveWorkflow() response {
	body, bad := readJSON[proto.SaveWorkflowRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	if bad = r.redeem(&proto.ConfirmSaveWorkflow{WorkflowID: r.id(), Commit: body.Commit}); bad.code != 0 {
		return bad
	}
	saved, err := r.app.manager.SaveWorkflow(r.change(), r.id(), body)
	return ok(&saved, err)
}
func (r *request) sessionWorkflow() response {
	return ok(r.app.manager.WorkflowRun(r.Context(), r.id()))
}
