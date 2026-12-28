package server

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"calin/internal/auth"
	"calin/internal/proto"
)

func rawAnswer(t *testing.T, address, request string) string {
	t.Helper()
	conn, err := net.DialTimeout("tcp", address, time.Second)
	check(t, err)
	defer conn.Close()
	check(t, conn.SetDeadline(time.Now().Add(4*time.Second)))
	_, err = io.WriteString(conn, request)
	check(t, err)
	data, err := io.ReadAll(conn)
	check(t, err)
	return string(data)
}

func refusedAnswer(t *testing.T, name, answer string) {
	t.Helper()
	if !strings.HasPrefix(answer, "HTTP/1.1 4") {
		line, _, _ := strings.Cut(answer, "\r\n")
		t.Errorf("%s: %s", name, line)
	}
}

func TestAbsoluteTargetDoesNotReplaceHost(t *testing.T) {
	ln, err := net.Listen("tcp", "[::1]:0")
	check(t, err)
	private := ln.Addr().String()
	check(t, ln.Close())
	for name, env := range map[string]environment{"local": nil, "public": publicEnv(), "private": {auth.EnvPrivateURLs: "http://" + private + ",https://proxy.example"}} {
		t.Run(name, func(t *testing.T) {
			main, _ := startServer(t, open(t, config(t, env)))
			host := "evil.example"
			if name == "private" {
				host = "proxy.example"
				refusedAnswer(t, "files on the private listener", rawAnswer(t, private,
					"GET http://"+private+"/ HTTP/1.1\r\nHost: evil.example\r\nConnection: close\r\n\r\n"))
			}
			refusedAnswer(t, "read", rawAnswer(t, main,
				"GET http://"+main+"/api/v1/health HTTP/1.1\r\nHost: "+host+"\r\nConnection: close\r\n\r\n"))
			if name != "public" {
				refusedAnswer(t, "first pairing", rawAnswer(t, main,
					"POST http://"+main+"/api/v1/browser/pair HTTP/1.1\r\nHost: "+host+"\r\nOrigin: http://"+main+
						"\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}"))
			}
		})
	}
}

func TestLongTarget(t *testing.T) {
	main, _ := startServer(t, open(t, config(t, nil)))
	equal(t, exchange(t, main, "/api/v1/me?"+strings.Repeat("a", 70000), main).StatusCode, http.StatusRequestURITooLong)
}

func TestJSONContentTypes(t *testing.T) {
	for _, typ := range []string{"application/+json", "application/json ; charset=utf-8", "application/json; charset = utf-8"} {
		r, err := http.NewRequest("POST", "/", strings.NewReader(`{"name":"x"}`))
		check(t, err)
		r.Header.Set("Content-Type", typ)
		if _, bad := readJSON[proto.CreateDeviceTokenRequest](r); bad.code != 400 {
			t.Errorf("%q accepted", typ)
		}
	}
}

func logged(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return &logs
}

func TestRefusalsAreLogged(t *testing.T) {
	logs := logged(t)
	a, p, _ := fakeLogin(t)
	pending, path := start(t, a, "/")
	status(t, call(a, "GET", path, ""), 400)
	status(t, call(a, "GET", strings.Split(path, "&")[0]+"&code=invalid", "", "Cookie", pending), 400)
	if n := strings.Count(logs.String(), "sign-in failed"); n != 2 {
		t.Errorf("%d of 2 failed sign-ins logged", n)
	}
	p.down.Store(true)
	c := config(t, publicEnv())
	check(t, os.WriteFile(filepath.Join(c.Home, AuthFile), []byte("{"), 0o600))
	logs.Reset()
	open(t, c)
	if !strings.Contains(logs.String(), "sign-in store") {
		t.Error("a corrupt sign-in store was replaced in silence")
	}
}

func TestPanicIsLogged(t *testing.T) {
	logs := logged(t)
	a := open(t, config(t, nil))
	a.routes = append([]route{{"GET", apiRoot + "/panic", anyone, func(*request) response { panic("handler failed") }}}, a.routes...)
	main, stop := startServer(t, a)
	conn, err := net.Dial("tcp", main)
	check(t, err)
	defer conn.Close()
	_, err = io.WriteString(conn, "GET /api/v1/panic HTTP/1.1\r\nHost: localhost\r\n\r\n")
	check(t, err)
	check(t, conn.SetDeadline(time.Now().Add(4*time.Second)))
	_, _ = io.ReadAll(conn)
	stop()
	requireLog(t, logs, "ERROR", "http: panic serving", "handler failed", "review_test.go")
	if !strings.Contains(logs.String(), "handler failed") {
		t.Error("a handler panic left no trace")
	}
}
