package server

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/core"
)

func requireLog(t *testing.T, logs *bytes.Buffer, level, msg string, facts ...string) {
	t.Helper()
	for line := range strings.Lines(logs.String()) {
		if !strings.Contains(line, "level="+level+" msg=\""+msg) {
			continue
		}
		found := true
		for _, fact := range facts {
			found = found && strings.Contains(line, fact)
		}
		if found {
			return
		}
	}
	t.Errorf("missing %s %q with %v", level, msg, facts)
}

func TestStoreLogs(t *testing.T) {
	logs := logged(t)
	for file, msg := range map[string]string{AuthFile: "the sign-in store", PushSubscriptionsFile: "the push subscription store", BrowsersFile: "browsers.json"} {
		env := publicEnv()
		if file == BrowsersFile {
			env = nil
		}
		c := config(t, env)
		check(t, os.WriteFile(filepath.Join(c.Home, file), []byte(`{"version":"secret-marker"}`), 0600))
		check(t, open(t, c).Close())
		requireLog(t, logs, "WARN", msg+" could not be read")
	}
	equal(t, strings.Contains(logs.String(), "secret-marker"), false)
}

func TestBrowserLogs(t *testing.T) {
	logs := logged(t)
	c := config(t, nil)
	a := open(t, c)
	h := pair(t, a, local, "")
	code := issueCode(t, a, h)
	second := pair(t, a, local, code)
	requireLog(t, logs, "INFO", "a browser was paired")
	id := a.browsers.List(nil)[0].ID
	check(t, os.Mkdir(filepath.Join(c.Home, BrowsersFile+".tmp"), 0700))
	status(t, call(a, "DELETE", apiRoot+"/browsers/"+id, "", h...), 500)
	requireLog(t, logs, "INFO", "a paired browser was revoked")
	requireLog(t, logs, "ERROR", "a revoked browser is not out of browsers.json yet")
	for _, value := range []string{h[5], h[7], second[5], second[7], code} {
		equal(t, strings.Contains(logs.String(), value), false)
	}
}

func TestInternalFailureLogged(t *testing.T) {
	logs := logged(t)
	res := coreFailure(&core.Error{Kind: core.IO, Message: "index unavailable"})
	equal(t, res.code, 500)
	requireLog(t, logs, "ERROR", "request failed", "index unavailable")
}

func TestTransportErrorLogged(t *testing.T) {
	logs := logged(t)
	a := open(t, config(t, nil))
	a.routes = []route{{"GET", "/api/download", anyone, func(r *request) response {
		return response{stream: func(w http.ResponseWriter) {
			w.WriteHeader(200)
			w.WriteHeader(204)
		}}
	}}}
	main, stop := startServer(t, a)
	equal(t, exchange(t, main, "/api/download", main).StatusCode, 200)
	stop()
	requireLog(t, logs, "ERROR", "http: superfluous response.WriteHeader")
}
