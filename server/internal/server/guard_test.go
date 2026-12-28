package server

import (
	"calin/internal/auth"
	"net/http"
	"testing"
)

const local = "127.0.0.1:4680"
const public = "calin.example.com"
const site = "https://" + public

var publicSites = sites{public: &auth.PublicConfig{Origin: site, Authority: public}}

func TestPrefixes(t *testing.T) {
	for path, want := range map[string]string{"/auth": "auth", "/auth/": "auth", "/auth/login": "auth", "/auth/callback?code=x": "auth", "/": "", "/authx": "", "/authorize": "", "/api/auth": "api", "/x/auth": "", "/api": "api", "/api/": "api", "/api/v1/health": "api", "/apix": "", "/x/api": ""} {
		equal(t, apiPath(path), want == "api")
		equal(t, authPath(path), want == "auth")
	}
}
func TestLoopback(t *testing.T) {
	for _, h := range []string{"localhost", "LOCALHOST:4680", "127.0.0.1", local, "127.8.9.10:1", "[::1]", "[::1]:4680", "localhost:99999"} {
		if !loopback(h) {
			t.Error(h)
		}
	}
	for _, h := range []string{"", "example.com", "example.com:4680", "localhost.example.com", "127.0.0.1.example.com", "evil@127.0.0.1", "192.168.1.5:4680", "0.0.0.0", "[::]", "[2001:db8::1]:4680", "::1", "localhost:", "localhost:port", "localhost:123456", "[::1", "[::1]4680", "127.1", "[::ffff:127.0.0.1]", "[::1%lo]", "localhoſt"} {
		if loopback(h) {
			t.Error(h)
		}
	}
}
func TestHeaderASCII(t *testing.T) {
	for _, value := range []string{" ~", "\t", "localhost:80"} {
		equal(t, headerASCII(value), value)
	}
	for _, value := range []string{"x\x1fy", "\x7f", "\n", "é"} {
		equal(t, headerASCII(value), "")
	}
}

func TestHosts(t *testing.T) {
	for _, host := range []string{public, "CALIN.example.COM", "localhost:4680", local, "[::1]:4680"} {
		_, reason := publicSites.place(&http.Request{Method: "GET", Host: host}, false)
		equal(t, reason, "")
	}
	for _, host := range []string{"evil.example", public + ".evil.example", "sub." + public, public + ":443", public + ":8443", public + ".", "192.168.1.10:4680", "", "\xff"} {
		_, reason := publicSites.place(&http.Request{Method: "GET", Host: host}, false)
		equal(t, reason, "this server does not answer for that host")
		_, reason = sites{}.place(&http.Request{Method: "GET", Host: host}, false)
		equal(t, reason, "this server only answers on a loopback address")
	}
}
func TestOrigins(t *testing.T) {
	for _, tc := range []struct {
		sites           sites
		host            string
		allowed, denied []string
	}{
		{sites{}, local, []string{"http://" + local, "http://localhost:5173", "https://localhost", "http://[::1]:5173"}, []string{"null", "", "https://example.com", "http://localhost.example.com", "http://127.0.0.1:4680.example.com", "file://localhost", "http://localhost:5173/path", "http://\xfflocalhost"}},
		{publicSites, public, []string{site}, []string{"http://localhost:5173", "http://" + local, "http://[::1]:4680", "http://" + public, site + ":8443", site + "/", "https://CALIN.example.com", "https://sub." + public, "https://evil.example", "null", "", "\xff"}},
		{publicSites, local, []string{site, "http://localhost:5173", "http://" + local}, []string{"https://evil.example", "null"}},
	} {
		r := &http.Request{Host: tc.host, Header: http.Header{}}
		for _, method := range []string{"POST", "PUT", "DELETE", "GET", "HEAD", "OPTIONS"} {
			r.Method = method
			for _, upgrade := range []string{"", "WebSocket"} {
				r.Header.Set("Upgrade", upgrade)
				verify := func(origin string, allowed bool) {
					t.Helper()
					r.Header.Set("Origin", origin)
					_, reason := tc.sites.place(r, false)
					if !allowed && (upgrade != "" || method == "POST" || method == "PUT" || method == "DELETE") {
						equal(t, reason, "requests from this origin are not allowed")
					} else {
						equal(t, reason, "")
					}
				}
				for _, o := range tc.allowed {
					verify(o, true)
				}
				for _, o := range tc.denied {
					verify(o, false)
				}
				r.Header.Del("Origin")
				_, reason := tc.sites.place(r, false)
				equal(t, reason, "")
			}
		}
	}
}
func TestRepeatedHeaders(t *testing.T) {
	for _, s := range []sites{{}, publicSites} {
		r := &http.Request{Host: "localhost", Method: "POST", Header: http.Header{}}
		for _, extra := range []string{"localhost", "evil.example"} {
			r.Header.Set("Host", extra)
			_, reason := s.place(r, false)
			if reason == "" {
				t.Fatal(extra)
			}
		}
		r.Header.Del("Host")
		r.Header.Add("Origin", "http://localhost")
		r.Header.Add("Origin", "https://evil.example")
		_, reason := s.place(r, false)
		equal(t, reason, "requests from this origin are not allowed")
	}
}
