package server

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"calin/internal/containers"
	"calin/internal/core/manager"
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

func TestConfirmedContainerRemoval(t *testing.T) {
	dir := t.TempDir()
	program := dir + "/podman"
	fake, err := os.ReadFile("../../../e2e/fake-podman.sh")
	check(t, err)
	writer := exec.Command("sh", "-c", `mkdir "${0%/*}/held" && cat > "$0" && chmod 755 "$0"`, program)
	writer.Stdin = bytes.NewReader(fake)
	check(t, writer.Run())
	m := manage(t, managedOptions{config: func(c *manager.Config) { c.Containers = containers.New(program) }})
	id := m.review(m.create(`{"prompt":"work"}`).ID).Session.ID
	one, two := strings.Repeat("1", 64), strings.Repeat("2", 64)
	for _, container := range []string{one, two} {
		check(t, os.WriteFile(dir+"/held/"+container, fmt.Appendf(nil, "session=%s name=db rm=false", id), 0o600))
	}
	plan := getOne[proto.CleanupPlan](m, "/worktrees/cleanup?task="+id)
	equal(t, plan.AllMerged || len(plan.Items) > 0, false)
	equal(t, len(plan.Containers), 2)
	equal(t, plan.Containers[0], proto.CleanupContainer{ID: one, Engine: "podman", Name: "db", Image: "docker.io/library/postgres:17-alpine", Running: true, SessionID: id, SessionTitle: "work"})
	m.expect(204, "POST", "/sessions/"+id+"/archive", "")

	const path = "/worktrees/cleanup"
	target := func(container string) string {
		return fmt.Sprintf(`{"id":%q,"engine":"podman","session_id":%q}`, container, id)
	}
	asking := func(targets ...string) (action, body string) {
		body = fmt.Sprintf(`{"scope":{"scope":"task","session_id":%q},"items":[],"discard_unsaved":false,"containers":[%s]}`, id, strings.Join(targets, ","))
		return `{"action":"clean_up",` + body[1:], body
	}
	action, body := asking(target(one))
	m.expect(403, "POST", path, body)
	none, _ := asking()
	second, _ := asking(target(two))
	both, _ := asking(target(one), target(two))
	for _, other := range []string{none, second, both, strings.Replace(action, `"podman"`, `"docker"`, 1)} {
		m.confirmed(403, "POST", path, other, body)
	}
	equal(t, len(getOne[proto.CleanupPlan](m, path).Containers), 2)
	result := read[proto.CleanupResult](t, m.confirmed(200, "POST", path, action, body), 200)
	equal(t, len(result.Items), 0)
	equal(t, len(result.Containers), 1)
	equal(t, result.Containers[0], proto.CleanupContainerOutcome{ID: one})
	left := getOne[proto.CleanupPlan](m, path).Containers
	equal(t, len(left) == 1 && left[0].ID == two, true)
	calls, err := os.ReadFile(dir + "/calls")
	check(t, err)
	equal(t, strings.Count(string(calls), " rm "), 1)
	equal(t, strings.Contains(string(calls), "container rm --force "+one+"\n"), true)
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
