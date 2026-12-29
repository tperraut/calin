package git

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

func unexpected(what, detail string) error { return &CommandError{"gh " + what, detail} }

func notWhatWasAskedFor(what string, err error) error {
	return unexpected(what, "its output is not what was asked for: "+err.Error())
}

func parseAnswer[T any](what, stdout string) (T, error) {
	answer, err := decodeAnswer[T](stdout)
	if err != nil {
		return answer, notWhatWasAskedFor(what, err)
	}
	return answer, nil
}

// decodeAnswer reads JSON into a T and refuses what a plain Unmarshal lets pass: a field that comes
// twice, is missing, or is null although it is not a pointer. One tagged `absent:"ok"` may be
// missing, and is then empty. Fields T does not have are ignored.
func decodeAnswer[T any](stdout string) (T, error) {
	var answer T
	anyName := jsontext.AllowDuplicateNames(true)
	if err := json.Unmarshal([]byte(stdout), &answer, anyName); err != nil {
		return answer, err
	}
	return answer, complete(jsontext.NewDecoder(strings.NewReader(stdout), anyName), reflect.TypeFor[T]())
}

func complete(in *jsontext.Decoder, t reflect.Type) error {
	for t.Kind() == reflect.Pointer {
		if in.PeekKind() == 'n' {
			return in.SkipValue()
		}
		t = t.Elem()
	}
	kind := in.PeekKind()
	switch {
	case kind == 'n':
		return errors.New("null where a value is needed")
	case kind == '[':
		return inside(in, func() error { return complete(in, t.Elem()) })
	case kind == '{' && t.Kind() == reflect.Struct:
		return completeFields(in, t)
	case kind == '{':
		return inside(in, func() error {
			if err := in.SkipValue(); err != nil {
				return err
			}
			return complete(in, t.Elem())
		})
	}
	return in.SkipValue()
}

// inside reads an object or an array, each of its members with read.
func inside(in *jsontext.Decoder, read func() error) error {
	_, err := in.ReadToken()
	for err == nil && in.PeekKind() != ']' && in.PeekKind() != '}' {
		err = read()
	}
	if err == nil {
		_, err = in.ReadToken()
	}
	return err
}

func completeFields(in *jsontext.Decoder, t reflect.Type) error {
	fields, seen := reflect.VisibleFields(t), map[string]bool{}
	err := inside(in, func() error {
		token, err := in.ReadToken()
		if err != nil {
			return err
		}
		name := token.String()
		at := slices.IndexFunc(fields, func(field reflect.StructField) bool {
			return !field.Anonymous && field.Tag.Get("json") == name
		})
		switch {
		case at < 0:
			return in.SkipValue()
		case seen[name]:
			return fmt.Errorf("duplicate field `%s`", name)
		}
		seen[name] = true
		if err := complete(in, fields[at].Type); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	})
	for _, field := range fields {
		name := field.Tag.Get("json")
		if err == nil && name != "" && !seen[name] && field.Type.Kind() != reflect.Pointer && field.Tag.Get("absent") != "ok" {
			err = fmt.Errorf("missing field `%s`", name)
		}
	}
	return err
}

func timestamp(what, at string) (int64, error) {
	milli, err := unixMilli(at)
	if err != nil {
		return 0, notWhatWasAskedFor(what, err)
	}
	return milli, nil
}

func optionalTimestamp(what string, at *string) (*int64, error) {
	if at == nil {
		return nil, nil
	}
	parsed, err := timestamp(what, *at)
	return &parsed, err
}

func orZero[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

func filled(s *string) *string {
	if orZero(s) == "" {
		return nil
	}
	return s
}

func secureLink(link *string) *string {
	if strings.HasPrefix(orZero(link), "https://") {
		return link
	}
	return nil
}

func mapped[T, U any](list []T, f func(T) U) []U {
	out := make([]U, 0, len(list))
	for _, one := range list {
		out = append(out, f(one))
	}
	return out
}

func tryMapped[T, U any](list []T, f func(T) (U, error)) ([]U, error) {
	out := make([]U, 0, len(list))
	for _, one := range list {
		made, err := f(one)
		if err != nil {
			return nil, err
		}
		out = append(out, made)
	}
	return out, nil
}

func withoutNulls[T any](list []*T) []T {
	out := make([]T, 0, len(list))
	for _, one := range list {
		if one != nil {
			out = append(out, *one)
		}
	}
	return out
}
