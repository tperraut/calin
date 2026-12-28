package server

import (
	"bytes"
	"encoding/json/jsontext"
	"fmt"
	"reflect"
	"strings"

	"calin/internal/proto"
)

// Serde also accepts a struct's fields in declaration order. The first
// element of an internally tagged enum chooses the remaining fields.
var actionTypes = map[string]proto.ConfirmAction{
	"merge":             new(proto.ConfirmMerge),
	"comment":           new(proto.ConfirmComment),
	"issue_state":       new(proto.ConfirmIssueState),
	"mark_ready":        new(proto.ConfirmMarkReady),
	"request_review":    new(proto.ConfirmRequestReview),
	"rerun":             new(proto.ConfirmRerun),
	"project_add":       new(proto.ConfirmProjectAdd),
	"project_move":      new(proto.ConfirmProjectMove),
	"remove_worktrees":  new(proto.ConfirmRemoveWorktrees),
	"clean_up":          new(proto.ConfirmCleanUp),
	"delete_attachment": new(proto.ConfirmDeleteAttachment),
	"forget_attachment": new(proto.ConfirmForgetAttachment),
	"save_workflow":     new(proto.ConfirmSaveWorkflow),
	"commit_home_repos": new(proto.ConfirmCommitHomeRepos),
}

func sequenceError(body []byte, pos int, index int, message string) response {
	before := body[:pos]
	e := &proto.DecodeError{Message: message, Line: bytes.Count(before, []byte{'\n'}) + 1, Column: len(before) - bytes.LastIndexByte(before, '\n') - 1}
	return formattedError(e, indexPath(index))
}

func indexPath(index int) string {
	if index < 0 {
		return ""
	}
	return fmt.Sprintf("[%d]: ", index)
}

func sequence[T any](body []byte, original *proto.DecodeError) (T, response) {
	var zero T
	typ := reflect.TypeFor[T]()
	tagged := typ == reflect.TypeFor[proto.ConfirmAction]()
	if typ.Kind() != reflect.Struct && !tagged {
		return zero, jsonFailure(body, original)
	}
	dec := jsontext.NewDecoder(bytes.NewReader(body))
	_, _ = dec.ReadToken()
	var fields []string
	var offsets []int
	for dec.PeekKind() != ']' {
		i := len(fields)
		raw, err := dec.ReadValue()
		if err != nil {
			return zero, sequenceSyntax(body, i, original)
		}
		pos := int(dec.InputOffset()) - len(raw)
		offsets = append(offsets, pos)
		name := "action"
		if tagged && i == 0 {
			tag, _ := jsontext.NewDecoder(bytes.NewReader(raw)).ReadToken()
			variant := actionTypes[tag.String()]
			if variant == nil {
				_, err := proto.Unmarshal[T]([]byte(`{"action":` + string(raw) + "}"))
				if err == nil {
					return zero, jsonFailure(body, original)
				}
				e := err.(*proto.DecodeError)
				return zero, sequenceError(body, pos+max(0, e.Column-len(`{"action":`)), 0, e.Message)
			}
			typ = reflect.TypeOf(variant).Elem()
		} else {
			j := i
			if tagged {
				j--
			}
			if j >= typ.NumField() {
				return zero, sequenceError(body, pos+1, -1, "trailing characters")
			}
			name, _, _ = strings.Cut(typ.Field(j).Tag.Get("json"), ",")
		}
		fields = append(fields, fmt.Sprintf("%q:%s", name, raw))
	}
	_, _ = dec.ReadToken()
	if int(dec.InputOffset()) < len(bytes.TrimRight(body, " \t\r\n")) {
		return zero, sequenceSyntax(body, len(fields), original)
	}
	if tagged && len(fields) == 0 {
		return zero, sequenceError(body, int(dec.InputOffset()), -1, "missing field `action`")
	}
	if !tagged && len(fields) < typ.NumField() && typ.Field(len(fields)).Type.Kind() != reflect.Pointer {
		suffix := "s"
		if typ.NumField() == 1 {
			suffix = ""
		}
		message := fmt.Sprintf("invalid length %d, expected struct %s with %d element%s", len(fields), typ.Name(), typ.NumField(), suffix)
		return zero, sequenceError(body, int(dec.InputOffset()), -1, message)
	}
	data := []byte("{" + strings.Join(fields, ",") + "}")
	v, err := proto.Unmarshal[T](data)
	if err == nil {
		return v, response{}
	}
	e := err.(*proto.DecodeError)
	if e.Line == 0 {
		return zero, jsonFailure(data, e)
	}
	offset := e.Column - 1
	for i, f := range fields {
		if offset <= len(f) {
			return zero, sequenceError(body, offsets[i]+max(0, offset-strings.IndexByte(f, ':')-1), i, e.Message)
		}
		offset -= len(f) + 1
	}
	return zero, jsonFailure(data, e)
}

func sequenceSyntax(body []byte, index int, original *proto.DecodeError) response {
	if _, err := proto.Canonical(body); err != nil {
		e := err.(*proto.DecodeError)
		if e.Message == "expected value" {
			return formattedError(e, indexPath(index))
		}
		return formattedError(e, "")
	}
	return jsonFailure(body, original)
}
