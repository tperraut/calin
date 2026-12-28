package install

import (
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTLSAlert(t *testing.T) {
	s := httptest.NewUnstartedServer(http.NotFoundHandler())
	s.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		return nil, errors.New("no certificate yet")
	}}
	s.StartTLS()
	defer s.Close()
	_, err := SystemProbes{}.Get(t.Context(), s.URL)
	if !errors.Is(err, ErrTLS) {
		t.Fatalf("a refused handshake is not a TLS failure: %v", err)
	}
}
