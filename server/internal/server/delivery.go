package server

import "calin/internal/proto"

func (r *request) shipSession() response {
	body, bad := readObject[proto.ShipRequest](r.Request, "the request")
	if bad.code != 0 {
		return bad
	}
	return accepted(r.app.manager.Ship(r.change(), r.id(), body))
}

func (r *request) refreshPullRequests() response {
	return accepted(r.app.manager.RefreshPullRequests(r.change(), r.id()))
}

func (r *request) sessionPullRequests() response {
	return listResult(r.app.manager.SessionPullRequests(r.Context(), r.id()))
}

func itemRequest[T any](r *request) (T, uint32, response) {
	body, bad := readJSON[T](r.Request)
	if bad.code != 0 {
		return body, 0, bad
	}
	n, bad := r.itemNumber()
	return body, n, bad
}

func (r *request) sendCI() response {
	body, n, bad := itemRequest[proto.SendCiRequest](r)
	if bad.code != 0 {
		return bad
	}
	sent, err := r.app.manager.SendFailingCI(r.change(), r.id(), n, body.SessionID)
	return ok(&sent, err)
}

func (r *request) pullRequestSession() response {
	body, n, bad := itemRequest[proto.PullRequestSessionRequest](r)
	if bad.code != 0 {
		return bad
	}
	detail, err := r.app.manager.SessionFromPullRequest(r.change(), r.id(), n, body)
	return result(201, detail, err)
}

func (r *request) startImpact() response {
	body, n, bad := itemRequest[proto.ImpactRequest](r)
	if bad.code != 0 {
		return bad
	}
	detail, err := r.app.manager.StartImpactReport(r.change(), r.id(), n, body.PermissionMode)
	return result(201, detail, err)
}

func (r *request) impactReport() response {
	report, err := r.app.manager.ImpactReport(r.Context(), r.id())
	return ok(&report, err)
}
