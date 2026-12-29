package main

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"
)

func TestTheGeneratedCodeIsUpToDate(t *testing.T) {
	s, err := readSchema("..")
	if err != nil {
		t.Fatal(err)
	}
	files, err := s.generatedFiles()
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range files {
		if got, err := os.ReadFile(filepath.Join("..", name)); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s is out of date: run `make go-gen` (%v)", name, err)
		}
	}
}

func TestTheSamplesCoverEveryType(t *testing.T) {
	s, err := readSchema("..")
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(filepath.Join("..", "testdata", "samples.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	samples := jsontext.NewDecoder(file)
	for i, want := range s.cases() {
		var sample [4]*string
		if err := json.UnmarshalDecode(samples, &sample); err != nil || *sample[0] != want.typeName || *sample[1] != want.input {
			t.Fatalf("sample %d is not %s from %s: run `make go-samples` (%v)", i, want.typeName, want.input, err)
		}
	}
	if samples.PeekKind() != jsontext.KindInvalid {
		t.Error("testdata/samples.jsonl holds more samples than there are cases: run `make go-samples`")
	}
}
