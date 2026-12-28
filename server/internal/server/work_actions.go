package server

import (
	"calin/internal/proto"
	"calin/internal/text"
)

func (r *request) commentIssue() response       { return r.comment(proto.WorkKindIssue) }
func (r *request) commentPullRequest() response { return r.comment(proto.WorkKindPullRequest) }

func (r *request) comment(kind proto.WorkKind) response {
	body, n, bad := itemRequest[proto.CommentRequest](r)
	if bad.code != 0 {
		return bad
	}
	action := &proto.ConfirmComment{RepoID: r.id(), Kind: kind, Number: n}
	if bad := r.redeem(action); bad.code != 0 {
		return bad
	}
	comment, err := r.app.manager.Comment(r.change(), r.id(), kind, n, body.Body)
	return result(201, &comment, err)
}

func (r *request) issueState() response {
	body, n, bad := itemRequest[proto.IssueStateRequest](r)
	if bad.code != 0 {
		return bad
	}
	action := &proto.ConfirmIssueState{RepoID: r.id(), Number: n, State: body.State}
	if bad := r.redeem(action); bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.SetIssueState(r.change(), r.id(), n, body.State))
}

func (r *request) markReady() response {
	n, bad := r.itemNumber()
	if bad.code != 0 {
		return bad
	}
	if bad := r.redeem(&proto.ConfirmMarkReady{RepoID: r.id(), Number: n}); bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.MarkReady(r.change(), r.id(), n))
}

func (r *request) requestReview() response {
	body, n, bad := itemRequest[proto.ReviewerRequest](r)
	if bad.code != 0 {
		return bad
	}
	action := &proto.ConfirmRequestReview{RepoID: r.id(), Number: n, Reviewer: body.Reviewer}
	if bad := r.redeem(action); bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.RequestReview(r.change(), r.id(), n, body.Reviewer))
}

func (r *request) merge() response {
	body, n, bad := itemRequest[proto.MergeRequest](r)
	if bad.code != 0 {
		return bad
	}
	if body.HeadSHA == nil {
		return failure(400, "a merge names the head commit the dialog showed")
	}
	action := &proto.ConfirmMerge{RepoID: r.id(), Number: n, Method: body.Method, HeadSHA: *body.HeadSHA}
	if bad := r.redeem(action); bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.Merge(r.change(), r.id(), n, body))
}

func (r *request) rerun() response {
	raw := r.PathValue("run_id")
	id, err := unsigned(raw, 64)
	if err != nil || id == 0 {
		return failure(400, "the run id must be a positive whole number, not "+text.Quote(raw))
	}
	if bad := r.redeem(&proto.ConfirmRerun{RepoID: r.id(), RunID: id}); bad.code != 0 {
		return bad
	}
	return accepted(r.app.manager.RerunFailed(r.change(), r.id(), id))
}

func (r *request) addToProject() response {
	item, bad := readJSON[proto.WorkRef](r.Request)
	if bad.code != 0 {
		return bad
	}
	action := &proto.ConfirmProjectAdd{RepoID: item.RepoID, Kind: item.Kind, Number: item.Number}
	if bad := r.redeem(action); bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.AddToProject(r.change(), item))
}

func (r *request) moveProjectItem() response {
	body, bad := readJSON[proto.ProjectMoveRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	id := r.PathValue("item_id")
	if bad := r.redeem(&proto.ConfirmProjectMove{ItemID: id, StatusID: body.StatusID}); bad.code != 0 {
		return bad
	}
	return noContent(r.app.manager.MoveProjectItem(r.change(), id, body.StatusID))
}
