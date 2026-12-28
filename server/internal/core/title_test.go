package core

import (
	"encoding/json/v2"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestRustTitles(t *testing.T) {
	b, err := os.ReadFile("testdata/title.json")
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	if err := json.Unmarshal(b, &titles); err != nil {
		t.Fatal(err)
	}
	got := []string{DefaultTitle("\n  Fix the bug  \nmore detail"), DefaultTitle(strings.Repeat("é", 200)), Excerpt(strings.Repeat("é", 81))}
	if !slices.Equal(got, titles) {
		t.Fatal(got)
	}
}

func TestTheTitleIsTheFirstLineOfThePrompt(t *testing.T) {
	for prompt, want := range map[string]string{
		"\n  Fix the bug  \nmore detail": "Fix the bug",
		"one line":                       "one line",
	} {
		if got := DefaultTitle(prompt); got != want {
			t.Errorf("DefaultTitle(%q) = %q", prompt, got)
		}
	}
}

func TestAnExcerptIsOneLineOfAtMost80Characters(t *testing.T) {
	for text, want := range map[string]string{
		"\n\n  first line  \nsecond": "first line",
		" \n\t\n":                    "",
		"windows\r\nsecond":          "windows",
		strings.Repeat("é", 80):      strings.Repeat("é", 80),
		strings.Repeat("é", 81):      strings.Repeat("é", 79) + "…",
	} {
		if got := Excerpt(text); got != want {
			t.Errorf("Excerpt(%q) = %q", text, got)
		}
	}
}

func TestLongTitlesAreCutAt80CharactersNotBytes(t *testing.T) {
	if got := DefaultTitle(strings.Repeat("é", 200)); got != strings.Repeat("é", 80) {
		t.Errorf("got %q", got)
	}
}
