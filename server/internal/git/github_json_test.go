package git

import (
	"strings"
	"testing"
)

type answerWithNames struct {
	Name  string            `json:"name"`
	Inner *answerInner      `json:"inner"`
	Map   map[string]*int32 `json:"map"`
}

type answerInside struct {
	answerInner
}

type answerInner struct {
	Login string `json:"login"`
}

// As serde reads a struct: a field it knows may come once, any other as often as it likes.
func TestFieldGivenTwiceIsRefusedAndAnUnknownOneIsNot(t *testing.T) {
	for _, twice := range []string{
		`{"name":"a","name":"a","map":{}}`,
		`{"name":"a","map":{},"inner":{"login":"a","login":"b"}}`,
		`{"name":"a","map":{},"inner":null,"inner":null}`,
	} {
		_, err := decodeAnswer[answerWithNames](twice)
		if err == nil || !strings.Contains(err.Error(), "duplicate field") {
			t.Errorf("%s: %v", twice, err)
		}
	}
	answer := must(decodeAnswer[answerWithNames](`{"x":1,"name":"a","x":{"y":1,"y":2},"map":{"k":1,"k":2}}`))(t)
	isTrue(t, answer.Name == "a" && *answer.Map["k"] == 2, answer)
	equal(t, must(decodeAnswer[answerInside](`{"":null,"login":"a"}`))(t).Login, "a")
}

// Each value is what jiff 1.0.3, which the Rust server reads dates with, gives for the text.
func TestDatesAreReadAsTheRustServerReadsThem(t *testing.T) {
	for at, want := range map[string]int64{
		"2025-01-02T03:04:05Z":                         1_735_787_045_000,
		"2025-01-02 03:04:05Z":                         1_735_787_045_000,
		"2025-01-02t03:04:05z":                         1_735_787_045_000,
		"2025-01-02T03:04:60Z":                         1_735_787_099_000,
		"20250102T030405Z":                             1_735_787_045_000,
		"2025-01-02T03:04:05,123456789+00":             1_735_787_045_123,
		"2025-01-02T05Z":                               1_735_794_000_000,
		"2025-01-02T03:04-02:30":                       1_735_796_040_000,
		"+002025-01-02T03:04:05+0000":                  1_735_787_045_000,
		"2025-01-02T03:04:05Z[Europe/Paris][u-ca=iso]": 1_735_787_045_000,
		"1969-12-31T23:59:59.9995Z":                    0,
		"1969-12-31T23:59:58.9995Z":                    -1000,
		"2025-01-02T03:04:05+00:00:00.5":               1_735_787_044_000,
	} {
		got, err := timestamp("x", at)
		if err != nil || got != want {
			t.Errorf("%s: got %d, %v, want %d", at, got, err, want)
		}
	}
	for _, at := range []string{
		"", "yesterday", "2025-01-02", "2025-01-02T03:04:05", "2025-01-02T03:04:05.1234567891Z", "2025-01-02T03:04:61Z",
		"2025-01-02T24:00:00Z", "2025-02-29T00:00:00Z", "2025-0102T00:00:00Z", "2025-01-02T03:04:05.Z",
		"-000000-01-01T00:00:00Z", "2025-01-02T03:04:05+26", "2025-01-02T03:04:05+25:59:59.5", "2025-01-02T03:04:05Z[!u-ca=iso]", "2025-01-02T03:04:05Z ",
		"9999-12-31T00:00:00Z", "-009999-01-01T00:00:00Z", "2025-01-02T03:0405Z",
	} {
		if got, err := timestamp("x", at); err == nil {
			t.Errorf("%s: read as %d", at, got)
		}
	}
}
