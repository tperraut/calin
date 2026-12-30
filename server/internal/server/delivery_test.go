package server

import (
	"fmt"
	"testing"

	"calin/internal/proto"
)

func TestSessionPullRequests(t *testing.T) {
	w := openWorkspace(t)
	w.expect(404, "GET", "/sessions/"+unknownSession+"/pull-requests", "")
	repo := w.detail(w.id).Repos[0].RepoID
	w.expect(201, "POST", w.base+"/links", fmt.Sprintf(`{"repo_id":%q,"kind":"pull_request","number":5}`, repo))
	pulls := getList[proto.WorkPullRequest](w.managed, w.base+"/pull-requests")
	equal(t, len(pulls), 1)
	card := pulls[0]
	equal(t, card.RepoID, repo)
	equal(t, card.Number, 5)
	equal(t, *card.Repository, "sample-org/api")
	equal(t, card.Additions != nil && card.Deletions != nil, true)
	equal(t, len(card.Sessions), 1)
	equal(t, card.Sessions[0].SessionID, w.id)
}
