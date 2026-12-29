package agents

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"path/filepath"
	"strconv"
	"strings"

	"calin/internal/proto"
)

type obj map[string]any

func parse(line string) any {
	canonical, err := proto.Canonical([]byte(line))
	if err != nil {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(canonical))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return nil
	}
	return v
}

func raw(v any) jsontext.Value {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		panic(err)
	}
	return bytes.TrimSpace(b.Bytes())
}

func object(v any) obj {
	if m, ok := v.(obj); ok {
		return m
	}
	m, _ := v.(map[string]any)
	return m
}

func array(v any) []any { a, _ := v.([]any); return a }

func textPtr(v any) *string {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	return &s
}

func textOr(v any, fallback string) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fallback
}

func (m obj) child(k string) obj { return object(m[k]) }

func (m obj) str(k string) string { return textOr(m[k], "") }

func (m obj) has(k string) bool { _, ok := m[k]; return ok }

func uintPtr(v any) *uint64 {
	n, ok := v.(json.Number)
	if !ok {
		return nil
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	if err != nil {
		return nil
	}
	return &u
}

func unsigned(v any) uint64 {
	if n := uintPtr(v); n != nil {
		return *n
	}
	return 0
}

func integer(v any) *int64 {
	n, ok := v.(json.Number)
	if !ok {
		return nil
	}
	i, err := n.Int64()
	if err != nil {
		return nil
	}
	return &i
}

func number(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	return f, err == nil
}

func seconds(v any) *int64 {
	if i := integer(v); i != nil {
		return new(*i * 1000)
	}
	return nil
}

func clip(text string, limit int) string {
	text = strings.TrimSpace(text)
	for i := range text {
		if limit == 0 {
			return text[:i] + "…"
		}
		limit--
	}
	return text
}

func rooted(dir, path string) string {
	if filepath.IsAbs(path) || dir == "" {
		return path
	}
	return strings.TrimSuffix(dir, "/") + "/" + path
}
