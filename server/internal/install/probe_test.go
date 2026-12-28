package install

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const health = `{"name":"calin","auth":"required"}`

func TestLoopbackGet(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/health" || r.Proto != "HTTP/1.1" || r.Header.Get("Authorization") != "" || r.Header.Get("Accept") != "application/json" || r.UserAgent() != "calin-install/0.0.1" {
			t.Error("wrong request")
		}
		_, _ = io.WriteString(w, health)
	}))
	defer s.Close()
	p := SystemProbes{}
	url := s.URL + "/api/v1/health"
	r, err := p.Get(t.Context(), url)
	check(t, err)
	equal(t, r.Status, 200)
	equal(t, string(r.Body), health)
	_, err = p.GetLimited(t.Context(), url, 5)
	equal(t, err.Error(), "the answer is larger than 5 bytes")
}
func TestRedirect(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://127.0.0.1:1/")
		w.WriteHeader(302)
	}))
	defer s.Close()
	r, err := SystemProbes{}.Get(t.Context(), s.URL)
	check(t, err)
	equal(t, r.Status, 302)
}
func TestClosedPort(t *testing.T) {
	s := httptest.NewServer(http.NotFoundHandler())
	s.Close()
	_, err := SystemProbes{}.Get(t.Context(), s.URL)
	equal(t, errors.Is(err, ErrConnect), true)
}
func TestTLS(t *testing.T) {
	s := httptest.NewServer(http.NotFoundHandler())
	defer s.Close()
	_, err := SystemProbes{}.Get(t.Context(), strings.Replace(s.URL, "http:", "https:", 1))
	equal(t, errors.Is(err, ErrTLS), true)
}
func TestCommandProbe(t *testing.T) {
	p := SystemProbes{}
	out, err := p.Run(t.Context(), "sh", "-c", "echo out; echo err >&2; exit 3")
	check(t, err)
	equal(t, *out.Code, 3)
	equal(t, out.Stdout, "out\n")
	equal(t, out.Stderr, "err\n")
	_, err = p.Run(t.Context(), "calin-install-no-such-program")
	equal(t, err, ErrNotFound)
}
func TestFileProbe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "calin.env")
	check(t, os.WriteFile(path, []byte("A=1\n"), 0600))
	p := SystemProbes{}
	info, err := p.Metadata(path)
	check(t, err)
	equal(t, info.Mode, uint32(0600))
	equal(t, info.UID, uint32(os.Getuid()))
	b, err := p.Read(path)
	check(t, err)
	equal(t, string(b), "A=1\n")
	_, err = p.Metadata(filepath.Join(dir, "absent"))
	equal(t, errors.Is(err, os.ErrNotExist), true)
}
