package agents

import (
	"strings"
	"testing"

	"calin/internal/proto"
)

func TestCLIJSON(t *testing.T) {
	for _, pair := range [][2]string{{"[", "]"}, {`{"a":`, "}"}} {
		for _, n := range []int{126, 127, 128, 129} {
			line := strings.Repeat(pair[0], n) + "0" + strings.Repeat(pair[1], n)
			if (parse(line) != nil) != (n < 128) {
				t.Errorf("serde depth %s %d", pair[0], n)
			}
		}
	}
	for _, bad := range []string{`1e999`, `"\ud83d"`, `"\udc00"`, `{"\ud800":1}`, `"\ud83d\u0041"`, strings.Repeat("[", 125) + "0" + strings.Repeat("]", 125)} {
		c := newClaude("/work", "x")
		feed(c, useTool("a", "Bash", obj{}))
		line := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","content":` + bad + `}]}}`
		if out := c.line(line).outputs; len(out) != 0 {
			t.Errorf("accepted %q", bad)
		}
		if out := feed(c, toolResult("a", "valid")); len(out) == 0 {
			t.Errorf("lost valid result after %s", bad)
		}
	}
	if parse(`"\ud83d\ude00"`) != "😀" {
		t.Fatal("surrogate pair")
	}
}

func TestCodexMCPNumbers(t *testing.T) {
	c := openCodex(t, StartParams{})
	out := c.line(`{"method":"item/completed","params":{"item":{"type":"mcpToolCall","id":"a","result":{"x":[1e+02,1e-999,18446744073709551616,-0,0.1234567890123456789]}}}}`).outputs
	result := out[1].(Event).Body.(*proto.EventItemCompleted).Item.Content.(*proto.ContentTool)
	if result.Output == nil || *result.Output != `{"x":[100.0,0.0,1.8446744073709552e+19,-0.0,0.12345678901234568]}` {
		t.Fatal(result)
	}
}
