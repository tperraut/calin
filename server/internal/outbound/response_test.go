package outbound

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestMappedFilter(t *testing.T) {
	var seen netip.Addr
	filter := addressFilter(func(a netip.Addr) bool { seen = a; return false })
	err := filter(t.Context(), "tcp6", "[::ffff:192.0.2.1]:443", nil)
	if err == nil || seen != netip.MustParseAddr("192.0.2.1") {
		t.Fatalf("filter saw %v, got %v", seen, err)
	}
}

func TestResponseHeaderLimit(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size := 400 * 1024
		if r.URL.Path == "/over" {
			size = 408 * 1024
		}
		w.Header().Set("X-Long", string(bytes.Repeat([]byte("x"), size)))
		fmt.Fprint(w, "ok")
	}))
	defer s.Close()
	c := New(Config{LoopbackHTTP: true, Timeout: 3 * time.Second, MaxBytes: 20})
	for _, path := range []string{"/under", "/over"} {
		req, _ := http.NewRequestWithContext(t.Context(), "GET", s.URL+path, nil)
		r, err := c.Do(req)
		if path == "/under" && (err != nil || string(r.Body) != "ok") || path == "/over" && err == nil {
			t.Fatalf("%s: status=%d err=%v", path, r.Status, err)
		}
	}
}

func TestNoDecompression(t *testing.T) {
	var buf bytes.Buffer
	zip := gzip.NewWriter(&buf)
	_, _ = zip.Write(bytes.Repeat([]byte("a"), 8192))
	if err := zip.Close(); err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept-Encoding") != "" {
			t.Error("requested compression")
		}
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(buf.Bytes())
	}))
	defer s.Close()
	req, _ := http.NewRequestWithContext(t.Context(), "GET", s.URL, nil)
	r, err := New(Config{LoopbackHTTP: true, Timeout: time.Second, MaxBytes: 128}).Do(req)
	if err != nil || !bytes.Equal(r.Body, buf.Bytes()) {
		t.Fatal("compressed body changed", err)
	}
}
