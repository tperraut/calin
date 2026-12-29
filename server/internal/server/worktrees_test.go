package server

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"calin/internal/proto"
)

func (m *managed) worktree(repo proto.Repo) proto.SessionDetail {
	m.t.Helper()
	return m.review(m.create(fmt.Sprintf(`{"prompt":"work","repos":[{"repo_id":%q}]}`, repo.ID)).ID)
}

func TestConfirmedCleanup(t *testing.T) {
	m := manage(t, managedOptions{})
	repo := m.repo("api")
	d := m.worktree(repo)
	id, r := d.Session.ID, d.Repos[0]
	const path = "/worktrees/cleanup"
	planPath := path + "?task=" + id
	dirty := getOne[proto.CleanupPlan](m, planPath)
	equal(t, !dirty.AllMerged && dirty.Items[0].Uncommitted > 0, true)
	check(t, os.Remove(r.Path+"/calin-mock-notes.md"))
	plan := getOne[proto.CleanupPlan](m, planPath)
	equal(t, plan.AllMerged, true)
	item := plan.Items[0]
	_, empty := item.Merged.(*proto.CleanupMergedEmpty)
	equal(t, empty, true)
	m.expect(404, "GET", path+"?task=nope", "")
	m.expect(204, "POST", "/sessions/"+id+"/archive", "")
	body := fmt.Sprintf(`{"scope":{"scope":"task","session_id":%q},"items":[{"session_id":%q,"session_repo_id":%q,"branch":%q,"worktree":true,"local_tip":%q}],"discard_unsaved":false}`, id, id, r.ID, *r.Branch, *item.LocalTip)
	action := `{"action":"clean_up",` + body[1:]
	m.expect(403, "POST", path, body)
	for _, other := range []string{strings.Replace(action, *item.LocalTip, strings.Repeat("0", 40), 1), strings.Replace(action, "true", "false", 1), strings.Replace(action, "false", "true", 1)} {
		m.confirmed(403, "POST", path, other, body)
	}
	_, err := os.Stat(r.Path)
	check(t, err)
	token := m.confirmation(action)
	result := read[proto.CleanupResult](t, m.expect(200, "POST", path, body, proto.ConfirmHeader, token), 200)
	equal(t, result.Items[0].WorktreeRemoved && result.Items[0].LocalDeleted, true)
	m.expect(403, "POST", path, body, proto.ConfirmHeader, token)
	_, err = os.Stat(r.Path)
	equal(t, os.IsNotExist(err), true)
	equal(t, m.git(repo.Path, "branch", "--list", *r.Branch), "")
	changes := getList[proto.RepoChanges](m, "/sessions/"+id+"/changes")[0]
	equal(t, changes.BranchDeleted && len(changes.Files) == 0, true)
}

func TestWorktreeRemoval(t *testing.T) {
	m := manage(t, managedOptions{})
	d := m.worktree(m.repo("api"))
	id, r := d.Session.ID, d.Repos[0]
	listed := getList[proto.WorktreeInfo](m, "/worktrees")
	equal(t, len(listed), 1)
	equal(t, listed[0].SessionRepoID, r.ID)
	body := fmt.Sprintf(`{"worktrees":[{"session_id":%q,"session_repo_id":%q},{"session_id":%q,"session_repo_id":"x"}],"discard_unsaved":true}`, id, r.ID, unknownSession)
	const path = "/worktrees/remove"
	action := `{"action":"remove_worktrees","delete_attachments":false,` + body[1:]
	m.expect(403, "POST", path, body)
	m.confirmed(403, "POST", path, strings.Replace(action, "true", "false", 1), body)
	m.confirmed(403, "POST", path, strings.Replace(action, "false", "true", 1), body)
	result := read[proto.RemoveWorktreesResult](t, m.confirmed(200, "POST", path, action, body), 200)
	equal(t, len(result.Removed), 1)
	equal(t, len(result.Refused), 1)
	equal(t, strings.Contains(result.Refused[0].Reason, "unknown session"), true)
	equal(t, len(getList[proto.WorktreeInfo](m, "/worktrees")), 0)
	repo := "/sessions/" + id + "/repos/"
	back := read[proto.SessionRepo](t, m.expect(201, "POST", repo+r.ID+"/worktree", ""), 201)
	equal(t, back.ID, r.ID)
	m.expect(409, "POST", repo+r.ID+"/worktree", "")
	m.expect(404, "POST", repo+"nope/worktree", "")
	m.expect(409, "POST", repo+r.ID+"/setup", "")
}
