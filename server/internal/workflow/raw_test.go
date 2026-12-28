package workflow

import (
	"strings"
	"testing"
)

func TestRaw(t *testing.T) {
	doc, p := read("a: 1\nb:\n  - { x: yes, y: 2.5 }\n  - null\n")
	if p != nil {
		t.Fatal(p)
	}
	seq := doc.children[3]
	m := seq.children[0]
	if doc.children[0].line != 1 || seq.line != 3 || seq.children[1].line != 4 || seq.children[1].kind != "null" || m.children[1].value != "yes" || m.children[1].kind != "a string" || m.children[3].kind != "a number" || m.children[3].line != 3 {
		t.Fatal("wrong scalar or position")
	}
}

func TestRawErrors(t *testing.T) {
	for s, fragment := range map[string]string{"a: 1\nb: [1, 2\n": "invalid YAML", "a: 1\na: 2\n": "duplicate"} {
		_, p := read(s)
		if p == nil || p.Line == nil || *p.Line != 2 || !strings.Contains(p.Message, fragment) {
			t.Error(p)
		}
	}
}

func TestYAMLLimits(t *testing.T) {
	for src, want := range map[string]string{
		strings.Repeat("#", 1048577) + "\n": "the file is empty; expected a mapping with `version`, `name`, `nodes` and `edges`",
		"a: &a [" + strings.Repeat("x,", 2000) + "]\nb: [" + strings.Repeat("*a,", 2000) + "]\n": "line 2: invalid YAML: budget breached: Nodes { nodes: 250001 } at line 1, column 3750 (defined at line 1, column 7) (used at line 2, column 374)",
		"a: &a x\nb: [" + strings.Repeat("*a,", 50001) + "]\n":                                   "line 2: invalid YAML: budget breached: Aliases { aliases: 50001 } at line 2, column 150005",
	} {
		_, p := Parse("test", src)
		if p.Error() != want {
			t.Error(p)
		}
	}
}
