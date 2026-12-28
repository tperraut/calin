package store

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"strings"
	"testing"

	"calin/internal/proto"
)

func TestTheSchemaIsTheRustOne(t *testing.T) {
	source, err := os.ReadFile("../../../../crates/calin-core/src/store/index.rs")
	check(t, err)
	_, rest, found := strings.Cut(string(source), "const SCHEMA: &str = \"")
	rust, _, ended := strings.Cut(rest, "\";")
	if !found || !ended {
		t.Fatal("the Rust schema is not where it was")
	}
	if strings.TrimSpace(rust) != strings.TrimSpace(schema) {
		t.Error("schema.sql differs from SCHEMA in index.rs")
	}
	if version := fmt.Sprintf("const SCHEMA_VERSION: i64 = %d;", schemaVersion); !strings.Contains(string(source), version) {
		t.Errorf("index.rs does not have %q", version)
	}
}

func TestTheKindColumnMatchesTheWireTag(t *testing.T) {
	file, err := os.Open("../../proto/testdata/serde.jsonl")
	check(t, err)
	defer file.Close()
	kinds := make(map[string]bool)
	for in := jsontext.NewDecoder(bufio.NewReader(file)); in.PeekKind() == '['; {
		var answer [4]*string
		check(t, json.UnmarshalDecode(in, &answer))
		name, output := *answer[0], answer[2]
		if name != "EventBody" || output == nil {
			continue
		}
		var tagged struct {
			Type string `json:"type"`
		}
		check(t, json.Unmarshal([]byte(*output), &tagged))
		body, err := proto.Unmarshal[proto.EventBody]([]byte(*output))
		check(t, err)
		if got := eventKind(body); got != tagged.Type {
			t.Fatalf("%T is indexed as %q, its tag is %q", body, got, tagged.Type)
		}
		kinds[tagged.Type] = true
	}
	if len(kinds) < 50 {
		t.Errorf("only %d kinds", len(kinds))
	}
}
