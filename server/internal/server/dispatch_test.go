package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"calin/internal/auth"
)

func TestRequestTarget(t *testing.T) {
	a := open(t, config(t, nil))
	main, _ := startServer(t, a)
	for _, target := range []string{"http://" + main + "/api/v1/health", "https://" + main + "/"} {
		equal(t, exchange(t, main, target, "evil.example").StatusCode, 400)
	}
	equal(t, exchangeMethod(t, main, "CONNECT", main, "evil.example").StatusCode, 400)
	double := exchangeMethod(t, main, "POST", "//"+main+"/api/v1/browser/pair", "evil.example")
	equal(t, double.StatusCode, 405)
	equal(t, strings.Contains(double.Header.Get("Content-Security-Policy"), "ws://"+main), false)
	for _, n := range []int{65534, 65535} {
		const prefix = "/api/v1/me?"
		want := 200
		if n > 65534 {
			want = 414
		}
		equal(t, exchange(t, main, prefix+strings.Repeat("a", n-len(prefix)), main).StatusCode, want)
	}
}
func TestLiteralPath(t *testing.T) {
	a := open(t, config(t, nil))
	w := call(a, "GET", "/api/v1/a|b?ignore", "")
	equal(t, w.Body.String(), `{"error":"no such route: /api/v1/a|b"}`)
}

func TestWrongMethodGuard(t *testing.T) {
	a := open(t, config(t, publicEnv()))
	for host, want := range map[string]int{public: 401, "evil.example": 403} {
		w := call(a, "PUT", apiRoot+"/tokens", "", "Host", host)
		status(t, w, want)
		equal(t, w.Header().Get("Allow"), "GET,HEAD,POST")
		equal(t, call(a, "GET", apiRoot+"/tokens", "", "Host", host).Header().Get("Allow"), "")
	}
}

func TestHandlerHeaders(t *testing.T) {
	a := open(t, config(t, publicEnv()))
	a.routes = []route{{"GET", apiRoot + "/file", signedIn, func(r *request) response {
		for _, name := range []string{"Cache-Control", "Referrer-Policy", "X-Content-Type-Options", "Strict-Transport-Security", "Content-Security-Policy", "X-Frame-Options"} {
			r.out.Set(name, "custom")
		}
		return plain(200, "file")
	}}}
	w := call(a, "GET", apiRoot+"/file", "", "Cookie", session(t, a, "alice@example.com"))
	status(t, w, 200)
	for k, v := range map[string]string{
		"Cache-Control": "no-store", "Referrer-Policy": "same-origin", "X-Content-Type-Options": "nosniff",
		"Strict-Transport-Security": "max-age=31536000", "Content-Security-Policy": "custom", "X-Frame-Options": "custom",
	} {
		if got := w.Result().Header.Get(k); got != v {
			t.Errorf("%s = %s, want %s", k, got, v)
		}
	}
}

func TestToolAccess(t *testing.T) {
	const private = "127.0.0.2:4680"
	for _, env := range []environment{nil, publicEnv(), {auth.EnvPrivateURLs: "http://" + private}} {
		a := open(t, config(t, env))
		at := slices.IndexFunc(a.routes, func(row route) bool { return row.access == tool })
		a.routes[at].handle = func(r *request) response { return plain(200, r.PathValue("token")) }
		send := func(peer, host, forward string, onPrivate bool, headers ...string) *httptest.ResponseRecorder {
			raw := httptest.NewRequest("POST", apiRoot+"/mcp/agent", nil)
			raw.RemoteAddr = peer
			raw.Host = host
			if forward != "" {
				raw.Header.Set(forward, "")
			}
			for i := 0; i < len(headers); i += 2 {
				raw.Header.Set(headers[i], headers[i+1])
			}
			w := httptest.NewRecorder()
			a.serve(w, raw, onPrivate)
			return w
		}
		for _, peer := range []string{local, "[::1]:42", "[::ffff:127.0.0.1]:42"} {
			equal(t, send(peer, local, "", false).Body.String(), "agent")
		}
		for _, peer := range []string{"", "100.64.0.2:42", "192.0.2.1:42"} {
			w := send(peer, local, "", false)
			status(t, w, 404)
			equal(t, w.Body.String(), `{"error":"unknown tool endpoint"}`)
		}
		if a.private != nil {
			h := pair(t, a, local, "")
			for _, listener := range []bool{false, true} {
				status(t, send(local, private, "", listener, h[4:]...), 404)
			}
			continue
		}
		for _, forward := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP"} {
			status(t, send(local, local, forward, false), 404)
		}
		if a.public != nil {
			status(t, send(local, public, "", false), http.StatusNotFound)
		}
	}
}
