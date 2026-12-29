package server

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

type importedTask struct {
	id, attachment string
	repo           proto.SessionRepo
	status         proto.SessionStatus
	archived       bool
}

func importFixture(t *testing.T, root string, home core.Home) []importedTask {
	t.Helper()
	var tasks []importedTask
	t.Run("tasks", func(t *testing.T) {
		m := startManaged(t, managedOptions{home: home.Root()})
		repo := m.register(m.clone(root, "api"))
		for _, state := range []proto.SessionStatus{"running", "waiting", "shipping", "review"} {
			attachment := m.stage("note.txt", "a note")
			id := m.create(fmt.Sprintf(`{"prompt":"Make a note","repos":[{"repo_id":%q}],"attachments":[%q]}`, repo.ID, attachment.ID)).ID
			d := m.review(id)
			if state == "shipping" {
				m.expect(202, "POST", "/sessions/"+id+"/ship", "{}")
				m.waitStatus(id, state)
			}
			archived := state == "review"
			if archived {
				m.expect(204, "POST", "/sessions/"+id+"/archive", "")
			}
			r := d.Repos[0]
			equal(t, m.git(r.Path, "branch", "--show-current"), *r.Branch)
			equal(t, strings.HasPrefix(r.Path, root+string(filepath.Separator)), true)
			tasks = append(tasks, importedTask{id, attachment.ID, r, state, archived})
		}
	})
	if t.Failed() {
		t.FailNow()
	}
	s, err := store.Open(home)
	check(t, err)
	defer func() { check(t, s.Close()) }()
	for _, task := range tasks {
		appendEvent := func(body proto.EventBody) {
			_, err := s.Append(t.Context(), task.id, store.EventDraft{Body: body})
			check(t, err)
		}
		if task.status == "running" {
			appendEvent(&proto.EventSessionStatus{Status: task.status})
		}
		if task.status == "waiting" {
			appendEvent(&proto.EventLimits{Windows: []proto.LimitWindow{{Name: "five_hour", Refused: true, ResetsAt: new(int64(1))}}})
			appendEvent(&proto.EventSessionStatus{Status: task.status, Reason: new(store.WaitingForReset)})
		}
	}
	return tasks
}

func snapshotFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	check(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		var value string
		switch {
		case d.Type().IsRegular():
			value = contents(t, path)
		case d.Type()&os.ModeSymlink != 0:
			value, err = os.Readlink(path)
		}
		files[path] = d.Type().String() + value
		return err
	}))
	return files
}

func TestImportedSessions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, err := filepath.EvalSymlinks(t.TempDir())
	check(t, err)
	home := core.NewHome(t.TempDir())
	tasks := importFixture(t, root, home)
	for _, task := range tasks {
		mark := fmt.Sprintf(`{"version":1,"source":"/home/u/.calin","source_id":%q,"imported_at":1800000000000,"bytes":1,"sha256":"00"}`, task.id)
		check(t, os.WriteFile(home.ImportedPath(task.id), []byte(mark), 0o600))
	}
	// The next app pairs its own browser.
	check(t, os.Remove(filepath.Join(home.Root(), BrowsersFile)))
	before, imported := snapshotFiles(t, root), snapshotFiles(t, home.SessionsDir())
	t.Run("read-only", func(t *testing.T) {
		m := startManaged(t, managedOptions{home: home.Root()})
		other := m.repo("other")
		refused := map[string]bool{}
		for _, task := range tasks {
			d := m.detail(task.id)
			equal(t, *d.Session.Imported, true)
			equal(t, d.Session.Status, task.status)
			equal(t, d.Session.Archived, task.archived)
			equal(t, d.Repos[0].ID, task.repo.ID)
			task.checkRoutes(m, other.ID, refused)
			body := fmt.Sprintf(`{"title":%q}`, d.Session.Title)
			m.expect(409, "PUT", "/sessions/"+task.id+"/title", body)
			task.checkWorktrees(m)
		}
		for route, seen := range refused {
			if !seen {
				t.Errorf("%s never reported the import refusal", route)
			}
		}
	})
	if !maps.Equal(before, snapshotFiles(t, root)) {
		t.Error("clone, branches or worktrees changed")
	}
	if !maps.Equal(imported, snapshotFiles(t, home.SessionsDir())) {
		t.Error("imported session files changed")
	}
}

const importRefusal = "this task was imported from the Rust server: it can only be read here"

