package outbound

import "testing"

func TestParseURL(t *testing.T) {
	for input, want := range map[string]string{
		"https://calin.example":            "https://calin.example/",
		"HTTPS://Calin.Example:443?a=b":    "https://calin.example/?a=b",
		"http://100.64.0.5:80/":            "http://100.64.0.5/",
		"https://calin.example:/a/../b":    "https://calin.example/a/../b",
		"https://a_b.xn--bcher-kva.:08443": "https://a_b.xn--bcher-kva.:8443/",
		"http://[FD7A:115C:0::5]:4680":     "http://[fd7a:115c::5]:4680/",
	} {
		u, err := ParseURL(input)
		if err != nil || u.String() != want {
			t.Errorf("%s parsed as %v, %v, want %s", input, u, err, want)
		}
	}
	if u, err := ParseURL("https://user:private-value@push.example"); u != nil || err != ErrCredentials {
		t.Error("expected a credentials error")
	}
}

func TestUnusualURLsAreRefused(t *testing.T) {
	for _, input := range []string{
		"", "calin.example", "/a", "https:calin.example", "https:/calin.example", "https://", "https:///calin.example", "https://:443",
		"https://192.168.1", "https://2130706433", "https://0x7f.0.0.1", "https://127.0.0.01", "https://127.0.0.1.", "https://1.2.3.4.5", "https://app.123", "https://app.0x",
		"https://%63alin.example", "https://Bücher.example", "https://calin.example\u3002", "https://ⓒalin.example",
		"https://calin.example:65536", "https://calin.example:x", "https://calin.example:-1", "https://a!b.example",
		"https://[::1", "https://::1", "https://[127.0.0.1]", "https://[::ffff:100.64.0.5]", "https://[fe80::1%25eth0]", "https://[::1]x",
		"https://calin.example\\@evil.example", "https://calin.example/a b", "https://calin.example/a\tb", "https://calin.example/é", " https://calin.example",
		"https://private-value@invalid:65536", "https://private-value@",
	} {
		if u, err := ParseURL(input); u != nil || err != errInvalidURL {
			t.Errorf("%q parsed as %v, %v", input, u, err)
		}
	}
}

func TestWhatFollowsTheOriginIsKept(t *testing.T) {
	for _, rest := range []string{"/x|y?q=a%20b", "/x%y", "/x%2fy?", "//a/b", "/a/../b", "/#"} {
		origin, got, err := SplitURL("https://Push.Example:443" + rest)
		if err != nil || origin.String() != "https://push.example" || got != rest {
			t.Errorf("%s: %v %q %v", rest, origin, got, err)
		}
	}
}
