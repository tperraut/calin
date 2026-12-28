package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

func TestAxumJSON(t *testing.T) {
	equal(t, jsonMediaType(`Application/problem+json; label="a = b; c"`), true)
	const syntax = "Failed to parse the request body as JSON: "
	const data = "Failed to deserialize the JSON body into the target type: "
	for _, tc := range []struct{ body, want string }{
		{"", syntax + "EOF while parsing a value at line 1 column 0"},
		{"{", syntax + "EOF while parsing an object at line 1 column 1"},
		{"{}", data + "missing field `name` at line 1 column 2"},
		{`{"name":5}`, data + "name: invalid type: integer `5`, expected a string at line 1 column 9"},
		{`{"name":"a","name":"b"}`, data + "duplicate field `name` at line 1 column 18"},
		{"null", data + "invalid type: null, expected struct CreateDeviceTokenRequest at line 1 column 4"},
		{`{"name":}`, syntax + "name: expected value at line 1 column 9"},
		{`{"name":"x"}y`, syntax + "trailing characters at line 1 column 13"},
		{`{"name":"x",}`, syntax + "trailing comma at line 1 column 13"},
		{`{"name":"x`, syntax + "name: EOF while parsing a string at line 1 column 10"},
	} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		_, err := readJSON[proto.CreateDeviceTokenRequest](r)
		equal(t, err.code, 400)
		equal(t, string(err.body), `{"error":"`+tc.want+`"}`)
	}
	for _, typ := range []string{"", "text/plain", "application/xml", "application/json\t; charset=utf-8", "application/json; charset= utf-8", "application/json; charset\t=utf-8"} {
		r := httptest.NewRequest("POST", "/", nil)
		r.Header.Set("Content-Type", typ)
		_, err := readJSON[proto.CreateDeviceTokenRequest](r)
		equal(t, err.code, 400)
		equal(t, string(err.body), "{\"error\":\"Expected request with `Content-Type: application/json`\"}")
	}
	r := httptest.NewRequest("POST", "/", strings.NewReader(strings.Repeat("x", 2097153)))
	r.Header.Set("Content-Type", "application/json")
	_, err := readJSON[proto.CreateDeviceTokenRequest](r)
	equal(t, err.code, 413)
	equal(t, string(err.body), `{"error":"Failed to buffer the request body: length limit exceeded"}`)
	r = httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"abc"}`))
	r.Header.Set("Content-Type", "application/problem+json; charset=UTF-8")
	v, err := readJSON[proto.CreateDeviceTokenRequest](r)
	equal(t, err.code, 0)
	equal(t, v.Name, "abc")
}
func TestStreamingBodyLimit(t *testing.T) {
	const prefix = `{"name":"a"}`
	data := prefix + strings.Repeat(" ", defaultBodyLimit-len(prefix))
	for _, extra := range []int{0, 1000} {
		stream := strings.NewReader(data + strings.Repeat(" ", extra))
		r := httptest.NewRequest("POST", "/", stream)
		r.ContentLength = -1
		r.Header.Set("Content-Type", "application/json")
		_, bad := readJSON[proto.CreateDeviceTokenRequest](r)
		if extra == 0 {
			equal(t, bad.code, 0)
		} else {
			equal(t, bad.code, 413)
			equal(t, stream.Len(), extra-1)
		}
	}
}

func TestCoreErrors(t *testing.T) {
	for kind, want := range map[core.ErrorKind]int{core.Invalid: 400, core.Missing: 404, core.NotFound: 404, core.Conflict: 409, core.IO: 500, core.Encoding: 500, core.Closed: 500, core.Git: 500, core.Corrupt: 500, core.Index: 500, core.InUse: 500} {
		res := coreFailure(&core.Error{Kind: kind, Message: "detail"})
		equal(t, res.code, want)
		if want == 500 {
			equal(t, string(res.body), `{"error":"internal error"}`)
		} else {
			equal(t, string(res.body), `{"error":"detail"}`)
		}
	}
}
func TestBadQuery(t *testing.T) {
	for _, q := range []string{"full=%", "full=true;", "full=false&full=%"} {
		_, bad := boolQuery(q, "full")
		equal(t, bad.code, 400)
	}
	_, err := boolQuery("full=wrong", "full")
	equal(t, err.code, 400)
	equal(t, string(err.body), "{\"error\":\"Failed to deserialize query string: full: provided string was not `true` or `false`\"}")
}

func TestManagerErrorPrivacy(t *testing.T) {
	logs := logged(t)
	failure := core.GitFailure(&git.CommandError{Command: "git show private-path", Stderr: "fatal: private-path missing"})
	result := coreFailure(failure)
	equal(t, result.code, 500)
	equal(t, strings.Contains(string(result.body), "private-path"), false)
	equal(t, strings.Contains(logs.String(), "private-path"), false)
	requireLog(t, logs, "ERROR", "request failed", "git")
}
