package server

import "calin/internal/proto"

func (r *request) renameSession() response {
	body, bad := readJSON[proto.RenameSessionRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.Rename(r.change(), r.id(), body.Title))
}
func (r *request) setModel() response {
	body, bad := readJSON[proto.SetModelRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.SetModel(r.change(), r.id(), body.Model))
}
func (r *request) setTodo() response {
	body, bad := readJSON[proto.SetTodoRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.SetTodo(r.change(), r.id(), body))
}
func (r *request) setEffort() response {
	body, bad := readJSON[proto.SetEffortRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.SetEffort(r.change(), r.id(), body.Effort))
}
func (r *request) setAutoResume() response {
	body, bad := readJSON[proto.SetEnabledRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.SetAutoResume(r.change(), r.id(), body.Enabled))
}
func (r *request) setAdvisor() response {
	body, bad := readJSON[proto.SetEnabledRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.SetAdvisor(r.change(), r.id(), body.Enabled))
}
func (r *request) resolvePermission() response {
	body, bad := readJSON[proto.ResolvePermissionRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	return accepted(r.app.manager.ResolvePermission(r.change(), r.id(), r.PathValue("request_id"), body.Decision, body.Message))
}
func (r *request) answerQuestion() response {
	body, bad := readJSON[proto.AnswerQuestionRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	return accepted(r.app.manager.AnswerQuestion(r.change(), r.id(), r.PathValue("question_id"), body.Answer, body.Comment))
}
