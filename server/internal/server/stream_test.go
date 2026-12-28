package server

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestGuardedStream(t *testing.T) {
	a := open(t, config(t, publicEnv()))
	cookie := session(t, a, "alice@example.com")
	a.routes = []route{{"GET", "/api/download", paired, func(r *request) response {
		return response{stream: func(w http.ResponseWriter) {
			w.Header().Set("Cache-Control", "public")
			io.WriteString(w, "a ")
			_ = http.NewResponseController(w).Flush()
			io.WriteString(w, "file")
		}}
	}}}
	status(t, call(a, "GET", "/api/download", ""), 401)
	w := call(a, "GET", "/api/download", "", "Cookie", cookie)
	equal(t, w.Flushed, true)
	equal(t, w.Result().Header.Get("Cache-Control"), "no-store")
	equal(t, w.Result().Header.Get("Content-Length"), "")
	equal(t, w.Body.String(), "a file")
}

func TestSocketShutdown(t *testing.T) {
	a := open(t, config(t, publicEnv()))
	cookie := session(t, a, "alice@example.com")
	exited := make(chan error, 1)
	a.routes = []route{{"GET", "/api/socket", paired, func(r *request) response {
		return response{stream: func(w http.ResponseWriter) {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				exited <- err
				return
			}
			defer conn.Close()
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := r.credentialContext(parent)
			io.WriteString(conn, "connected\n")
			<-ctx.Done()
			exited <- ctx.Err()
		}}
	}}}
	main, stop := startServer(t, a)
	conn, err := net.Dial("tcp", main)
	check(t, err)
	defer conn.Close()
	check(t, conn.SetDeadline(time.Now().Add(4*time.Second)))
	_, err = io.WriteString(conn, "GET /api/socket HTTP/1.1\r\nHost: localhost\r\nCookie: "+cookie+"\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	check(t, err)
	line, err := bufio.NewReader(conn).ReadString('\n')
	check(t, err)
	equal(t, line, "connected\n")
	stop()
	select {
	case err := <-exited:
		equal(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("socket survived shutdown")
	}
}

func TestShutdownWhileStreaming(t *testing.T) {
	a := open(t, config(t, publicEnv()))
	cookie := session(t, a, "alice@example.com")
	a.routes = []route{{"GET", "/api/stream", paired, func(r *request) response {
		return response{stream: func(w http.ResponseWriter) {
			ctx := r.credentialContext(r.Context())
			w.WriteHeader(200)
			_ = http.NewResponseController(w).Flush()
			<-ctx.Done()
		}}
	}}}
	main, stop := startServer(t, a)
	conn, err := net.Dial("tcp", main)
	check(t, err)
	defer conn.Close()
	check(t, conn.SetDeadline(time.Now().Add(4*time.Second)))
	_, err = io.WriteString(conn, "GET /api/stream HTTP/1.1\r\nHost: localhost\r\nCookie: "+cookie+"\r\n\r\n")
	check(t, err)
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	check(t, err)
	defer res.Body.Close()
	equal(t, res.StatusCode, 200)
	equal(t, res.Header.Get("Cache-Control"), "no-store")
	stop()
	_, err = io.ReadAll(res.Body)
	check(t, err)
}
