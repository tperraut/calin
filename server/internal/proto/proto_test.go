package proto

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
)

func decoded[T any](t *testing.T, input string) T {
	t.Helper()
	v, err := Unmarshal[T]([]byte(input))
	if err != nil {
		t.Fatalf("%s: %v", input, err)
	}
	return v
}

func encoded(t *testing.T, m Message) string {
	t.Helper()
	b, err := Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func expectEqual[T any](t *testing.T, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestSessionTopicsRoundTrip(t *testing.T) {
	topic := SessionTopic("abc")
	expectEqual(t, topic, "session:abc")
	for topic, want := range map[string]string{topic: "abc", TopicSessions: "", "session:": ""} {
		id, ok := ParseSessionTopic(topic)
		if id != want || ok != (want != "") {
			t.Errorf("%q: got %q, %v", topic, id, ok)
		}
	}
}

func TestARequestFromAnOldClientHasNoIssueListAndANewOneMaySendBoth(t *testing.T) {
	old := decoded[CreateSessionRequest](t, `{"prompt":"go","issue":{"repo_id":"r","number":4}}`)
	expectEqual(t, len(old.Issues), 0)
	expectEqual(t, old.Issue, &FromIssue{RepoID: "r", Number: 4})
	both := decoded[CreateSessionRequest](t, `{"prompt":"go","issues":[{"repo_id":"r","number":4},{"repo_id":"r","number":5}]}`)
	expectEqual(t, both.Issue, nil)
	expectEqual(t, both.Issues, []FromIssue{{RepoID: "r", Number: 4}, {RepoID: "r", Number: 5}})
}

func TestCompactionRecordsWithoutAContextStillRoundTrip(t *testing.T) {
	line := `{"type":"compaction","action":"suggested"}`
	expectEqual(t, encoded(t, decoded[EventBody](t, line)), line)
}

func TestEventBodyIsTaggedSnakeCase(t *testing.T) {
	body := &EventItemDelta{ItemID: "i1", Delta: &DeltaText{Text: "hi"}}
	line := encoded(t, body)
	expectEqual(t, line, `{"type":"item_delta","item_id":"i1","delta":{"kind":"text","text":"hi"}}`)
	expectEqual[EventBody](t, decoded[EventBody](t, line), body)
}

func TestClientMessagesParseFromTheDocumentedShape(t *testing.T) {
	expectEqual[ClientMsg](t, decoded[ClientMsg](t, `{"op":"subscribe","topic":"session:s1","after_seq":4}`),
		&ClientSubscribe{Topic: "session:s1", AfterSeq: new(uint64(4))})
	expectEqual[ClientMsg](t, decoded[ClientMsg](t, `{"op":"subscribe","topic":"sessions"}`),
		&ClientSubscribe{Topic: "sessions"})
}

func TestAnEventOfATypeThisBuildDoesNotKnowParsesAsIgnored(t *testing.T) {
	for _, line := range []string{
		`{"type":"budget_set","budget":{"tokens":1000,"cost_usd":null}}`,
		`{"type":"from_a_later_build"}`,
	} {
		expectEqual[EventBody](t, decoded[EventBody](t, line), &EventIgnored{})
	}
}

func TestAStoredEventWithAValueThisBuildDoesNotKnowReadsAsIgnored(t *testing.T) {
	stored := func(body string) string {
		return `{"id":"e4","session_id":"s1","seq":4,"ts":7,"agent_id":null,"parent_id":"e3","body":` + body + `}`
	}
	for _, body := range []string{
		`{"type":"session_status","status":"shipping","reason":null}`,
		`{"type":"input_queued","input_id":"i1","until":"shipping"}`,
		`{"type":"item_started","item":{"id":"t1","status":"running","content":{"kind":"hologram","text":""}}}`,
	} {
		event, err := UnmarshalStored([]byte(stored(body)))
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		expectEqual(t, event, Event{ID: "e4", SessionID: "s1", Seq: 4, TS: 7, ParentID: new("e3"), Body: &EventIgnored{}})
		if _, err := Unmarshal[Event]([]byte(stored(body))); err == nil {
			t.Errorf("%s: anything but a stored log takes it too", body)
		}
	}
	for _, broken := range []string{
		stored(`{"type":"session_status","reason":null}`),
		stored(`{"type":"session_status","status":7,"reason":null}`),
		stored(`{"type":"session_status","status":"shipping","reason":null}`) + "}",
		stored(`{"type":"session_status","status":"shipping","reason":`),
	} {
		if _, err := UnmarshalStored([]byte(broken)); err == nil {
			t.Errorf("%s: read", broken)
		}
	}
}

func TestAToolOutputMeasureLeavesOutWhatItDoesNotKnow(t *testing.T) {
	plain := &EventToolOutputMeasured{ItemID: "toolu_1", Tool: "Read", ModelBytes: 12, ReadsBack: new("toolu_0")}
	expectEqual(t, encoded(t, plain),
		`{"type":"tool_output_measured","item_id":"toolu_1","tool":"Read","model_bytes":12,"reads_back":"toolu_0"}`)
	saved := decoded[EventBody](t, `{"type":"tool_output_measured","item_id":"toolu_0","tool":"Bash","model_bytes":2300,"bound":{"kind":"saved","full":113858,"unit":"bytes"}}`)
	expectEqual[EventBody](t, saved, &EventToolOutputMeasured{
		ItemID: "toolu_0", Tool: "Bash", ModelBytes: 2300,
		Bound: &OutputBound{Kind: OutputBoundKindSaved, Full: 113_858, Unit: SizeUnitBytes},
	})
}

func TestTheExtensionDecidesTheKindInAnyLetterCase(t *testing.T) {
	for name, want := range map[string]ArtifactKind{
		"plan.md": ArtifactKindMarkdown, "graph.HTML": ArtifactKindHtml, "a.b.svg": ArtifactKindSvg,
		"shot.JpEg": ArtifactKindImage, "shot.webp": ArtifactKindImage,
		"notes.txt": "", "script.js": "", "md": "", ".env": "",
	} {
		kind, ok := ArtifactKindOf(name)
		if kind != want || ok != (want != "") {
			t.Errorf("%s: got %q, %v", name, kind, ok)
		}
	}
}

func TestMarkdownIsServedAsTextAndAPageAsHTML(t *testing.T) {
	for name, want := range map[string]string{
		"a.md": "text/plain; charset=utf-8", "a.htm": "text/html; charset=utf-8", "a.exe": "",
	} {
		contentType, ok := ArtifactContentType(name)
		if contentType != want || ok != (want != "") {
			t.Errorf("%s: got %q, %v", name, contentType, ok)
		}
	}
}

func TestEveryEventNotifiesByDefault(t *testing.T) {
	expectEqual(t, DefaultPushPreferences(), PushPreferences{Waiting: true, Review: true, Failed: true})
}

func TestARepoInTheOlderShapeParsesAsAnAvailableClone(t *testing.T) {
	repo := decoded[Repo](t, `{"id":"r1","name":"api","path":"/src/api","default_branch":"main","remote_url":null}`)
	expectEqual(t, repo, Repo{ID: "r1", Name: "api", Path: "/src/api", DefaultBranch: new("main"), Available: true})
}

func TestUsagePreservesReportedZeroesAndOmitsUnavailableMetrics(t *testing.T) {
	old := `{"from":0,"to":1,"by":"session","totals":{"cost_usd":0.0,"tokens_in":0,"tokens_out":0,"sessions":0},"rows":[]`
	reply := decoded[Usage](t, old+"}")
	if back := encoded(t, &reply); strings.Contains(back, "analytics") {
		t.Errorf("analytics in %s", back)
	}
	analytics := `,"analytics":{"current":{"tasks":1,"sessions":2,"tokens_in":20,"tokens_out":4,` +
		`"cache_read":0,"median_tokens":24.0,"failed_sessions":0,"resumes":0,"counter_resets":1,"suggestions":9,` +
		`"accepted":5,"declined":1,"deferred":3,"completed":4,"failed_compactions":1,"observed":2},"tasks":[]}}`
	reply = decoded[Usage](t, old+analytics)
	if back := encoded(t, &reply); !strings.HasSuffix(back, analytics) {
		t.Errorf("got %s", back)
	}
}

func TestAChoiceColourRoundTripsByItsLowerCaseNameAndMayBeAbsent(t *testing.T) {
	for wire, color := range map[string]ChoiceColor{
		"gray": ChoiceColorGray, "blue": ChoiceColorBlue, "green": ChoiceColorGreen, "yellow": ChoiceColorYellow,
		"orange": ChoiceColorOrange, "red": ChoiceColorRed, "pink": ChoiceColorPink, "purple": ChoiceColorPurple,
	} {
		expectEqual(t, encoded(t, &color), `"`+wire+`"`)
		expectEqual(t, decoded[ChoiceColor](t, `"`+wire+`"`), color)
		if got, ok := ChoiceColorFromGithub(strings.ToUpper(wire)); !ok || got != color {
			t.Errorf("%s: got %q, %v", wire, got, ok)
		}
	}
	for _, unknown := range []string{"TEAL", "gray", "Gray"} {
		if _, ok := ChoiceColorFromGithub(unknown); ok {
			t.Errorf("%s is known", unknown)
		}
	}
	expectEqual(t, decoded[IssueChoice](t, `{"name":"High"}`), IssueChoice{Name: "High"})
}

func TestABrowserKeyShowsInNoFormatAndNoLog(t *testing.T) {
	key := BrowserKey{Key: "s3cret"}
	var log strings.Builder
	logger := slog.New(slog.NewJSONHandler(&log, nil))
	logger.Info("paired", "key", key, "pointer", &key)
	shown := []string{log.String(), fmt.Sprintf("%v", struct{ Key BrowserKey }{key})}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		shown = append(shown, fmt.Sprintf(verb, key), fmt.Sprintf(verb, &key))
	}
	for _, text := range shown {
		if strings.Contains(text, "s3cret") || strings.Contains(text, "733363726574") || !strings.Contains(text, "REDACTED") {
			t.Errorf("shown as %s", text)
		}
	}
	expectEqual(t, encoded(t, &key), `{"key":"s3cret"}`)
}

func TestWhatCannotBeReadBackIsNotWritten(t *testing.T) {
	for name, m := range map[string]Message{
		"unset enum":       &IssueStateRequest{},
		"unknown enum":     &IssueStateRequest{State: "ajar"},
		"union unset":      &CleanupRequest{},
		"broken free form": &WorkflowCheckRequest{Draft: jsontext.Value(`{"a"`)},
	} {
		if b, err := Marshal(m); err == nil {
			t.Errorf("%s: written as %s", name, b)
		}
	}
	expectEqual(t, encoded(t, &ApiError{Error: "a\xffb"}), `{"error":"a`+"\uFFFD"+`b"}`)
}

func TestTheStandardPackageReadsAndWritesWireTypes(t *testing.T) {
	type envelope struct {
		Repos []LinkedIssue  `json:"repos"`
		Todo  *TaskStep      `json:"todo"`
		Extra jsontext.Value `json:"extra"`
	}
	text := `{"repos":[{"repo_id":"r","number":1,"title":"t"}],"todo":{"title":"s","state":"done","detail":null,` +
		`"todos":[{"kind":"agent","id":"i","text":"x","done":true}],"started_at":null,"finished_at":null,"spent_ms":5},"extra":1}`
	var v envelope
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatal(err)
	}
	expectEqual(t, v.Todo.Todos, []TaskTodo{&TaskTodoAgent{ID: "i", Text: "x", Done: true}})
	back, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	expectEqual(t, string(back), text)
	if err := json.Unmarshal([]byte(`{"repos":[{"repo_id":"r"}]}`), &v); err == nil || !strings.Contains(err.Error(), "missing field `number`") {
		t.Errorf("got %v", err)
	}
}
