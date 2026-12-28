package server

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/proto"
)

func routeApp(t *testing.T, e environment) *App {
	c := config(t, e)
	c.GcloudBin = filepath.Join(c.Home, "missing")
	c.Health = func(context.Context) proto.Health { return proto.Health{Name: "calin", Version: "test", DryRun: true} }
	a := open(t, c)
	t.Cleanup(func() { check(t, a.Close()) })
	return a
}

func TestPublicRoutes(t *testing.T) {
	a := routeApp(t, publicEnv())
	cookie := session(t, a, "alice@example.com")
	d := token(t, a, cookie)
	for _, row := range routes {
		if !apiPath(row.path) {
			continue
		}
		path := strings.ReplaceAll(row.path, "{id}", "x")
		for _, method := range []string{"GET", "HEAD", "PUT", "DELETE", "POST", "OPTIONS", "PATCH"} {
			w := call(a, method, path, "{}", "Host", public)
			if path == apiRoot+"/health" && (method == "GET" || method == "HEAD") {
				status(t, w, 200)
				if method == "GET" {
					equal(t, w.Body.String(), `{"name":"calin","auth":"required"}`)
				}
			} else {
				status(t, w, 401)
				equal(t, w.Header().Get("WWW-Authenticate"), "Bearer")
				if method != "HEAD" {
					equal(t, w.Body.String(), `{"error":"sign-in is required"}`)
				}
			}
		}
		for _, headers := range [][]string{{"Cookie", cookie}, {"Authorization", "Bearer " + d.Token}} {
			w := call(a, row.method, path, "{}", headers...)
			if w.Code == 401 || w.Code == 405 {
				t.Errorf("%s %s refused %d", row.method, path, w.Code)
			}
			if path == apiRoot+"/health" {
				equal(t, read[proto.Health](t, w, 200).Version, "test")
			}
		}
	}
	for _, path := range []string{"/api", "/api/v1/nope", "/api//v1/me", "/api/v1/me/", "/api/v1/../me", "/api/v1%2Fme", "/api/v1/Me", "/api/v1/mcp/abc/extra"} {
		status(t, call(a, "GET", path, ""), 401)
	}
	status(t, call(a, "POST", "/api/v1/tokens", `{"name":"ok"}`, "Host", public, "Origin", "http://"+local, "Cookie", cookie), 403)
	status(t, call(a, "POST", "/api/v1/tokens", `{"name":"ok"}`, "Host", public, "Origin", site, "Cookie", cookie), 201)
}

func TestRouteMethods(t *testing.T) {
	a := routeApp(t, nil)
	allowed := map[string]bool{}
	for _, row := range routes {
		path := strings.ReplaceAll(row.path, "{id}", "x")
		allowed[row.method+" "+path] = true
		if row.method == "GET" {
			allowed["HEAD "+path] = true
		}
	}
	for _, row := range routes {
		if !apiPath(row.path) {
			continue
		}
		path := strings.ReplaceAll(row.path, "{id}", "x")
		for _, method := range []string{"GET", "HEAD", "PUT", "DELETE", "POST", "OPTIONS", "PATCH"} {
			w := call(a, method, path, "{}")
			if (w.Code != 405) != allowed[method+" "+path] {
				t.Errorf("%s %s: %d", method, path, w.Code)
			}
			if method == "POST" || method == "DELETE" || method == "PUT" {
				status(t, call(a, method, path, "{}", "Origin", "https://evil.example"), 403)
			}
		}
	}
}
func TestPrivateRoutes(t *testing.T) {
	a := routeApp(t, privateEnv())
	first := pair(t, a, local, "")
	h := pair(t, a, tail, issueCode(t, a, first))
	for _, via := range []http.Handler{a, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { a.serve(w, r, true) })} {
		for _, row := range routes {
			if !apiPath(row.path) {
				continue
			}
			path := strings.ReplaceAll(row.path, "{id}", "x")
			w := call(via, row.method, path, "{}", h[:4]...)
			switch path {
			case apiRoot + "/browser":
				status(t, w, 200)
			case apiRoot + "/browser/pair":
				status(t, w, 403)
				equal(t, strings.Contains(w.Body.String(), "pairs with a code"), true)
			default:
				status(t, w, 403)
				equal(t, strings.Contains(w.Body.String(), "not paired"), true)
			}
			w = call(via, row.method, path, "{}", h...)
			if w.Code == 403 && strings.Contains(w.Body.String(), "not paired") {
				t.Errorf("paired browser refused on %s", path)
			}
		}
		for _, path := range []string{"/api/v1/nope", "/api/v1", "/api/v1/browser/../sessions", "/api/v1/browser/", "/api/v1/mcp/token"} {
			status(t, call(via, "GET", path, "", h[:4]...), 403)
		}
	}
}
func TestPairedRoutes(t *testing.T) {
	a := routeApp(t, nil)
	h := pair(t, a, local, "")
	for _, row := range routes {
		if row.access != paired {
			continue
		}
		path := strings.ReplaceAll(row.path, "{id}", "x")
		for _, half := range [][]string{nil, h[:6], h[6:]} {
			status(t, call(a, row.method, path, "{}", half...), 403)
		}
		if w := call(a, row.method, path, "{}", h...); w.Code == 403 {
			t.Fatalf("paired browser refused on %s", path)
		}
	}
}
