package workflow

import (
	"encoding/json/v2"
	"reflect"
	"strings"
	"testing"
)

func TestTemplate(t *testing.T) {
	c := Context{"Fix the bug", "Bug fix", "calin/bug-fix"}
	o := Outputs{"tests": {"output": "1 failed"}, "a": {"summary": "first", "verdict": "approve"}}
	o["a"] = map[string]string{"summary": "second"}
	for src, want := range map[string]string{
		"{{task}}": "Fix the bug", "t={{session.title}}": "t=Bug fix", "{{session.branch}}!": "calin/bug-fix!",
		"out: {{nodes.tests.output}}": "out: 1 failed", "no placeholders": "no placeholders", "": "", "{ single } braces }}": "{ single } braces }}",
		"{{ task }}": "Fix the bug", "{{\ttask\n}}": "Fix the bug", "{{  session.branch}}": "calin/bug-fix", "[{{nodes.tests.missing}}]": "[]",
		"{{ nodes.a.summary }}{{nodes.a.verdict}}": "second",
	} {
		tpl, err := ParseTemplate(src)
		if err != nil || tpl.Render(c, o) != want {
			t.Errorf("%q: %v %q", src, err, tpl.Render(c, o))
		}
		b, err := json.Marshal(tpl)
		var back Template
		if err != nil || json.Unmarshal(b, &back) != nil || !reflect.DeepEqual(tpl, back) {
			t.Errorf("round trip: %s", b)
		}
	}
	o["a"]["summary"] = "{{task}}"
	c.Task = "{{session.title}}"
	tpl, _ := ParseTemplate("{{nodes.a.summary}} {{task}}")
	if tpl.Render(c, o) != "{{task}} {{session.title}}" {
		t.Fatal("rescanned replacement")
	}
}

func TestMalformed(t *testing.T) {
	for _, s := range []string{"{{", "hello {{task", "{{}}", "{{ }}", "{{tasks}}", "{{session}}", "{{session.id}}", "{{nodes.a}}", "{{nodes.a.b.c}}", "{{nodes..b}}", "{{nodes. a.b}}", "{{ta sk}}", "{{{task}}}", "{{ a {{task}}", "{{Task}}"} {
		_, err := ParseTemplate(s)
		if err == nil || !strings.Contains(err.Error(), "{{") {
			t.Error(s)
		}
	}
	for _, s := range []string{"{{ task", "{{" + strings.Repeat("x", 50)} {
		_, err := ParseTemplate("hi " + s)
		if len(s) > 40 {
			s = s[:40] + "…"
		}
		if err.Error() != "`{{` is never closed: `"+s+"`" {
			t.Error(err)
		}
	}
	var tpl Template
	if json.Unmarshal([]byte(`"{{oops}}"`), &tpl) == nil {
		t.Fatal("bad template accepted")
	}
}

func TestVerdict(t *testing.T) {
	words := []string{"approve", "changes", "needs-work"}
	for _, word := range words {
		if !strings.Contains(VerdictInstruction(words), "`"+word+"`") || ExtractVerdict("Done.\nVERDICT: "+word+"\n", words).Word != word {
			t.Error(word)
		}
	}
	for text, want := range map[string]string{"VERDICT: approve": "approve", "Looks good.\n\nVERDICT: approve\n": "approve", "verdict: changes": "changes", "Verdict: approve": "approve", "   VERDICT:   approve   ": "approve", "\tVERDICT:approve": "approve", "VERDICT: needs-work\r\n": "needs-work", "VERDICT: approve\nmore text\nVERDICT: changes": "changes", "VERDICT: changes\nVERDICT: approve": "approve"} {
		if ExtractVerdict(text, words).Port() != want {
			t.Error(text)
		}
	}
	for _, s := range []string{"VERDICT: approve\nVERDICT: maybe", "VERDICT: Approve", "VERDICT: APPROVE", "VERDICT: approve.", "VERDICT: approve now", "VERDICT:", "I think VERDICT: approve", "**VERDICT: approve**", "VERDICT : approve", "", "no verdict at all", "VERDICT: failed"} {
		if ExtractVerdict(s, words).Port() != "failed" {
			t.Error(s)
		}
	}
}
