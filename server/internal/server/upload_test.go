package server

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
)

func TestRouteBodyLimit(t *testing.T) {
	a := open(t, config(t, nil))
	echo := func(r *request) response {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return plain(413, "too large")
		}
		return plain(200, string(b))
	}
	a.routes = []route{
		{"POST", "/api/small", anyone, withBodyLimit(8, echo)},
		{"POST", "/api/larger", anyone, withBodyLimit(9, echo)},
	}
	for _, n := range []int{8, 9} {
		body := strings.Repeat("x", n)
		w := call(a, "POST", "/api/small", body)
		if n == 8 {
			equal(t, w.Body.String(), body)
		} else {
			status(t, w, 413)
		}
		equal(t, call(a, "POST", "/api/larger", body).Body.String(), body)
	}
}

func TestUploadTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := open(t, config(t, nil))
		entered := make(chan struct{}, 6)
		release := make(chan struct{})
		defer close(release)
		save := func(r *request) response {
			entered <- struct{}{}
			<-release
			return response{code: 201}
		}
		a.routes = []route{{"POST", "/api/upload", anyone, upload(save)}}
		send := func(ctx context.Context) <-chan int {
			done := make(chan int, 1)
			go func() {
				w := httptest.NewRecorder()
				r := httptest.NewRequestWithContext(ctx, "POST", "/api/upload", strings.NewReader("bytes"))
				r.Host = local
				a.ServeHTTP(w, r)
				done <- w.Code
			}()
			return done
		}
		for range 4 {
			send(t.Context())
		}
		synctest.Wait()
		equal(t, len(entered), 4)
		oversize := httptest.NewRequest("POST", "/api/upload", nil)
		oversize.Host = local
		oversize.ContentLength = (20 << 20) + 1
		w := httptest.NewRecorder()
		a.ServeHTTP(w, oversize)
		status(t, w, 413)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		fifth := send(ctx)
		synctest.Wait()
		equal(t, len(entered), 4)
		cancel()
		synctest.Wait()
		select {
		case code := <-fifth:
			equal(t, code, 503)
		default:
			t.Fatal("waiting upload did not stop")
		}
		send(t.Context())
		release <- struct{}{}
		synctest.Wait()
		equal(t, len(entered), 5)
	})
}
