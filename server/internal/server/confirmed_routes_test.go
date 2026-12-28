package server

import (
	"strings"
	"testing"

	"calin/internal/proto"
)

func TestConfirmedRoutes(t *testing.T) {
	m := manage(t, managedOptions{})
	bodies := map[string]string{
		"/workflows/{id}":                              `{"yaml":"version: 1\n","commit":false}`,
		"/worktrees/remove":                            `{"worktrees":[]}`,
		"/worktrees/cleanup":                           `{"scope":{"scope":"unused"},"items":[]}`,
		"/project/items":                               `{"repo_id":"x","kind":"issue","number":1}`,
		"/project/items/{item_id}/status":              `{"status_id":"y"}`,
		"/repos/{id}/issues/{number}/comments":         `{"body":"hi"}`,
		"/repos/{id}/pull-requests/{number}/comments":  `{"body":"hi"}`,
		"/repos/{id}/issues/{number}/state":            `{"state":"closed"}`,
		"/repos/{id}/pull-requests/{number}/reviewers": `{"reviewer":"octocat"}`,
		"/repos/{id}/pull-requests/{number}/merge":     `{"method":"squash","confirm":1,"head_sha":"` + strings.Repeat("a", 40) + `"}`,
	}
	walked := 0
	for _, row := range allRoutes() {
		if row.access != confirmed {
			continue
		}
		template := strings.TrimPrefix(row.path, apiRoot)
		parts := strings.Split(template, "/")
		for i, p := range parts {
			if strings.HasPrefix(p, "{") {
				parts[i] = "1"
			}
		}
		path := strings.Join(parts, "/")
		body := bodies[template]
		m.expect(403, row.method, path, body)
		m.confirmed(403, row.method, path, `{"action":"rerun","repo_id":"other","run_id":42}`, body)
		m.expect(403, row.method, path, body, proto.ConfirmHeader, strings.Repeat("A", 43))
		walked++
	}
	equal(t, walked, 15)
}
