package server

import "calin/internal/proto"

func (r *request) listAutomations() response {
	return jsonList(pointers(r.app.manager.ListAutomations(r.Context())))
}
func (r *request) createAutomation() response {
	body, bad := readJSON[proto.AutomationRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	created, err := r.app.manager.CreateAutomation(r.change(), body)
	return result(201, &created, err)
}
func (r *request) cronPreview() response {
	q := r.query()
	expr := q.text("expr")
	if q.bad.code != 0 {
		return q.bad
	}
	return jsonResponse(200, new(r.app.manager.CronPreview(expr)))
}
func (r *request) getAutomation() response {
	a, err := r.app.manager.Automation(r.Context(), r.id())
	return ok(&a, err)
}
func (r *request) updateAutomation() response {
	body, bad := readJSON[proto.AutomationRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	updated, err := r.app.manager.UpdateAutomation(r.change(), r.id(), body)
	return ok(&updated, err)
}
func (r *request) deleteAutomation() response {
	return noContent(r.app.manager.DeleteAutomation(r.id()))
}
func (r *request) runAutomation() response {
	body, bad := readObject[proto.RunAutomationRequest](r.Request, "the request")
	if bad.code != 0 {
		return bad
	}
	run, err := r.app.manager.RunAutomation(r.change(), r.id(), body)
	return result(201, &run, err)
}
func (r *request) automationRuns() response {
	return listResult(r.app.manager.AutomationRuns(r.Context(), r.id()))
}
