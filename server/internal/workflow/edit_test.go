package workflow

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"testing"
)

func TestRenderDraft(t *testing.T) {
	b := jsontext.Value(`{"nodes":[{"type":"start","id":"start"},{"prompt":"{{task}}","id":"work","type":"agent"},{"type":"end","id":"end"}],"name":"Try","version":1,"edges":[{"to":"work","from":"start"},{"to":"end","from":"work.done"}]}`)
	src, err := RenderDraft(b)
	if err != nil {
		t.Fatal(err)
	}
	if src != `version: 1
name: Try
nodes:
- id: start
  type: start
- id: work
  type: agent
  prompt: '{{task}}'
- id: end
  type: end
edges:
- from: start
  to: work
- from: work.done
  to: end
` {
		t.Error(src)
	}
	valid(t, src)
	if _, err := RenderDraft(jsontext.Value(`"x"`)); err == nil {
		t.Fatal("scalar draft")
	}
	src, err = RenderDraft(jsontext.Value(`{"nodes":[{"branches":[{"repos":["yes","true","42"],"prompt":"a\nb\n","id":"a"}],"type":"parallel","id":"p"}]}`))
	if err != nil || src != `nodes:
- id: p
  type: parallel
  branches:
  - id: a
    prompt: |
      a
      b
    repos:
    - yes
    - 'true'
    - '42'
` {
		t.Error(src, err)
	}
}

func TestComments(t *testing.T) {
	for _, s := range []string{"# why\n" + basic, strings.Replace(basic, "name: Quick", "name: Quick # short", 1)} {
		if !HasComments(s) {
			t.Error(s)
		}
	}
	for _, s := range []string{basic, strings.Replace(basic, "{{task}}", "# Task {{task}}", 1), "prompt: |\n  # Heading\n  text\n", "name: ["} {
		if HasComments(s) {
			t.Error(s)
		}
	}
}

func TestEmojiDraft(t *testing.T) {
	for value, rendered := range map[string]string{
		"🚀":             "🚀\n",
		"a 🚀 ":          "'a 🚀 '\n",
		"🚀\nx":          "|-\n  🚀\n  x\n",
		"🚀\nx\n":        "|\n  🚀\n  x\n",
		"🚀 \nx\n":       "\"🚀 \\nx\\n\"\n",
		"🚀\nx\n\n":      "|+\n  🚀\n  x\n\n",
		"\ue000🚀\ue000": "\ue000🚀\ue000\n",
	} {
		data, err := json.Marshal(map[string]string{"name": value, "🚀": value})
		if err != nil {
			t.Fatal(err)
		}
		got, err := RenderDraft(data)
		if want := "name: " + rendered + "🚀: " + rendered; err != nil || got != want {
			t.Errorf("%q: got %q want %q (%v)", value, got, want, err)
		}
	}
}
