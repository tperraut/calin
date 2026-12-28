package server

import (
	"calin/internal/core/store"
	"calin/internal/proto"
	"calin/internal/text"
)

func (r *request) listIssues() response {
	q := r.query()
	state, filter := enum(&q, "state", proto.IssueStateOpen), q.optional("q")
	if q.bad.code != 0 {
		return q.bad
	}
	return listResult(r.app.manager.ListIssues(r.Context(), r.id(), state, filter))
}
func (r *request) getIssue() response {
	raw := r.PathValue("number")
	n, err := unsigned(raw, 32)
	if err != nil {
		return failure(400, "the issue number must be a positive whole number, not "+text.Quote(raw))
	}
	return ok(r.app.manager.Issue(r.Context(), r.id(), uint32(n)))
}

type usageQuery struct {
	from, to *int64
	by       proto.UsageBy
	filter   store.UsageFilter
}

func (r *request) usageQuery() (usageQuery, response) {
	q := r.query()
	values := func(name string) []string { return store.FilterValues(q.text(name)) }
	args := usageQuery{from: q.integer("from"), to: q.integer("to"), by: enum(&q, "by", proto.UsageByDay),
		filter: store.UsageFilter{Repos: values("repo"), Runners: values("runner"), Models: values("model"), Roles: values("role")}}
	return args, q.bad
}
func (r *request) usage() response {
	q, bad := r.usageQuery()
	if bad.code != 0 {
		return bad
	}
	return ok(r.app.manager.Usage(r.Context(), q.from, q.to, q.by, q.filter))
}
func (r *request) sessionUsage() response {
	q, bad := r.usageQuery()
	if bad.code != 0 {
		return bad
	}
	return ok(r.app.manager.SessionUsage(r.Context(), r.id(), q.from, q.to, q.filter))
}
func (r *request) limits() response {
	fresh, bad := boolQuery(r.URL.RawQuery, "fresh")
	if bad.code != 0 {
		return bad
	}
	if fresh {
		return jsonList(pointers(r.app.manager.LimitsFresh(r.Context())))
	}
	return jsonList(pointers(r.app.manager.Limits()))
}
func (r *request) catalog() response { return jsonList(pointers(r.app.manager.Catalog())) }
func (r *request) catalogFile() response {
	q := r.query()
	kind, name, source := requiredEnum[proto.CatalogKind](&q, "kind"), q.required("name"), requiredEnum[proto.CatalogSource](&q, "source")
	if q.bad.code != 0 {
		return q.bad
	}
	file, err := r.app.manager.CatalogFile(kind, name, source)
	return ok(&file, err)
}
func (r *request) runners() response      { return jsonList(pointers(r.app.manager.Runners(r.Context()))) }
func (r *request) defaultRoles() response { return jsonList(pointers(r.app.manager.DefaultRoles())) }
func (r *request) rolePrompt() response {
	q := r.query()
	as := enum(&q, "as", proto.PromptForLead)
	if q.bad.code != 0 {
		return q.bad
	}
	prompt, err := r.app.manager.RolePrompt(r.Context(), r.PathValue("name"), as == proto.PromptForChild)
	return ok(&proto.RolePrompt{Text: prompt}, err)
}
