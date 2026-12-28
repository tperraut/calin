package server

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"calin/internal/core"
	"calin/internal/proto"
)

func coreFailure(err error) response {
	if e, ok := errors.AsType[*core.Error](err); ok {
		switch e.Kind {
		case core.Invalid:
			return failure(400, e.Message)
		case core.Missing, core.NotFound:
			return failure(404, e.Message)
		case core.Conflict:
			return failure(409, e.Message)
		case core.Closed, core.InUse, core.Corrupt, core.Git, core.IO, core.Index, core.Encoding:
		}
	}
	return internalError("request failed", err)
}

var formEscapes = regexp.MustCompile(`%[0-9A-Fa-f]{2}|%|;`)

func formQuery(query string) url.Values {
	values, err := url.ParseQuery(query)
	if err == nil {
		return values
	}
	// url::form_urlencoded treats semicolons and stray percent signs as data.
	query = formEscapes.ReplaceAllStringFunc(query, func(s string) string {
		if len(s) == 1 {
			return url.QueryEscape(s)
		}
		return s
	})
	values, _ = url.ParseQuery(query)
	return values
}

func boolQuery(query, name string) (bool, response) {
	values := formQuery(query)
	items := values[name]
	const prefix = "Failed to deserialize query string: "
	if len(items) > 1 {
		return false, failure(400, prefix+"duplicate field `"+name+"`")
	}
	if len(items) == 0 || items[0] == "false" {
		return false, response{}
	}
	if items[0] == "true" {
		return true, response{}
	}
	return false, failure(400, prefix+name+": provided string was not `true` or `false`")
}

const defaultBodyLimit = 2 << 20

var invalidSpacing = regexp.MustCompile(`[ \t][;=]|=[ \t]`)
var quotedParameter = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)

func jsonMediaType(raw string) bool {
	media, _, err := mime.ParseMediaType(raw)
	if err != nil || invalidSpacing.MatchString(quotedParameter.ReplaceAllString(raw, `""`)) {
		return false
	}
	subtype, ok := strings.CutPrefix(media, "application/")
	return ok && (subtype == "json" || len(subtype) > len("+json") && strings.HasSuffix(subtype, "+json"))
}

func jsonFailure(body []byte, e *proto.DecodeError) response {
	prefix := "Failed to parse the request body as JSON: "
	for _, kind := range []string{"invalid type:", "invalid value:", "invalid length ", "missing field ", "duplicate field ", "unknown variant ", "unknown field "} {
		if strings.HasPrefix(e.Message, kind) {
			prefix = "Failed to deserialize the JSON body into the target type: "
			break
		}
	}
	return failure(400, prefix+errorPath(body, e)+e.Error())
}

// axum uses serde_path_to_error. Recover the path only for failed requests.
func errorPath(body []byte, e *proto.DecodeError) string {
	if e.Line == 0 || e.Message == "expected `:`" || strings.HasPrefix(e.Message, "duplicate field ") || strings.HasPrefix(e.Message, "missing field ") {
		return ""
	}
	pos := 0
	for n := 1; n < e.Line; n++ {
		pos += bytes.IndexByte(body[pos:], '\n') + 1
	}
	pos += e.Column
	dec := jsontext.NewDecoder(bytes.NewReader(body), jsontext.AllowDuplicateNames(true))
	var key string
	for dec.InputOffset() < int64(pos) {
		token, err := dec.ReadToken()
		if err != nil {
			break
		}
		if dec.StackDepth() == 0 {
			key = ""
			break
		}
		if dec.StackDepth() > 1 {
			continue
		}
		kind, n := dec.StackIndex(1)
		if kind == '{' && n%2 == 1 {
			key = token.String()
		} else if int(dec.InputOffset()) < pos {
			key = ""
		}
	}
	if key != "" {
		return key + ": "
	}
	return ""
}
func jsonBytes(r *http.Request, limit int64) ([]byte, response) {
	if !jsonMediaType(r.Header.Get("Content-Type")) {
		return nil, failure(400, "Expected request with `Content-Type: application/json`")
	}
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, limit))
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return nil, failure(413, "Failed to buffer the request body: length limit exceeded")
	}
	if err != nil {
		return nil, failure(400, "Failed to buffer the request body: "+err.Error())
	}
	return body, response{}
}

func readJSON[T any](r *http.Request) (T, response) { return readLimitedJSON[T](r, defaultBodyLimit) }
func readLimitedJSON[T any](r *http.Request, limit int64) (T, response) {
	var zero T
	data, bad := jsonBytes(r, limit)
	if bad.code != 0 {
		return zero, bad
	}
	v, err := proto.Unmarshal[T](data)
	if err != nil {
		return zero, jsonFailure(data, err.(*proto.DecodeError))
	}
	return v, response{}
}

func readObject[T any](r *http.Request, subject string) (T, response) {
	var zero T
	data, bad := jsonBytes(r, defaultBodyLimit)
	if bad.code != 0 {
		return zero, bad
	}
	value, err := proto.Canonical(data)
	if err != nil {
		return zero, jsonFailure(data, err.(*proto.DecodeError))
	}
	if value.Kind() != '{' {
		return zero, failure(400, subject+" must be a JSON object")
	}
	v, err := proto.Unmarshal[T](value)
	if err != nil {
		return zero, failure(400, err.(*proto.DecodeError).Message)
	}
	return v, response{}
}
