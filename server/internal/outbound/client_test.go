package outbound

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRestrictions(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Location", "/end")
		w.WriteHeader(302)
	}))
	defer s.Close()
	c := New(Config{Timeout: time.Second, MaxBytes: 100})
	for _, m := range []string{"GET", "POST"} {
		req, _ := http.NewRequest(m, s.URL, nil)
		if _, err := c.Do(req); fmt.Sprint(err) != "the URL must be an https URL" {
			t.Fatal(err)
		}
	}
	c = New(Config{Timeout: time.Second, MaxBytes: 100, LoopbackHTTP: true})
	for _, u := range []string{"http://example.org", "http://example.org:8080", "http://192.0.2.1:8080", "http://localhost", "http://127.0.0.1", "http://localhost:80", "http://[::1]:8080", "ftp://127.0.0.1:8080"} {
		req, _ := http.NewRequest("GET", u, nil)
		if _, err := c.Do(req); fmt.Sprint(err) != "the URL must be an https URL" {
			t.Fatal(u, err)
		}
	}
	req, _ := http.NewRequest("GET", s.URL+"#frag", nil)
	if _, err := c.Do(req); fmt.Sprint(err) != "the URL must not have a fragment" {
		t.Fatal(err)
	}
	req.URL.Fragment = ""
	if c.transport.Proxy != nil || c.transport.TLSClientConfig.RootCAs == nil ||
		c.transport.TLSClientConfig.MinVersion < tls.VersionTLS12 {
		t.Fatal("transport settings")
	}
	r, err := c.Do(req)
	if err != nil || r.Status != 302 || hits.Load() != 1 {
		t.Fatal(r, err)
	}
	blocked := New(
		Config{
			Timeout:      time.Second,
			LoopbackHTTP: true,
			AllowAddress: func(a netip.Addr) bool { return !a.IsLoopback() },
		},
	)
	if _, err := blocked.Do(req); err == nil || hits.Load() != 1 {
		t.Fatal("filtered address contacted")
	}
}

func TestTLS(t *testing.T) {
	s := httptest.NewTLSServer(
		http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) { t.Error("accepted untrusted certificate") },
		),
	)
	defer s.Close()
	req, _ := http.NewRequest("GET", s.URL+"/private", nil)
	_, err := New(Config{Timeout: time.Second}).Do(req)
	if err == nil || !strings.Contains(err.Error(), "certificate") ||
		strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
}

func TestConnections(t *testing.T) {
	peers := make(chan string, 2)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peers <- r.RemoteAddr
	}))
	defer s.Close()
	c := New(Config{LoopbackHTTP: true, Timeout: time.Second, AllowAddress: netip.Addr.IsLoopback})
	for range 2 {
		req, err := http.NewRequest("GET", s.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Do(req); err != nil {
			t.Fatal(err)
		}
	}
	first := <-peers
	if first == <-peers {
		t.Fatal("connection reused")
	}
	req, _ := http.NewRequest("GET", "/keys", nil)
	if _, err := c.Do(req); fmt.Sprint(err) != "the URL has no host" {
		t.Fatal(err)
	}
}

func TestLimits(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow":
			<-r.Context().Done()
		case "/declared":
			w.Header().Set("Content-Length", "5")
		case "/chunked":
			w.(http.Flusher).Flush()
			fmt.Fprint(w, "12345")
		default:
			fmt.Fprint(w, "1234")
		}
	}))
	defer s.Close()
	for _, path := range []string{"/", "/declared", "/chunked", "/slow"} {
		timeout := time.Second
		if path == "/slow" {
			timeout = 50 * time.Millisecond
		}
		req, _ := http.NewRequestWithContext(context.Background(), "GET", s.URL+path, nil)
		r, err := New(Config{Timeout: timeout, MaxBytes: 4, LoopbackHTTP: true}).Do(req)
		switch path {
		case "/":
			if err != nil || string(r.Body) != "1234" {
				t.Fatal(err)
			}
		case "/slow":
			if fmt.Sprint(err) != "no answer within 50ms" {
				t.Fatal(err)
			}
		default:
			if fmt.Sprint(err) != "the response is larger than 4 bytes" {
				t.Fatal(path, err)
			}
		}
	}
}

func TestTLSHandshake(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	first := make(chan byte, 1)
	go func() {
		defer close(first)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		var b [1]byte
		if _, err := io.ReadFull(conn, b[:]); err == nil {
			first <- b[0]
		}
	}()
	req, _ := http.NewRequestWithContext(t.Context(), "GET", "https://"+listener.Addr().String()+"/keys", nil)
	_, err = New(Config{Timeout: 2 * time.Second}).Do(req)
	listener.Close()
	if b := <-first; err == nil || b != 0x16 {
		t.Fatalf("first record %x, err %v", b, err)
	}
}
