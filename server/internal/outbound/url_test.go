package outbound

import (
	"strings"
	"testing"
)

func TestParseURL(t *testing.T) {
	for input, want := range map[string]string{
		"http://100.64.5:4680":          "http://100.64.0.5:4680/",
		"https://192.168.1":             "https://192.168.0.1/",
		"https://%63alin.example:443":   "https://calin.example/",
		"https://Bücher.example/a/../b": "https://xn--bcher-kva.example/b",
	} {
		u, err := ParseURL(input)
		if err != nil || u.String() != want {
			t.Errorf("%s parsed as %v, %v, want %s", input, u, err, want)
		}
	}
	for _, input := range []string{"https://app.123", "https://private-value@invalid:65536"} {
		if u, err := ParseURL(input); u != nil || err == nil || strings.Contains(err.Error(), "private-value") {
			t.Error("expected a redacted invalid URL error")
		}
	}
	if u, err := ParseURL("https://user:private-value@push.example"); u != nil || err != ErrCredentials {
		t.Error("expected a credentials error")
	}
}

func TestPunycode(t *testing.T) {
	for _, host := range []string{"xn--a", "xn--zzzz-.com", "safe.XN--a", "xn--", "xn--a."} {
		u, err := ParseURL("https://" + host)
		if u != nil || err != errInvalidURL {
			t.Errorf("%s parsed as %v, %v", host, u, err)
		}
	}
	for _, host := range []string{"xn--bcher-kva.example", "xn--bcher-kva.example.", "a_b.xn--bcher-kva"} {
		u, err := ParseURL("https://" + host)
		if err != nil || u.Host != host {
			t.Errorf("%s parsed as %v, %v", host, u, err)
		}
	}
}
