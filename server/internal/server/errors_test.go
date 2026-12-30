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

func TestErrorPaths(t *testing.T) {
	a := open(t, config(t, nil))
	const syntax = "Failed to parse the request body as JSON: "
	const data = "Failed to deserialize the JSON body into the target type: "
	for _, tc := range []struct{ path, body, message string }{
		{"tokens", `{ "name": {"k":5}}`, data + "name: invalid type: map, expected a string at line 1 column 10"},
		{"tokens", `{"name":true}`, data + "name: invalid type: boolean `true`, expected a string at line 1 column 12"},
		{"tokens", `{"name" 5}`, syntax + "expected `:` at line 1 column 9"},
		{"tokens", `{"ignored":{"bad":}}`, syntax + "ignored: expected value at line 1 column 19"},
		{"confirmations", `{"action":"bogus"}`, data + "action: unknown variant `bogus`, expected one of `merge`, `comment`, `issue_state`, `mark_ready`, `request_review`, `rerun`, `project_add`, `project_move`, `remove_worktrees`, `clean_up`, `delete_attachment`, `forget_attachment`, `save_workflow`, `commit_home_repos`, `update` at line 1 column 17"},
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

func TestValuePaths(t *testing.T) {
	m := manage(t, managedOptions{})
	for _, tc := range []struct{ path, body, message string }{
		{"sessions", `{"prompt":"x","repos":[{}]}`, "repos[0]: missing field `repo_id` at line 1 column 25"},
		{"sessions", `{"prompt":"x","repos":[{"repo_id":3,"mode":"read"}]}`, "repos[0].repo_id: invalid type: integer `3`, expected a string at line 1 column 35"},
		{"sessions", `{"prompt":"x","repos":[{"repo_id":"a","mode":"bad"}]}`, "repos[0].mode: unknown variant `bad`, expected one of `write`, `read`, `live` at line 1 column 50"},
		{"sessions", `{"prompt":"x","repos":[{"repo_id":"a","repo_id":"b","mode":"read"}]}`, "repos[0]: duplicate field `repo_id` at line 1 column 47"},
		{"sessions", `{"prompt":"x","repos":[{"repo_id":"a","mode":"read"},5]}`, "repos[1]: invalid type: integer `5`, expected struct AttachRepoRequest at line 1 column 54"},
		{"sessions", `{"prompt":"x","repos":{"a":1}}`, "repos: invalid type: map, expected a sequence at line 1 column 22"},
		{"sessions", `{"prompt":"x","attachments":["a",1]}`, "attachments[1]: invalid type: integer `1`, expected a string at line 1 column 34"},
		{"sessions", `{"prompt":"x","attachments":[{}]}`, "attachments[0]: invalid type: map, expected a string at line 1 column 29"},
		{"sessions", `{"prompt":"x","prompt":"y"}`, "duplicate field `prompt` at line 1 column 22"},
		{"sessions", `{"prompt":"x","ignored":{"a":[1,{"b":2}]},"attachments":[ 1 ]}`, "attachments[0]: invalid type: integer `1`, expected a string at line 1 column 59"},
		{"sessions", `{"prompt":"x","repos":[{"repo_id":"a","mode":"read","mode":"write"}]}`, "repos[0]: duplicate field `mode` at line 1 column 58"},
		{"sessions", `{"repos":[{"repo_id":"a","mode":"read"}]}`, "missing field `prompt` at line 1 column 41"},
		{"sessions", `{"prompt":"x","repos":[{"repo_id":"a","mode":{"read":1}}]}`, "repos[0].mode.read: invalid type: integer `1`, expected unit at line 1 column 54"},
		{"sessions", `{"prompt":"x","permission_mode":"zz"}`, "permission_mode: unknown variant `zz`, expected one of `ask`, `accept_edits`, `autonomous` at line 1 column 36"},
		{"automations", `{"name":"a","trigger":{"kind":"zz"}}`, "trigger.kind: unknown variant `zz`, expected one of `schedule`, `issue`, `pull_request` at line 1 column 34"},
		{"automations", `{"name":"a","trigger":{"kind":"schedule","times":[1]}}`, "trigger: missing field `cron` at line 1 column 54"},
		{"automations", `{}`, "missing field `name` at line 1 column 2"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			err := read[proto.ApiError](t, m.call("POST", "/"+tc.path, tc.body), 400)
			equal(t, err.Error, "Failed to deserialize the JSON body into the target type: "+tc.message)
		})
	}
}