func (task importedTask) checkRoutes(m *managed, other string, refused map[string]bool) {
	m.t.Helper()
	replace := strings.NewReplacer("{id}", task.id, "{session_repo_id}", task.repo.ID, "{attachment_id}", task.attachment, "{input_id}", "input", "{question_id}", "question", "{request_id}", "request")
	for _, row := range allRoutes() {
		path := strings.TrimPrefix(row.path, apiRoot)
		if path == "/auth/sessions/{id}" {
			continue
		}
		if !strings.Contains(path, "/sessions/{") && !strings.Contains(path, "{session_id}") {
			continue
		}
		actual := replace.Replace(path)
		var body string
		var headers []string
		switch row.method + " " + strings.TrimPrefix(path, "/sessions/{id}") {
		case "GET ", "GET /conversation", "GET /graph", "GET /team", "GET /timeline", "GET /workflow",
			"GET /changes", "GET /artifacts", "GET /artifacts/file", "GET /attachments/{attachment_id}",
			"GET /repos/{session_repo_id}/branches", "GET /repos/{session_repo_id}/diff", "GET /repos/{session_repo_id}/tree",
			"GET /repos/{session_repo_id}/file", "GET /report", "GET /pull-requests", "GET /usage/sessions/{id}":
			continue
		case "POST /interrupt", "POST /stop", "POST /archive", "POST /unarchive", "POST /pin", "POST /unpin",
			"POST /inputs/{input_id}/withdraw", "POST /repos/{session_repo_id}/setup", "POST /repos/{session_repo_id}/worktree", "POST /pull-requests/refresh":
		case "POST /messages":
			body = `{"text":"continue"}`
		case "POST /resume", "POST /ship":
			body = "{}"
		case "POST /repos":
			body = fmt.Sprintf(`{"repo_id":%q}`, other)
		case "POST /links":
			body = fmt.Sprintf(`{"repo_id":%q,"kind":"issue","number":4}`, task.repo.RepoID)
		case "DELETE /links":
			actual += "?repo_id=" + task.repo.RepoID + "&kind=issue&number=4"
		case "PUT /model":
			body = `{"model":null}`
		case "PUT /todo":
			body = `{"step":"step","id":"id","done":true}`
		case "PUT /effort":
			body = `{"effort":"high"}`
		case "PUT /auto-resume", "PUT /advisor":
			body = `{"enabled":true}`
		case "PUT /title":
			body = `{"title":"new"}`
		case "POST /permissions/{request_id}":
			body = `{"decision":"allow"}`
		case "POST /questions/{question_id}":
			body = `{"answer":"go"}`
		case "DELETE /attachments/{attachment_id}":
			action := fmt.Sprintf(`{"action":"delete_attachment","session_id":%q,"attachment_id":%q}`, task.id, task.attachment)
			headers = []string{proto.ConfirmHeader, m.confirmation(action)}
		case "PUT /repos/{session_repo_id}/file":
			actual += "?path=new.txt"
			body = `{"text":"changed"}`
		case "GET /terminals/ws":
			headers = []string{"Connection", "Upgrade", "Upgrade", "websocket", "Sec-WebSocket-Version", "13", "Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ=="}
		default:
			m.t.Fatalf("classify %s %s as refused or read-only on imported tasks", row.method, path)
		}
		w := m.expect(409, row.method, actual, body, headers...)
		key := row.method + " " + path
		refused[key] = refused[key] || read[proto.ApiError](m.t, w, 409).Error == importRefusal
	}
	path := "/repos/" + task.repo.RepoID + "/pull-requests/5/send-ci"
	w := m.expect(409, "POST", path, fmt.Sprintf(`{"session_id":%q}`, task.id))
	equal(m.t, read[proto.ApiError](m.t, w, 409).Error, importRefusal)
}

func (task importedTask) checkWorktrees(m *managed) {
	m.t.Helper()
	t := m.t
	ref := fmt.Sprintf(`"session_id":%q,"session_repo_id":%q`, task.id, task.repo.ID)
	body := fmt.Sprintf(`{"worktrees":[{%s}],"discard_unsaved":true,"delete_attachments":true}`, ref)
	w := m.confirmed(200, "POST", "/worktrees/remove", `{"action":"remove_worktrees",`+body[1:], body)
	result := read[proto.RemoveWorktreesResult](t, w, 200)
	equal(t, len(result.Removed), 0)
	equal(t, len(result.Refused), 1)
	equal(t, result.Refused[0].Reason, importRefusal)
	body = fmt.Sprintf(`{"scope":{"scope":"task","session_id":%q},"items":[{%s,"branch":%q,"worktree":true}],"discard_unsaved":true}`, task.id, ref, *task.repo.Branch)
	w = m.confirmed(409, "POST", "/worktrees/cleanup", `{"action":"clean_up",`+body[1:], body)
	equal(t, read[proto.ApiError](t, w, 409).Error, importRefusal)
}
