package proto

import (
	"bufio"
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readUnion[T Message](input []byte) (Message, error) {
	return Unmarshal[T](input)
}

func readType[T any, P interface {
	*T
	Message
}](input []byte) (Message, error) {
	v, err := Unmarshal[T](input)
	return P(&v), err
}

func roundTrip(name string, input []byte) (output string, err error) {
	v, err := readByName[name](input)
	if err != nil {
		return "", err
	}
	b, err := Marshal(v)
	return string(b), err
}

const samples = "testdata/samples.jsonl"

var record = flag.String("record", "", "write the answers to the inputs in this file, what `go run ./gen -cases` prints, as the new samples")

func recordSamples(t *testing.T, inputs string) {
	t.Helper()
	given, err := os.ReadFile(inputs)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	for line := range bytes.Lines(given) {
		var asked [2]string
		if err := json.Unmarshal(line, &asked); err != nil {
			t.Fatal(err)
		}
		answer := []any{asked[0], asked[1], nil, nil}
		if output, err := roundTrip(asked[0], []byte(asked[1])); err != nil {
			answer[3] = err.Error()
		} else {
			answer[2] = output
		}
		if err := json.MarshalWrite(&out, answer); err != nil {
			t.Fatal(err)
		}
		out.WriteByte('\n')
	}
	if err := os.WriteFile(samples, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEveryTypeAnswersAsRecorded(t *testing.T) {
	if *record != "" {
		recordSamples(t, *record)
	}
	file, err := os.Open(samples)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	in := jsontext.NewDecoder(bufio.NewReader(file))
	answers, failed := 0, 0
	for ; in.PeekKind() == '['; answers++ {
		var answer [4]*string
		if err := json.UnmarshalDecode(in, &answer); err != nil {
			t.Fatal(err)
		}
		name, input, output, refusal := *answer[0], *answer[1], answer[2], answer[3]
		got, err := roundTrip(name, []byte(input))
		switch {
		case refusal != nil && (err == nil || err.Error() != *refusal):
			t.Errorf("%s from %.300s\n got %v %s\nwant %s", name, input, err, got, *refusal)
		case output != nil && (err != nil || got != *output):
			t.Errorf("%s from %.300s\n got %s %v\nwant %s", name, input, got, err, *output)
		default:
			continue
		}
		if failed++; failed == 20 {
			t.Fatal("and maybe more")
		}
	}
	if answers < 7000 {
		t.Errorf("only %d answers", answers)
	}
}

func TestEveryEventInTheFixturesRoundTrips(t *testing.T) {
	events, lines := 0, 0
	var visit func(raw jsontext.Value)
	visit = func(raw jsontext.Value) {
		switch kind := raw.Kind(); {
		case kind == '[':
			var items []jsontext.Value
			if err := json.Unmarshal(raw, &items); err != nil {
				t.Fatal(err)
			}
			for _, item := range items {
				visit(item)
			}
		case kind == '{':
			var members map[string]jsontext.Value
			if err := json.Unmarshal(raw, &members); err != nil {
				t.Fatal(err)
			}
			for name, member := range members {
				if name != "event" || !bytes.Contains(member, []byte(`"type":`)) {
					visit(member)
					continue
				}
				events++
				body, err := Unmarshal[EventBody](member)
				if err != nil {
					t.Errorf("%s: %v", member, err)
					continue
				}
				if _, ignored := body.(*EventIgnored); ignored {
					t.Errorf("%s: unknown", member)
				}
				back, err := Marshal(body)
				if err != nil {
					t.Error(err)
				}
				if sorted, err := canonicalValue(nil, back); err != nil || !bytes.Equal(sorted, member) {
					t.Errorf("got %s %v\nwant %s", sorted, err, member)
				}
			}
		default:
		}
	}
	err := filepath.WalkDir("../../../fixtures", func(path string, _ fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, ".expected.jsonl") {
			return err
		}
		text, err := os.ReadFile(path)
		for line := range bytes.Lines(text) {
			lines++
			visit(jsontext.Value(bytes.TrimSpace(line)))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if events < 480 {
		t.Errorf("only %d events in %d lines", events, lines)
	}
	t.Logf("%d events in %d lines", events, lines)
}
