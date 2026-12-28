package secret

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestRedaction(t *testing.T) {
	const raw = "sensitive-value"
	s := New(raw)
	if s.Reveal() != raw || !s.Equal(New(raw)) || s.Equal(New(raw+"x")) ||
		s.Equal(New("sensitive-ValuE")) ||
		!New("").Equal(Secret{}) {
		t.Fatal("secret comparison")
	}
	check := func(t *testing.T, out string) {
		t.Helper()
		if strings.Contains(out, raw) {
			t.Fatal("leaked secret")
		}
	}
	for _, f := range []string{"%v", "%+v", "%#v", "%s", "%x", "%q"} {
		t.Run(
			f,
			func(t *testing.T) { check(t, fmt.Sprintf(f, s)); check(t, fmt.Sprintf(f, struct{ hidden Secret }{s})) },
		)
	}
	t.Run("json", func(t *testing.T) {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		check(t, string(b))
	})
	t.Run("slog", func(t *testing.T) {
		var b bytes.Buffer
		slog.New(slog.NewJSONHandler(&b, nil)).Info("test", "s", s)
		slog.New(slog.NewTextHandler(&b, nil)).Info("test", "s", s)
		check(t, b.String())
	})
}
