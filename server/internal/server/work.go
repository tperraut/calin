package server

import (
	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/proto"
	"calin/internal/text"
)

func (r *request) listLinks() response {
	q := r.query()
	filter := store.LinkFilter{SessionID: q.optional("session"), RepoID: q.optional("repo"), Number: q.number("number"), Branch: q.optional("branch")}
	if q.values.Has("kind") {
		filter.Kind = new(requiredEnum[proto.WorkKind](&q, "kind"))
	}
	if q.bad.code != 0 {
		return q.bad
	}
	return listResult(r.app.manager.Links(r.Context(), filter))
}

func (r *request) link() response {
	item, bad := readJSON[proto.WorkRef](r.Request)
	if bad.code != 0 {
		return bad
	}
	link, err := r.app.manager.Link(r.change(), r.id(), item)
	return result(201, &link, err)
}

func (r *request) unlink() response {
	q := r.query()
	item := proto.WorkRef{RepoID: q.required("repo_id"), Kind: requiredEnum[proto.WorkKind](&q, "kind")}
	if n := q.number("number"); n != nil {
		item.Number = *n
	} else {
		q.fail("missing field `number`")
	}
	if q.bad.code != 0 {
		return q.bad
	}
	return noContent(r.app.manager.Unlink(r.change(), r.id(), item))
}

type workQuery struct {
	repo, state, assignee *string
	fresh                 bool
}

func (r *request) workQuery() (workQuery, response) {
	q := r.query()
	args := workQuery{q.optional("repo"), q.optional("state"), q.optional("assignee"), q.flag("fresh")}
	return args, q.bad
}

func (r *request) workIssues() response {
	q, bad := r.workQuery()
	if bad.code != 0 {
		return bad
	}
	state := proto.IssueStateOpen
	if q.state != nil {
		state = proto.IssueState(*q.state)
		if state != proto.IssueStateOpen && state != proto.IssueStateClosed {
			return failure(400, "state must be open or closed, not "+text.Quote(*q.state))
		}
	}
	if q.assignee != nil && *q.assignee != "me" {
		return failure(400, "assignee must be me, not "+text.Quote(*q.assignee))
	}
	issues, err := r.app.manager.WorkIssues(r.Context(), q.repo, state, q.assignee != nil, q.fresh)
	return ok(&issues, err)
}

func (r *request) workPullRequests() response {
	q, bad := r.workQuery()
	if bad.code != 0 {
		return bad
	}
	states := git.OpenPullRequests
	if q.state != nil && *q.state != "open" {
		if *q.state != "all" {
			return failure(400, "state must be open or all, not "+text.Quote(*q.state))
		}
		states = git.AllPullRequests
	}
	pulls, err := r.app.manager.WorkPullRequests(r.Context(), q.repo, states, q.fresh)
	return ok(&pulls, err)
}

func (r *request) workRuns() response {
	q, bad := r.workQuery()
	if bad.code != 0 {
		return bad
	}
	runs, err := r.app.manager.WorkRuns(r.Context(), q.repo, q.fresh)
	return ok(&runs, err)
}

func (r *request) itemNumber() (uint32, response) {
	raw := r.PathValue("number")
	n, err := unsigned(raw, 32)
	if err != nil || n == 0 {
		return 0, failure(400, "the number must be a positive whole number, not "+text.Quote(raw))
	}
	return uint32(n), response{}
}

func (r *request) pullRequest() response {
	n, bad := r.itemNumber()
	if bad.code != 0 {
		return bad
	}
	page, err := r.app.manager.PullRequestPage(r.Context(), r.id(), n)
	return ok(&page, err)
}

func (r *request) pullRequestDiff() response {
	n, bad := r.itemNumber()
	if bad.code != 0 {
		return bad
	}
	diff, err := r.app.manager.PullRequestDiff(r.Context(), r.id(), n)
	return ok(&diff, err)
}

func (r *request) project() response {
	view, err := r.app.manager.ProjectView(r.Context())
	return ok(&view, err)
}
