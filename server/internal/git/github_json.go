package git

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
)

// unexpected is the error for an answer of `gh` that makes no sense.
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

// decodeAnswer reads JSON into a T and refuses what a plain Unmarshal lets pass: a field that is
// missing, or null, although it is not a pointer. One tagged `absent:"ok"` may be missing, and is
// then empty. Fields T does not have are ignored.
func decodeAnswer[T any](stdout string) (T, error) {
	var answer T
	var tree any
	anyName := jsontext.AllowDuplicateNames(true)
	if err := json.Unmarshal([]byte(stdout), &tree, anyName); err != nil {
		return answer, err
	}
	if err := json.Unmarshal([]byte(stdout), &answer, anyName); err != nil {
		return answer, err
	}
	return answer, complete(tree, reflect.TypeFor[T]())
}

// complete tells whether value has all that a t must have. That it has the right types is known.
func complete(value any, t reflect.Type) error {
	if t.Kind() == reflect.Pointer {
		if value == nil {
			return nil
		}
		return complete(value, t.Elem())
	}
	if value == nil {
		return errors.New("null where a value is needed")
	}
	switch value := value.(type) {
	case []any:
		for _, element := range value {
			if err := complete(element, t.Elem()); err != nil {
				return err
			}
		}
	case map[string]any:
		if t.Kind() == reflect.Map {
			for _, element := range value {
				if err := complete(element, t.Elem()); err != nil {
					return err
				}
			}
			return nil
		}
		return completeFields(value, t)
	}
	return nil
}

func completeFields(object map[string]any, t reflect.Type) error {
	for i := range t.NumField() {
		field := t.Field(i)
		if field.Anonymous {
			if err := completeFields(object, field.Type); err != nil {
				return err
			}
			continue
		}
		name := field.Tag.Get("json")
		value, present := object[name]
		if !present {
			if field.Type.Kind() == reflect.Pointer || field.Tag.Get("absent") == "ok" {
				continue
			}
			return fmt.Errorf("missing field `%s`", name)
		}
		if err := complete(value, field.Type); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// timestamp is GitHub's RFC 3339 time, in Unix milliseconds.
func timestamp(what, at string) (int64, error) {
	parsed, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return 0, notWhatWasAskedFor(what, err)
	}
	return parsed.UnixMilli(), nil
}

func optionalTimestamp(what string, at *string) (*int64, error) {
	if at == nil {
		return nil, nil
	}
	parsed, err := timestamp(what, *at)
	return &parsed, err
}

// orZero is what p points to, or the zero value.
func orZero[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

// filled is s, or nil when it is absent or empty.
func filled(s *string) *string {
	if orZero(s) == "" {
		return nil
	}
	return s
}

// secureLink is link when it is an https address.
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

// withoutNulls are the elements of list that are not null.
func withoutNulls[T any](list []*T) []T {
	out := make([]T, 0, len(list))
	for _, one := range list {
		if one != nil {
			out = append(out, *one)
		}
	}
	return out
}
