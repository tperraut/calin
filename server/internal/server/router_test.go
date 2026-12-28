package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"calin/internal/auth"
	"calin/internal/proto"
)

type environment map[string]string

func (e environment) lookup(k string) (string, bool) { v, ok := e[k]; return v, ok }
func publicEnv() environment {
	return environment{auth.EnvPublicURL: site, auth.EnvIssuer: "https://issuer.example.com", auth.EnvClientID: "app", auth.EnvAllowedUsers: "alice@example.com,bob@example.com"}
}

func config(t *testing.T, env environment) Config {
	return Config{Home: t.TempDir(), Lookup: env.lookup, Assets: fstest.MapFS{}, Clock: auth.NewManualClock(1800000000)}
}
func open(t *testing.T, c Config) *App {
	t.Helper()
	a, err := New(c)
	check(t, err)
	return a
}
func call(a http.Handler, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = local
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(headers); i += 2 {
		if headers[i] == "Host" {
			r.Host = headers[i+1]
		} else {
			r.Header.Add(headers[i], headers[i+1])
		}
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	return w
}
func status(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("HTTP %d, want %d", w.Code, want)
	}
}
func read[T any](t *testing.T, w *httptest.ResponseRecorder, want int) T {
	t.Helper()
	status(t, w, want)
	v, err := proto.Unmarshal[T](w.Body.Bytes())
	check(t, err)
	return v
}

func TestFailClosed(t *testing.T) {
	for _, env := range []environment{{auth.EnvPrivateURLs: ""}, {auth.EnvPublicURL: ""}, {auth.EnvClientID: "forgot public URL"}, {auth.EnvPublicURL: site, auth.EnvPrivateURLs: "http://127.0.0.2:5000"}} {
		a, err := New(config(t, env))
		if err == nil || a != nil {
			t.Fatal("invalid configuration gave a server")
		}
	}
}
func TestRawPaths(t *testing.T) {
	a := open(t, config(t, nil))
	for _, path := range []string{"/api", "/api/", "/api/v1", "/api/v1/nope", "/api/v2/health", "/api/v1/sessions/x/y/z", "/api/v1/health/", "/api//v1/me", "/api/v1/../me", "/api/v1%2Fme", "/api/v1/me/", "/api/v1/m%65", "/api/v1/Me"} {
		for _, method := range []string{"GET", "POST", "OPTIONS"} {
			w := call(a, method, path, "")
			status(t, w, 404)
			equal(t, w.Body.String(), `{"error":"no such route: `+path+`"}`)
			equal(t, w.Header().Get("Location"), "")
		}
	}
	for _, path := range []string{"//api/v1/me", "/api%2fv1/me", "/API/v1/me"} {
		w := call(a, "GET", path, "")
		status(t, w, 200)
		equal(t, w.Body.String(), notBuilt)
	}
	for path, allow := range map[string]string{"/api/v1/me": "GET,HEAD", "/api/v1/tokens": "GET,HEAD,POST", "/api/v1/tokens/a%2Fb": "DELETE", "/auth/login": "GET,HEAD"} {
		w := call(a, "OPTIONS", path, "")
		status(t, w, 405)
		equal(t, w.Header().Get("Allow"), allow)
		equal(t, w.Body.String(), `{"error":"this route does not support that method"}`)
	}
	w := call(a, "DELETE", "/api/v1/tokens/%FF", "")
	status(t, w, 400)
	equal(t, w.Body.String(), "Invalid URL: Invalid UTF-8 in `id`")
	for path, n := range map[string]string{"/api/v1/me": "53", "/auth/login": "9", "/other": "399", "/api/v1/unknown": "42", "/api/v1/tokens/no": "51"} {
		w := call(a, "HEAD", path, "")
		equal(t, w.Body.Len(), 0)
		equal(t, w.Header().Get("Content-Length"), n)
	}
}
func TestSecurityHeaders(t *testing.T) {
	for _, env := range []environment{nil, publicEnv()} {
		a := open(t, config(t, env))
		for _, path := range []string{"/", "/api", "/auth", "/auth/callback", "/api/v1/health", "/api/v1/me", "/api/v1/unknown"} {
			for _, host := range []string{local, "evil.example", public} {
				w := call(a, "GET", path, "", "Host", host)
				h := w.Header()
				equal(t, h.Get("X-Frame-Options"), "DENY")
				equal(t, h.Get("Referrer-Policy"), "same-origin")
				equal(t, h.Get("X-Content-Type-Options"), "nosniff")
				equal(t, h.Get("Access-Control-Allow-Origin"), "")
				equal(t, h.Get("Strict-Transport-Security") != "", env != nil)
				equal(t, h.Get("Cache-Control") == "no-store", path != "/")
				if !strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
					t.Fatal(path)
				}
				if path != "/" && (host == "evil.example" || env == nil && host == public) {
					status(t, w, 403)
				}
			}
		}
		for _, method := range []string{"POST", "DELETE", "PUT", "GET"} {
			status(t, call(a, method, "/api/v1/me", "", "Origin", "https://evil.example", "Upgrade", "websocket"), 403)
		}
	}
}
func TestToolEndpoint(t *testing.T) {
	for _, path := range []string{"/api/v1/mcp/abc", "/api/v1/mcp/a.b-c_d"} {
		equal(t, toolEndpoint(path), true)
	}
	for _, path := range []string{"/api/v1/mcp", "/api/v1/mcp/", "/api/v1/mcp/a/", "/api/v1/mcp/a/b", "/api/v1/mcp/../sessions", "/api/v1/mcpx/a", "/api/v1/sessions", "/mcp/abc"} {
		equal(t, toolEndpoint(path), false)
	}
}
func TestLocal(t *testing.T) {
	a := open(t, config(t, nil))
	w := call(a, "GET", "/api/v1/me", "", "Authorization", "Bearer calin_nonsense")
	status(t, w, 200)
	equal(t, w.Body.String(), `{"mode":"local","identity":null,"device_token":false}`)
	for _, req := range []string{"GET /api/v1/auth/sessions", "DELETE /api/v1/auth/sessions/a", "GET /api/v1/tokens", "POST /api/v1/tokens", "DELETE /api/v1/tokens/a", "GET /auth/login?next=/x", "GET /auth/callback?code=a&state=b", "POST /auth/logout", "GET /auth", "GET /auth/anything"} {
		method, path, _ := strings.Cut(req, " ")
		w := call(a, method, path, `{"name":"ci"}`)
		equal(t, w.Header().Get("Set-Cookie"), "")
		if strings.HasPrefix(path, "/auth") {
			status(t, w, 404)
			equal(t, w.Body.String(), "not found")
		} else {
			status(t, w, 409)
			equal(t, w.Body.String(), `{"error":"this server runs in local mode: nobody signs in"}`)
		}
	}
	equal(t, read[proto.Health](t, call(a, "GET", "/api/v1/health", ""), 200).Name, "calin")
}

func TestFixedRouteMethods(t *testing.T) {
	m := manage(t, managedOptions{})
	for _, tc := range []struct{ method, path, allow string }{
		{"DELETE", "/repos/refresh", "POST"},
		{"PUT", "/workflows/check", "POST"},
		{"DELETE", "/automations/cron", "GET,HEAD"},
		{"PUT", "/automations/cron", "GET,HEAD"},
		{"OPTIONS", "/automations/cron", "GET,HEAD"},
	} {
		w := m.expect(405, tc.method, tc.path, "")
		equal(t, w.Header().Get("Allow"), tc.allow)
	}
}
