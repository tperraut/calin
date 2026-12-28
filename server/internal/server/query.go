package server

import (
	"encoding/json/v2"
	"net/url"
	"strconv"
	"strings"

	"calin/internal/proto"
	"calin/internal/text"
)

type query struct {
	values url.Values
	bad    response
}

func (r *request) query() query { return query{values: formQuery(r.URL.RawQuery)} }

func (q *query) fail(message string) {
	if q.bad.code == 0 {
		q.bad = failure(400, "Failed to deserialize query string: "+message)
	}
}

func (q *query) optional(name string) *string {
	values := q.values[name]
	if len(values) == 0 {
		return nil
	}
	if len(values) > 1 {
		q.fail("duplicate field `" + name + "`")
	}
	return new(text.Lossy([]byte(values[0])))
}

func (q *query) integer(name string) *int64 {
	s := q.optional(name)
	if s == nil {
		return nil
	}
	n, err := strconv.ParseInt(*s, 10, 64)
	q.numberError(name, *s, err)
	return &n
}

func (q *query) number(name string) *uint32 {
	s := q.optional(name)
	if s == nil {
		return nil
	}
	n, err := unsigned(*s, 32)
	q.numberError(name, *s, err)
	return new(uint32(n))
}

func (q *query) numberError(name, raw string, err error) {
	if err != nil {
		reason := "invalid digit found in string"
		if raw == "" {
			reason = "cannot parse integer from empty string"
		} else if err.(*strconv.NumError).Err == strconv.ErrRange {
			if strings.HasPrefix(raw, "-") {
				reason = "number too small to fit in target type"
			} else {
				reason = "number too large to fit in target type"
			}
		}
		q.fail(name + ": " + reason)
	}
}

func (q *query) text(name string) string {
	if v := q.optional(name); v != nil {
		return *v
	}
	return ""
}

func (q *query) required(name string) string {
	if v := q.optional(name); v != nil {
		return *v
	}
	q.fail("missing field `" + name + "`")
	return ""
}

func (q *query) flag(name string) bool {
	s := q.optional(name)
	if s == nil || *s == "false" {
		return false
	}
	if *s != "true" {
		q.fail(name + ": provided string was not `true` or `false`")
		return false
	}
	return true
}

func (q *query) nonempty(name string) *string {
	if v := q.optional(name); v != nil && *v != "" {
		return v
	}
	return nil
}

func enum[T ~string](q *query, name string, fallback T) T {
	raw := q.optional(name)
	if raw == nil {
		return fallback
	}
	data, _ := json.Marshal(*raw)
	value, err := proto.Unmarshal[T](data)
	if err != nil {
		q.fail(name + ": " + err.(*proto.DecodeError).Message)
	}
	return value
}

func requiredEnum[T ~string](q *query, name string) T {
	if !q.values.Has(name) {
		q.fail("missing field `" + name + "`")
	}
	return enum[T](q, name, "")
}

func unsigned(s string, bits int) (uint64, error) {
	return strconv.ParseUint(strings.TrimPrefix(s, "+"), 10, bits)
}
