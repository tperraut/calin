package server

import (
	"testing"

	"calin/internal/proto"
)

func TestArrayInsteadOfObject(t *testing.T) {
	a := open(t, config(t, nil))
	for _, tc := range []struct{ path, body, expected string }{
		{"tokens", `["abc"]`, "struct CreateDeviceTokenRequest"},
		{"confirmations", `["forget_attachment","x"]`, "internally tagged enum ConfirmAction"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			w := call(a, "POST", apiRoot+"/"+tc.path, tc.body)
			status(t, w, 400)
			equal(t, w.Header().Get("Content-Type"), "application/json")
			equal(t, w.Body.String(), `{"error":"Failed to deserialize the JSON body into the target type: invalid type: sequence, expected `+tc.expected+` at line 1 column 0"}`)
		})
	}
}

func TestAxumPaths(t *testing.T) {
	a := open(t, config(t, nil))
	const syntax = "Failed to parse the request body as JSON: "
	const data = "Failed to deserialize the JSON body into the target type: "
	for _, tc := range []struct{ path, body, message string }{
		{"tokens", `{ "name": {"k":5}}`, data + "name: invalid type: map, expected a string at line 1 column 10"},
		{"tokens", `{"name":true}`, data + "name: invalid type: boolean `true`, expected a string at line 1 column 12"},
		{"tokens", `{"name" 5}`, syntax + "expected `:` at line 1 column 9"},
		{"tokens", `{"ignored":{"bad":}}`, syntax + "ignored: expected value at line 1 column 19"},
		{"confirmations", `{"action":"bogus"}`, data + "action: unknown variant `bogus`, expected one of `merge`, `comment`, `issue_state`, `mark_ready`, `request_review`, `rerun`, `project_add`, `project_move`, `remove_worktrees`, `clean_up`, `delete_attachment`, `forget_attachment`, `save_workflow`, `commit_home_repos` at line 1 column 17"},
		{"confirmations", `{"action":"merge","repo_id":3}`, data + "invalid type: integer `3`, expected a string"},
		{"confirmations", `{"action":"merge"}`, data + "missing field `repo_id`"},
		{"browser/pair", `{"code":42}`, data + "code: invalid type: integer `42`, expected a string at line 1 column 10"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			err := read[proto.ApiError](t, call(a, "POST", apiRoot+"/"+tc.path, tc.body), 400)
			equal(t, err.Error, tc.message)
		})
	}
}
