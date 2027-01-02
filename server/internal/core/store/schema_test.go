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
	const version, sum = 27, "d8bb88dd7fcfc4f40583859c1405740f2f34f579d0859f3f3b9e42143e4e676d"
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
	if len(kinds) < 49 {
		t.Errorf("only %d kinds", len(kinds))
	}
}

func TestAnIndexOfVersion24IsRebuiltWithoutItsPullRequests(t *testing.T) {
	s := open(t, t.TempDir())
	id := create(s, "kept").ID
	check(t, s.db.script("CREATE TABLE pull_requests (number INTEGER); PRAGMA user_version = 24"))
	reopened := reopen(t, s)
	if detailOf(reopened, id).Session.Prompt != "kept" {
		t.Error("the session was not indexed again")
	}
	found, err := reopened.db.queryOne("SELECT 1 FROM sqlite_master WHERE name = 'pull_requests'", func(*row) {})
	check(t, err)
	if found {
		t.Error("the table of version 24 is still there")
	}
}
