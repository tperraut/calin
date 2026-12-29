package auth

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"

	"calin/internal/secret"
	"calin/internal/testkit/signin"
)

const clientID = "my id:1"
const clientPassword = "p@ss/w~rd+"

type provider struct {
	*signin.Provider
	server *httptest.Server
	clock  *ManualClock
	client *OIDCClient
	issuer string
}

func newProvider(t *testing.T, confidential, rsaKey bool) *provider {
	t.Helper()
	h := &provider{clock: NewManualClock(start)}
	h.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(h.server.Close)
	h.issuer = h.server.URL + "/realm"
	v := env{
		EnvPublicURL:    "http://localhost:4680",
		EnvIssuer:       h.issuer,
		EnvClientID:     clientID,
		EnvAllowedUsers: "alice@example.com,sub:listed",
	}
	c := signin.Config{Issuer: h.issuer, ClientID: clientID, Claims: claims(), Now: h.clock.Now, RSA: rsaKey}
	if confidential {
		v[EnvClientSecret] = clientPassword
		c.User, c.Password = "my+id%3A1", "p%40ss%2Fw%7Erd%2B"
	}
	var e error
	h.Provider, e = signin.New(c)
	noErr(t, e)
	m, e := v.read(true)
	noErr(t, e)
	h.client = NewOIDCClient(*m.Public, h.clock, Cookies{Suffix: "_go"})
	return h
}

func (h *provider) finish(
	t *testing.T,
	addr netip.Addr,
	ref secret.Secret,
	p url.Values,
) (LoginSuccess, error) {
	t.Helper()
	code := "a/b+c d&e=f" + randomText(16)
	h.Grant(code, p)
	q := ParseCallback("state=" + p.Get("state") + "&code=" + url.QueryEscape(code))
	return h.client.FinishLogin(t.Context(), addr, ref, q)
}

func (h *provider) login(t *testing.T, addr netip.Addr) (LoginSuccess, error) {
	t.Helper()
	_, ref, p := begin(t, h, addr, "/sessions/42?tab=diff#top")
	return h.finish(t, addr, ref, p)
}
