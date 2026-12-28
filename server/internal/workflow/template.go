package workflow

import (
	"fmt"
	"iter"
	"slices"
	"strings"
	"unicode"
)

type Context struct {
	Task          string `json:"task"`
	SessionTitle  string `json:"session_title"`
	SessionBranch string `json:"session_branch"`
}

type Outputs map[string]map[string]string

type Segment struct {
	Kind   string `json:"kind"`
	Text   string `json:"text,omitempty"`
	Node   string `json:"node,omitempty"`
	Output string `json:"output,omitempty"`
}

type Template struct {
	source   string
	segments []Segment
}

func ParseTemplate(src string) (Template, error) {
	t := Template{source: src}
	for src != "" {
		literal, after, ok := strings.Cut(src, "{{")
		if literal != "" {
			t.segments = append(t.segments, Segment{Kind: "literal", Text: literal})
		}
		if !ok {
			break
		}
		inner, rest, closed := strings.Cut(after, "}}")
		if !closed {
			quote := []rune("{{" + after)
			if len(quote) > 40 {
				quote = append(quote[:40], '…')
			}
			return Template{}, fmt.Errorf("`{{` is never closed: `%s`", string(quote))
		}
		seg, valid := placeholder(strings.TrimSpace(inner))
		if !valid {
			return Template{}, fmt.Errorf("`{{%s}}` is not a placeholder; expected `task`, `session.title`, `session.branch` or `nodes.<id>.<output>`", inner)
		}
		t.segments = append(t.segments, seg)
		src = rest
	}
	return t, nil
}

func placeholder(key string) (Segment, bool) {
	switch key {
	case "task", "session.title", "session.branch":
		return Segment{Kind: strings.ReplaceAll(key, ".", "_")}, true
	}
	parts := strings.SplitN(key, ".", 4)
	if len(parts) != 3 || parts[0] != "nodes" || parts[1] == "" || parts[2] == "" || strings.Contains(key, "{") || strings.IndexFunc(key, unicode.IsSpace) >= 0 {
		return Segment{}, false
	}
	return Segment{Kind: "node_output", Node: parts[1], Output: parts[2]}, true
}

func (t Template) String() string      { return t.source }
func (t Template) Segments() []Segment { return slices.Clone(t.segments) }
func (t Template) References() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for _, s := range t.segments {
			if s.Kind == "node_output" && !yield(s.Node, s.Output) {
				return
			}
		}
	}
}

func (t Template) MarshalText() ([]byte, error) { return []byte(t.source), nil }
func (t *Template) UnmarshalText(data []byte) error {
	p, err := ParseTemplate(string(data))
	if err == nil {
		*t = p
	}
	return err
}

func (t Template) Render(c Context, o Outputs) string { return t.render(c, o, nil) }
func (t Template) render(c Context, o Outputs, previews map[string]string) string {
	var b strings.Builder
	for _, s := range t.segments {
		switch s.Kind {
		case "literal":
			b.WriteString(s.Text)
		case "task":
			b.WriteString(c.Task)
		case "session_title":
			b.WriteString(c.SessionTitle)
		case "session_branch":
			b.WriteString(c.SessionBranch)
		case "node_output":
			value := o[s.Node][s.Output]
			if preview, ok := previews[s.Node]; ok && s.Output == "output" {
				value = preview
			}
			b.WriteString(value)
		}
	}
	return b.String()
}

const VerdictKeyword = "VERDICT"
const FailedPort = "failed"

type Verdict struct {
	Kind string `json:"kind"`
	Word string `json:"word,omitempty"`
}

func (v Verdict) Port() string {
	if v.Kind == "word" {
		return v.Word
	}
	return FailedPort
}

func VerdictInstruction(words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = "`" + w + "`"
	}
	return "End your answer with your verdict alone on its own line, written exactly as `" + VerdictKeyword + ": <word>` where <word> is one of " + strings.Join(quoted, ", ") + "."
}

func ExtractVerdict(text string, words []string) Verdict {
	v := Verdict{Kind: "unrecognized"}
	for line := range strings.Lines(text) {
		head, rest, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok || !strings.EqualFold(head, VerdictKeyword) {
			continue
		}
		v = Verdict{Kind: "unrecognized"}
		if word := strings.TrimSpace(rest); slices.Contains(words, word) {
			v = Verdict{Kind: "word", Word: word}
		}
	}
	return v
}
