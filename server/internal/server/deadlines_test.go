package server

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type pipeListener struct {
	net.Conn
	next chan net.Conn
}

func (l *pipeListener) Accept() (net.Conn, error) {
	c, ok := <-l.next
	if !ok {
		return nil, net.ErrClosed
	}
	return c, nil
}
func (l *pipeListener) Addr() net.Addr { return l.LocalAddr() }
func (l *pipeListener) Close() error   { close(l.next); return nil }

func withPipe(t *testing.T, routes []route, run func(*testing.T, net.Conn)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		a := open(t, config(t, nil))
		a.routes = routes
		server, client := net.Pipe()
		check(t, client.SetDeadline(time.Now().Add(4*time.Minute)))
		l := &pipeListener{server, make(chan net.Conn, 1)}
		l.next <- server
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- serveUntil(ctx, l, a) }()
		defer func() { stop(); client.Close(); check(t, <-done) }()
		run(t, client)
	})
}

func TestHeaderDeadline(t *testing.T) {
	withPipe(t, nil, func(t *testing.T, c net.Conn) {
		_, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: local")
		check(t, err)
		start := time.Now()
		_, err = c.Read(make([]byte, 1))
		equal(t, err, io.EOF)
		equal(t, time.Since(start), 30*time.Second)
	})
}

func TestHeaderSize(t *testing.T) {
	main, _ := startServer(t, open(t, config(t, nil)))
	for n, want := range map[int]int{400 << 10: 200, 410 << 10: 431} {
		equal(t, exchange(t, main, "/", main, "X-Long: "+strings.Repeat("x", n)+"\r\n").StatusCode, want)
	}
}

func TestBodyDeadline(t *testing.T) {
	routes := []route{{"POST", "/api/upload", anyone, upload(func(r *request) response {
		n, err := io.Copy(io.Discard, r.Body)
		if err != nil {
			return plain(408, err.Error())
		}
		return plain(200, fmt.Sprint(n))
	})}}
	for _, tc := range []struct {
		name         string
		delay        time.Duration
		chunks, want int
		wait         time.Duration
	}{
		{"slow", 10 * time.Second, 5, 200, 0},
		{"stall", 10 * time.Second, 2, 408, 30 * time.Second},
		{"no progress", 0, 0, 408, 30 * time.Second},
		{"trickle", 26 * time.Second, 4, 408, 16 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withPipe(t, routes, func(t *testing.T, c net.Conn) {
				_, err := io.WriteString(c, "POST /api/upload HTTP/1.1\r\nHost: localhost\r\nContent-Length: 20971520\r\nConnection: close\r\n\r\n")
				check(t, err)
				chunk := make([]byte, 4<<20)
				for range tc.chunks {
					time.Sleep(tc.delay)
					_, err := c.Write(chunk)
					check(t, err)
				}
				last := time.Now()
				res, err := http.ReadResponse(bufio.NewReader(c), nil)
				check(t, err)
				defer res.Body.Close()
				equal(t, res.StatusCode, tc.want)
				if tc.want == 408 {
					equal(t, time.Since(last), tc.wait)
				} else {
					data, err := io.ReadAll(res.Body)
					check(t, err)
					equal(t, string(data), "20971520")
				}
			})
		})
	}
}

func TestSocketHasNoDeadline(t *testing.T) {
	routes := []route{{"GET", "/api/socket", anyone, func(r *request) response {
		return response{stream: func(w http.ResponseWriter) {
			conn, buf, err := http.NewResponseController(w).Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			if b, err := buf.ReadByte(); err == nil {
				conn.Write([]byte{b})
			}
		}}
	}}}
	withPipe(t, routes, func(t *testing.T, c net.Conn) {
		_, err := io.WriteString(c, "GET /api/socket HTTP/1.1\r\nHost: localhost\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		check(t, err)
		time.Sleep(time.Minute)
		_, err = io.WriteString(c, "x")
		check(t, err)
		b, err := bufio.NewReader(c).ReadByte()
		check(t, err)
		equal(t, b, byte('x'))
	})
}

func TestJSONDeadline(t *testing.T) {
	withPipe(t, routes, func(t *testing.T, c net.Conn) {
		_, err := io.WriteString(c, "POST /api/v1/tokens HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/json\r\nContent-Length: 12\r\nConnection: close\r\n\r\n")
		check(t, err)
		for _, part := range []string{`{"name":"`, "x", `"}`} {
			time.Sleep(20 * time.Second)
			_, err = io.WriteString(c, part)
			check(t, err)
		}
		res, err := http.ReadResponse(bufio.NewReader(c), nil)
		check(t, err)
		defer res.Body.Close()
		equal(t, res.StatusCode, 409)
	})
}

func TestSlowAnswerKeepsItsContext(t *testing.T) {
	routes := []route{{"POST", "/api/slow", anyone, func(r *request) response {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			return plain(400, err.Error())
		}
		time.Sleep(2 * time.Minute)
		if err := r.Context().Err(); err != nil {
			return plain(500, err.Error())
		}
		return plain(200, "done")
	}}}
	for name, head := range map[string]string{
		"length":  "Content-Length: 4\r\n\r\nbody",
		"chunked": "Transfer-Encoding: chunked\r\n\r\n4\r\nbody\r\n0\r\n\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			withPipe(t, routes, func(t *testing.T, c net.Conn) {
				_, err := io.WriteString(c, "POST /api/slow HTTP/1.1\r\nHost: localhost\r\n"+head)
				check(t, err)
				res, err := http.ReadResponse(bufio.NewReader(c), nil)
				check(t, err)
				defer res.Body.Close()
				equal(t, res.StatusCode, 200)
			})
		})
	}
}
