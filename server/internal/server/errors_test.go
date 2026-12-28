package server

import (
	"calin/internal/proto"
	"testing"
)

func TestAxumPaths(t *testing.T) {
	a := open(t, config(t, nil))
	const syntax = "Failed to parse the request body as JSON: "
	const data = "Failed to deserialize the JSON body into the target type: "
	for _, tc := range []struct{ path, body, message string }{
		{"tokens", "[5]", data + "[0]: invalid type: integer `5`, expected a string at line 1 column 2"},
		{"tokens", `["a",]`, syntax + "trailing comma at line 1 column 6"},
		{"tokens", `["a"`, syntax + "EOF while parsing a list at line 1 column 4"},
		{"tokens", "[}", syntax + "[0]: expected value at line 1 column 2"},
		{"confirmations", "[5]", data + "[0]: invalid type: integer `5`, expected variant identifier at line 1 column 2"},
		{"tokens", `["a","b"]`, syntax + "trailing characters at line 1 column 6"},
		{"tokens", `{ "name": {"k":5}}`, data + "name: invalid type: map, expected a string at line 1 column 10"},
		{"tokens", `{"name":true}`, data + "name: invalid type: boolean `true`, expected a string at line 1 column 12"},
		{"tokens", `{"name" 5}`, syntax + "expected `:` at line 1 column 9"},
		{"tokens", `{"ignored":{"bad":}}`, syntax + "ignored: expected value at line 1 column 19"},
		{"confirmations", `[]`, data + "missing field `action` at line 1 column 2"},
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
	status(t, call(a, "POST", "/api/v1/confirmations", `["forget_attachment","x"]`), 403)
}
