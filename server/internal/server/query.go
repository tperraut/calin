package server

import (
	"net/url"
	"strconv"
	"strings"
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
	return new(strings.ToValidUTF8(values[0], "�"))
}

func (q *query) integer(name string) *int64 {
	s := q.optional(name)
	if s == nil {
		return nil
	}
	n, err := strconv.ParseInt(*s, 10, 64)
	if err != nil {
		reason := "invalid digit found in string"
		if *s == "" {
			reason = "cannot parse integer from empty string"
		} else if err.(*strconv.NumError).Err == strconv.ErrRange {
			if strings.HasPrefix(*s, "-") {
				reason = "number too small to fit in target type"
			} else {
				reason = "number too large to fit in target type"
			}
		}
		q.fail(name + ": " + reason)
	}
	return &n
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
