package outbound

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSave(t *testing.T) {
	body := strings.Repeat("x", 100)
	mux := http.NewServeMux()
	s := httptest.NewServer(mux)
	defer s.Close()
	answer := func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }
	mux.HandleFunc("/file", answer)
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/file#part", http.StatusFound) })
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop", http.StatusFound) })
	mux.HandleFunc("/plain", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.org/file", http.StatusFound)
	})
	mux.HandleFunc("/nowhere", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusFound) })
	mux.HandleFunc("/cut", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "200")
		_, _ = io.WriteString(w, body)
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "x")
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	})
	for _, c := range []struct {
		path   string
		limit  int64
		status int
		fails  string
	}{
		{"/file", 100, 200, ""},
		{"/moved", 100, 200, ""},
		{"/missing", 100, 404, ""},
		{"/file", 99, 0, "the response is larger than 99 bytes"},
		{"/loop", 100, 0, "too many redirects"},
		{"/plain", 100, 0, "the URL must be an https URL"},
		{"/nowhere", 100, 0, "http: no Location header in response"},
		{"/cut", 200, 0, "unexpected EOF"},
	} {
		client := New(Config{Timeout: 10 * time.Second, MaxBytes: c.limit, LoopbackHTTP: true})
		req, err := http.NewRequest("GET", s.URL+c.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		var saved bytes.Buffer
		status, err := client.Save(req, &saved)
		if c.fails != "" {
			if fmt.Sprint(err) != c.fails {
				t.Errorf("%s: %v, want %s", c.path, err, c.fails)
			}
			continue
		}
		if err != nil || status != c.status || status == 200 && saved.String() != body || status != 200 && saved.Len() > 0 {
			t.Errorf("%s: %d %q %v", c.path, status, &saved, err)
		}
	}

	req, _ := http.NewRequest("GET", s.URL+"/slow", nil)
	_, err := New(Config{Timeout: 50 * time.Millisecond, MaxBytes: 100, LoopbackHTTP: true}).Save(req, io.Discard)
	if _, ok := errors.AsType[Deadline](err); !ok {
		t.Errorf("a body that stalls: %v", err)
	}
	if _, err := New(Config{Timeout: time.Second, MaxBytes: 100}).Save(req, io.Discard); fmt.Sprint(err) != "the URL must be an https URL" {
		t.Error(err)
	}
}
