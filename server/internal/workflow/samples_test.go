package workflow

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"testing"
)

func TestYAMLSamples(t *testing.T) {
	lines := func(name string) [][]byte {
		b, err := os.ReadFile("testdata/" + name + ".jsonl")
		if err != nil {
			t.Fatal(err)
		}
		return bytes.Split(bytes.TrimSpace(b), []byte("\n"))
	}
	in, out := lines("inputs"), lines("answers")
	if len(in) != len(out) || len(in) != 412 {
		t.Fatalf("%d inputs, %d answers", len(in), len(out))
	}
	for i, line := range in {
		t.Run(fmt.Sprint(i+1), func(t *testing.T) {
			var source string
			if err := json.Unmarshal(line, &source); err != nil {
				t.Fatal(err)
			}
			w, p := Parse("test", source)
			result := map[string]any{"problems": p, "text": p.Error()}
			if len(p) == 0 {
				state, action := Start(w, Context{})
				b, err := MarshalAction(action)
				if err != nil {
					t.Fatal(err)
				}
				result = map[string]any{"state": state, "graph": w.Graph(), "actions": []jsontext.Value{b}, "snapshot": state.Snapshot()}
			}
			got, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			want := jsontext.Value(out[i])
			actual := jsontext.Value(got)
			if want.Canonicalize() != nil || actual.Canonicalize() != nil || !bytes.Equal(actual, want) {
				t.Errorf("got %s\nwant %s", got, want)
			}
		})
	}
}
