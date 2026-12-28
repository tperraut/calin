package server

import (
	"reflect"
	"strings"
	"testing"

	"calin/internal/proto"
)

func TestShipping(t *testing.T) {
	w := openWorkspace(t)
	ship, refresh := w.base+"/ship", w.base+"/pull-requests/refresh"
	equal(t, len(w.detail(w.id).PullRequests), 0)
	unknown := "/sessions/" + unknownSession
	w.expect(404, "POST", unknown+"/ship", "{}")
	w.expect(404, "POST", unknown+"/pull-requests/refresh", "")
	w.expect(404, "GET", unknown+"/pull-requests", "")
	for _, body := range []string{`{"title":"one\ntwo"}`, `{"title":7}`, `{"draft":"yes"}`, "[]", "{", ""} {
		w.expect(400, "POST", ship, body)
	}
	w.expect(409, "POST", refresh, "")
	d := w.detail(w.id)
	equal(t, d.Session.Status, proto.SessionStatusReview)
	equal(t, len(d.PullRequests), 0)
	w.expect(202, "POST", ship, `{"title":"Add the note","body":"What it does."}`)
	d = w.waitStatus(w.id, proto.SessionStatusShipping)
	equal(t, len(d.PullRequests), 1)
	pr := d.PullRequests[0]
	equal(t, pr, proto.PullRequest{SessionRepoID: d.Repos[0].ID, Number: 1, URL: "https://example.invalid/api/pull/1", Title: "Add the note", State: "draft", Checks: "none", Review: "none", UpdatedAt: pr.UpdatedAt})
	equal(t, pr.UpdatedAt > 0, true)
	listed := getList[proto.Session](w.managed, "/sessions")
	equal(t, *listed[0].PullRequests[0].RepoID, d.Repos[0].RepoID)
	pulls := getList[proto.WorkPullRequest](w.managed, w.base+"/pull-requests")
	equal(t, len(pulls), 1)
	card := pulls[0]
	equal(t, card.Number, pr.Number)
	equal(t, card.Title, pr.Title)
	equal(t, card.State, pr.State)
	equal(t, *card.Repository, "sample-org/api")
	equal(t, card.Additions != nil && card.Deletions != nil, true)
	equal(t, card.Sessions[0].SessionID, w.id)
	sub, err := w.manager.Store().Subscribe(t.Context(), w.id, 0)
	check(t, err)
	sub.Live.Close()
	opened := 0
	for _, e := range sub.Backlog {
		if b, ok := e.Body.(*proto.EventPullRequestOpened); ok {
			equal(t, b.PullRequest, pr)
			opened++
		}
	}
	equal(t, opened, 1)
	equal(t, w.git(w.dir, "log", "-1", "--format=%s"), pr.Title)
	equal(t, w.git(w.dir, "status", "--porcelain"), "")
	equal(t, w.git(w.readOnly, "log", "--format=%s"), "initial")
	w.expect(202, "POST", refresh, "")
	w.expect(202, "POST", ship, "{}")
	w.expect(202, "POST", w.base+"/messages", `{"text":"one more thing"}`)
	equal(t, reflect.DeepEqual(w.review(w.id).PullRequests, d.PullRequests), true)
	w.expect(202, "POST", w.base+"/stop", "")
	w.expect(409, "POST", ship, "{}")
	w.expect(409, "POST", refresh, "")
	status(t, w.call("GET", ship, ""), 405)
}

func TestShippingUnavailable(t *testing.T) {
	m := manage(t, managedOptions{live: true})
	id := m.create(`{"prompt":"Make a note"}`).ID
	before := m.review(id)
	msg := read[proto.ApiError](t, m.expect(409, "POST", "/sessions/"+id+"/ship", "{}"), 409).Error
	equal(t, strings.Contains(msg, "pull requests cannot be opened"), true)
	equal(t, strings.Contains(msg, "was not found"), true)
	equal(t, strings.Contains(msg, *getOne[proto.Health](m, "/health").GithubProblem), true)
	equal(t, reflect.DeepEqual(before, m.detail(id)), true)
}
