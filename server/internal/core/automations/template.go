package automations

import (
	"calin/internal/core"
	"fmt"
	"slices"
	"strings"
)

type Variables int

const (
	ScheduleVars Variables = 1
	ItemVars     Variables = 6
)

var placeholders = []string{"date", "number", "title", "body", "url", "author"}

type Values struct{ Date, Number, Title, Body, URL, Author string }
type segment struct {
	literal string
	index   int
}
type Template struct {
	parts []segment
	tail  string
}

func ParseTemplate(src string, allowed Variables) (Template, error) {
	var tmpl Template
	for {
		literal, rest, found := strings.Cut(src, "{{")
		if !found {
			tmpl.tail = src
			return tmpl, nil
		}
		name, tail, ok := strings.Cut(rest, "}}")
		if !ok {
			text := "{{" + rest
			excerpt := core.FirstChars(text, 40)
			if excerpt != text {
				excerpt += "..."
			}
			return Template{}, fmt.Errorf("`{{` is never closed in the prompt: `%s`", excerpt)
		}
		name = strings.TrimSpace(name)
		offered := placeholders[:allowed]
		i := slices.Index(offered, name)
		if i < 0 {
			return Template{}, fmt.Errorf("the prompt uses `{{%s}}`, which this trigger does not offer (it offers {{%s}})", name, strings.Join(offered, "}}, {{"))
		}
		tmpl.parts = append(tmpl.parts, segment{literal, i})
		src = tail
	}
}
func (t Template) Render(v Values) string {
	values := [...]string{v.Date, v.Number, v.Title, v.Body, v.URL, v.Author}
	var b strings.Builder
	for _, part := range t.parts {
		b.WriteString(part.literal)
		b.WriteString(values[part.index])
	}
	b.WriteString(t.tail)
	return b.String()
}
