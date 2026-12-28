package workflow

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type location struct {
	incomplete bool
	line       int
	what       string
	subject    Subject
	lines      map[string]int
	reported   map[string]bool
	branches   []location
}

func (l location) at(k string) int { return cmp.Or(l.lines[k], l.line) }

type reader struct {
	location
	p      *Problems
	keys   []string
	values map[string]*raw
}

func mapping(v *raw, what string, s Subject, p *Problems) *reader {
	if v.kind != "a mapping" {
		p.add(v.line, s, "%s must be a mapping, found %s", what, v.kind)
		return nil
	}
	r := &reader{location: location{line: v.line, what: what, subject: s, lines: map[string]int{}, reported: map[string]bool{}}, values: map[string]*raw{}, p: p}
	for i := 0; i < len(v.children); i += 2 {
		k := v.children[i]
		if k.kind != "a string" {
			p.add(k.line, s, "%s: keys must be strings, found %s", what, k.kind)
			continue
		}
		r.keys = append(r.keys, k.value)
		r.lines[k.value] = k.line
		r.values[k.value] = v.children[i+1]
	}
	return r
}

func (r *reader) allow(keys []string, context string) {
	for _, key := range r.keys {
		if !slices.Contains(keys, key) {
			r.p.add(r.lines[key], r.subject, "%s: unknown key `%s`%s; allowed keys are %s", r.what, key, context, strings.Join(keys, ", "))
		}
	}
}

func (r *reader) fail(key string, line int, msg string) {
	r.reported[key] = true
	r.p.add(line, r.subject, "%s: %s", r.what, msg)
}

func (r *reader) get(k, kind, expected string, required bool) *raw {
	v := r.values[k]
	if v == nil {
		if required {
			r.fail(k, r.line, "missing required key `"+k+"`")
		}
		return nil
	}
	if v.kind != kind && !(kind == "a number" && v.kind == "an integer") {
		r.fail(k, r.at(k), fmt.Sprintf("`%s` must be %s, found %s", k, expected, v.kind))
		return nil
	}
	return v
}

func (r *reader) text(k string, required bool) *string {
	if v := r.get(k, "a string", "a string", required); v != nil {
		return &v.value
	}
	return nil
}

func (r *reader) template(k string, required bool) *Template {
	if s := r.text(k, required); s != nil {
		t, err := ParseTemplate(*s)
		if err == nil {
			return &t
		}
		r.fail(k, r.at(k), fmt.Sprintf("`%s`: %s", k, err))
	}
	if required {
		return &Template{}
	}
	return nil
}

func (r *reader) boolean(k string, fallback bool) bool {
	if v := r.get(k, "a boolean", "`true` or `false`", false); v != nil {
		return v.value == "true"
	}
	return fallback
}

func (r *reader) integer(k string, max, fallback uint64, required bool) uint64 {
	if v := r.get(k, "an integer", fmt.Sprintf("an integer from 1 to %d", max), required); v != nil {
		i, err := strconv.ParseUint(v.value, 10, 64)
		if err == nil && i > 0 && i <= max {
			return i
		}
		r.fail(k, r.at(k), fmt.Sprintf("`%s` must be from 1 to %d, found %s", k, max, v.value))
	}
	return fallback
}

func (r *reader) list(k string) []*raw {
	if v := r.get(k, "a list", "a list", true); v != nil {
		return v.children
	}
	return nil
}

func (r *reader) strings(k string) []string {
	v := r.get(k, "a list", "a list of strings", false)
	if v == nil {
		return nil
	}
	out := make([]string, 0, len(v.children))
	for _, item := range v.children {
		if item.kind != "a string" {
			r.fail(k, item.line, fmt.Sprintf("every entry of `%s` must be a string, found %s", k, item.kind))
		} else {
			out = append(out, item.value)
		}
	}
	if r.reported[k] {
		return nil
	}
	return out
}
