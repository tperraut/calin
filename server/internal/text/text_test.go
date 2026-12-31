package text

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLossyReplacesEachMaximalInvalidSequenceOnce(t *testing.T) {
	for in, want := range map[string]string{
		"plain é ✓":            "plain é ✓",
		"caf\xe9":              "caf\uFFFD",
		"\xff\xfe":             "\uFFFD\uFFFD",
		"\xe2\x9c":             "\uFFFD",
		"\xe2\x9cx":            "\uFFFDx",
		"\xf0\x9f\x9a|":        "\uFFFD|",
		"\xed\xa0\x80":         "\uFFFD\uFFFD\uFFFD",
		"\xf0\x80\x80\x80":     "\uFFFD\uFFFD\uFFFD\uFFFD",
		"\xf4\x90\x80\x80":     "\uFFFD\uFFFD\uFFFD\uFFFD",
		"\xc3\xc3\xa9":         "\uFFFDé",
		"kept \uFFFD as it is": "kept \uFFFD as it is",
	} {
		if got := Lossy([]byte(in)); got != want {
			t.Errorf("Lossy(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestQuoteEscapes(t *testing.T) {
	for in, want := range map[string]string{
		"":                   `""`,
		`a "b" \ 'c'`:        `"a \"b\" \\ 'c'"`,
		"a\n\r\t\x00\x1b":    `"a\n\r\t\0\u{1b}"`,
		"é ✓ 日本 🚀":           `"é ✓ 日本 🚀"`,
		"e\u0301 \u00a0":     `"e\u{301} \u{a0}"`,
		"\u200d\ufe0f\ufeff": `"\u{200d}\u{fe0f}\u{feff}"`,
	} {
		if got := Quote(in); got != want {
			t.Errorf("Quote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestOSErrorSaysWhatTheSystemSaid(t *testing.T) {
	_, missing := os.Open(filepath.Join(t.TempDir(), "missing"))
	_, notFound := exec.LookPath("calin-no-such-program")
	for _, err := range []error{missing, notFound} {
		if got := OSError(err); got != "No such file or directory (os error 2)" {
			t.Errorf("%v: %s", err, got)
		}
	}
	if got := OSError(errors.New("other")); got != "other" {
		t.Error(got)
	}
}

func TestCutKeepsWhatIsShorterThanTheLimit(t *testing.T) {
	short := strings.Repeat("é", 9)
	if got := Cut(short, 10); got != short {
		t.Error(got)
	}
	if got := Cut(short+"é", 10); got != short+"…" {
		t.Error(got)
	}
}
