package store

import (
	"bufio"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"testing"

	"calin/internal/proto"
)

func TestTheSchemaChangesOnlyWithItsVersion(t *testing.T) {
	const version, sum = 24, "fc6911c40b09bdd7ed1c86ae4b5001d32a1e9a2b24561ed59ca7b3d3186ad58c"
	now := fmt.Sprintf("%x", sha256.Sum256([]byte(schema)))
	if schemaVersion != version || now != sum {
		t.Errorf("schema.sql is now %s: an index keeps its old tables unless schemaVersion goes up, then update both here", now)
	}
}

func TestTheKindColumnMatchesTheWireTag(t *testing.T) {
	file, err := os.Open("../../proto/testdata/samples.jsonl")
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
