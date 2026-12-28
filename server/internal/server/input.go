package server

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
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
	return failure(500, "internal error")
}

func boolQuery(query, name string) (bool, response) {
	values, _ := url.ParseQuery(query)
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

func readJSON[T any](r *http.Request) (T, response) {
	var zero T
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" && !(strings.HasPrefix(media, "application/") && strings.HasSuffix(media, "+json")) {
		return zero, failure(400, "Expected request with `Content-Type: application/json`")
	}
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, defaultBodyLimit))
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return zero, failure(413, "Failed to buffer the request body: length limit exceeded")
	}
	if err != nil {
		return zero, failure(400, "Failed to buffer the request body: "+err.Error())
	}
	v, err := proto.Unmarshal[T](body)
	if err == nil {
		return v, response{}
	}
	e := err.(*proto.DecodeError)
	if strings.HasPrefix(e.Message, "invalid type: sequence, expected struct ") {
		return sequence[T](body, e)
	}
	return zero, jsonFailure(body, e)
}

// Serde accepts an ordered tuple for a struct, in declaration order.
func sequence[T any](body []byte, original *proto.DecodeError) (T, response) {
	var zero T
	typ := reflect.TypeFor[T]()
	var fields []string
	dec := jsontext.NewDecoder(bytes.NewReader(body))
	_, _ = dec.ReadToken()
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if dec.PeekKind() == ']' {
			if f.Type.Kind() == reflect.Pointer {
				break
			}
			suffix := "s"
			if typ.NumField() == 1 {
				suffix = ""
			}
			message := fmt.Sprintf("invalid length %d, expected struct %s with %d element%s", i, typ.Name(), typ.NumField(), suffix)
			_, _ = dec.ReadToken()
			before := body[:dec.InputOffset()]
			return zero, jsonFailure(body, &proto.DecodeError{Message: message, Line: bytes.Count(before, []byte{'\n'}) + 1, Column: len(before) - bytes.LastIndexByte(before, '\n') - 1})
		}
		raw, err := dec.ReadValue()
		if err != nil {
			return zero, jsonFailure(body, original)
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		fields = append(fields, fmt.Sprintf("%q:%s", name, raw))
	}
	if dec.PeekKind() != ']' {
		return zero, jsonFailure(body, original)
	}
	_, _ = dec.ReadToken()
	if _, err := dec.ReadToken(); err != io.EOF {
		return zero, jsonFailure(body, original)
	}
	data := []byte("{" + strings.Join(fields, ",") + "}")
	v, err := proto.Unmarshal[T](data)
	if err != nil {
		return zero, jsonFailure(data, err.(*proto.DecodeError))
	}
	return v, response{}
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
	if e.Line == 0 || strings.HasPrefix(e.Message, "duplicate field ") || strings.HasPrefix(e.Message, "missing field ") {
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
		kind, n := dec.StackIndex(dec.StackDepth())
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
