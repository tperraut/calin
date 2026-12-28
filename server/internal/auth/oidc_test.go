package auth

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"

	"calin/internal/secret"
)

func document(issuer string) obj {
	return obj{
		"issuer":                           issuer,
		"authorization_endpoint":           issuer + "/authorize?tenant=a+b",
		"token_endpoint":                   issuer + "/token",
		"jwks_uri":                         issuer + "/keys",
		"code_challenge_methods_supported": []string{"S256"},
	}
}

func TestDiscovery(t *testing.T) {
	for _, s := range []string{"https://idp", "https://idp/", "https://idp/realms/calin", "https://idp/realms/calin/"} {
		u, e := discoveryURL(s)
		noErr(t, e)
		equal(t, u.String(), strings.TrimSuffix(s, "/")+"/.well-known/openid-configuration")
	}
	const issuer = "https://idp"
	for s, ok := range map[string]bool{"https://idp": true, "https://idp/": true, "https://idp//": false, "https://IDP": false, "https://idp/a": false, "http://idp": false, "https://idp.evil/": false} {
		equal(t, sameIssuer(s, issuer), ok)
		equal(t, sameIssuer(issuer, s), ok)
	}
	d := document(issuer)
	for _, body := range []string{"", "<html>not json</html>", "[]", "null", `{"issuer":5}`} {
		_, err := parseMetadata([]byte(body), issuer, false)
		check(t, strings.HasPrefix(fmt.Sprint(err), "the discovery document cannot be read: "))
	}
	parse := func(o obj) error { _, e := parseMetadata(encode(o), issuer, false); return e }
	m, e := parseMetadata(encode(modified(d, "issuer", issuer+"/")), issuer, false)
	noErr(t, e)
	equal(t, m.issuer, issuer+"/")
	equal(t, m.authorization.RawQuery, "tenant=a+b")
	for _, k := range []string{"issuer", "authorization_endpoint", "token_endpoint", "jwks_uri"} {
		check(t, strings.Contains(fmt.Sprint(parse(modified(d, k, nil))), "cannot be read: missing field `"+k+"`"))
	}
	for _, k := range []string{"authorization_endpoint", "token_endpoint", "jwks_uri"} {
		for v, want := range map[string]string{
			"http://idp:1": "must be an https URL", "http://127.0.0.1:9000/token": "must be an https URL", "/keys": "must be an https URL", "ftp://idp": "must be an https URL",
			"https://bad path": "contains whitespace, a control character or a backslash", "https://u:pw@idp": "must not contain credentials",
			"https://idp/#": "must not have a fragment", "https://idp#frag": "must not have a fragment", "https://idp\\evil": "contains whitespace, a control character or a backslash",
		} {
			equal(t, fmt.Sprint(parse(modified(d, k, v))), "the discovery document's "+k+" "+want)
		}
	}
	for _, v := range []any{nil, []string{"plain", "S256"}} {
		noErr(t, parse(modified(d, "code_challenge_methods_supported", v)))
	}
	for _, v := range []any{[]string{}, []string{"plain"}, []string{"s256"}, []any{"S256", nil}} {
		check(t, parse(modified(d, "code_challenge_methods_supported", v)) != nil)
	}
	d = modified(d, "code_challenge_methods_supported", []string{})
	d["issuer"] = "wrong"
	d["authorization_endpoint"] = "bad"
	d["token_endpoint"] = "bad"
	d["jwks_uri"] = "bad"
	for _, tc := range [][2]string{{"issuer", "another issuer"},
		{"code_challenge_methods_supported", "does not support PKCE"},
		{"authorization_endpoint", "authorization_endpoint"},
		{"token_endpoint", "token_endpoint"},
		{"jwks_uri", "jwks_uri"}} {
		check(t, strings.Contains(fmt.Sprint(parse(d)), tc[1]))
		d[tc[0]] = document(issuer)[tc[0]]
	}
	d = document("http://127.0.0.1:4680")
	_, e = parseMetadata(encode(d), d["issuer"].(string), false)
	check(t, e != nil)
	_, e = parseMetadata(encode(d), d["issuer"].(string), true)
	noErr(t, e)
}

func TestCallback(t *testing.T) {
	manual := NewCallbackParams(new("s"), new("c"), nil)
	value, err := manual.codeFor(secret.New("s"))
	noErr(t, err)
	equal(t, value, "c")
	_, err = NewCallbackParams(nil, nil, new("bad")).codeFor(secret.New("s"))
	equal(t, err, ErrStateMismatch)
	value, err = ParseCallback("state=s&code=+a%2B%xx+%").codeFor(secret.New("s"))
	noErr(t, err)
	equal(t, value, " a+%xx %")
	for _, tc := range []struct{ q, want string }{
		{"state=bad&state=x&error=bad", "the callback query is malformed"},
		{"state=s&code=x&code=y", "the callback query is malformed"},
		{"state=s&error=x&error=x", "the callback query is malformed"},
		{"error=x", "the callback's state is missing or does not match the pending login"},
		{"state=a&error=x", "the callback's state is missing or does not match the pending login"},
		{"state=s&error=x%0Ay&code=ok", `the provider answered the authorization request with the error "x?y"`},
		{"state=s", "the callback carries no authorization code"},
		{"state=s&code=", "the callback carries no authorization code"},
		{"state=s&code=" + strings.Repeat("x", 4097), "the callback carries no authorization code"},
	} {
		_, e := ParseCallback(tc.q).codeFor(secret.New("s"))
		equal(t, fmt.Sprint(e), tc.want)
	}
	code, e := ParseCallback("x=1&x=2&code=a%2Fb+c&state=s%3D1").codeFor(secret.New("s=1"))
	noErr(t, e)
	equal(t, code, "a/b c")
	q := "state=s&code=" + strings.Repeat("a", 4096) + "&x="
	q += strings.Repeat("a", 8192-len(q))
	code, e = ParseCallback(q).codeFor(secret.New("s"))
	noErr(t, e)
	equal(t, len(code), 4096)
	_, e = ParseCallback(q + "a").codeFor(secret.New("s"))
	equal(t, e, ErrMalformedCallback)
	for i, w := range []uint64{1, 1, 2, 4, 8, 16, 32, 60, 60} {
		equal(t, backoff(i), w)
	}
}

var local = ip("127.0.0.1")

func begin(
	t *testing.T,
	h *provider,
	addr netip.Addr,
	next string,
) (LoginStart, secret.Secret, url.Values) {
	t.Helper()
	v, e := h.client.BeginLogin(t.Context(), addr, next)
	noErr(t, e)
	u, e := url.Parse(v.AuthorizationURL())
	noErr(t, e)
	return v, h.client.cookies.Pending([]string{v.SetCookie()}), u.Query()
}

func TestCallbackLifecycle(t *testing.T) {
	h := newProvider(t, false, false)
	c := h.client
	ctx := t.Context()
	finish := func(ref secret.Secret, q string) error {
		_, e := c.FinishLogin(ctx, local, ref, ParseCallback(q))
		return e
	}
	equal(t, finish(secret.Secret{}, ""), ErrNoPending)
	equal(t, finish(randomToken(), ""), ErrUnknownPending)
	_, a, _ := begin(t, h, local, "/")
	_, b, params := begin(t, h, local, "/")
	equal(t, finish(a, "state="+params.Get("state")), ErrStateMismatch)
	equal(t, finish(a, ""), ErrUnknownPending)
	h.clock.Advance(599)
	_, err := h.finish(t, local, b, params)
	noErr(t, err)
	_, b, params = begin(t, h, local, "/")
	h.clock.Advance(600)
	_, err = h.finish(t, local, b, params)
	equal(t, err, ErrUnknownPending)
	for _, tc := range []struct {
		q   string
		err error
	}{{"", ErrStateMismatch}, {"state=wrong", ErrStateMismatch}, {"state=*&state=*", ErrMalformedCallback}, {"state=*", ErrNoCode}} {
		_, ref, p := begin(t, h, local, "/")
		equal(t, finish(ref, strings.ReplaceAll(tc.q, "*", p.Get("state"))), tc.err)
		equal(t, finish(ref, ""), ErrUnknownPending)
	}
	_, ref, p := begin(t, h, local, "/")
	e := finish(ref, "state="+p.Get("state")+"&error=denied")
	check(t, strings.Contains(fmt.Sprint(e), "denied"))
}

func TestLoginLimits(t *testing.T) {
	h := newProvider(t, false, false)
	c := h.client
	ctx := t.Context()
	_, first, _ := begin(t, h, local, "/")
	for i := range 2098 {
		_, e := c.BeginLogin(ctx, netip.AddrFrom4([4]byte{10, 0, byte(i >> 8), byte(i)}), "/")
		noErr(t, e)
	}
	equal(t, len(c.pending.entries), 2048)
	_, e := c.FinishLogin(ctx, local, first, CallbackParams{})
	equal(t, e, ErrUnknownPending)
	h.clock.Advance(600)
	_, mine, p := begin(t, h, local, "/mine")
	for range 4096 {
		_, e := c.BeginLogin(ctx, ip("1.2.3.4"), "/")
		noErr(t, e)
	}
	equal(t, len(c.pending.entries), 9)
	v, e := h.finish(t, local, mine, p)
	noErr(t, e)
	equal(t, v.Next, "/mine")
}

func TestPendingLoginEviction(t *testing.T) {
	h := newProvider(t, false, false)
	h.client.pending.capacity = 3
	var refs [4]secret.Secret
	var queries [4]url.Values
	for i := range refs {
		_, refs[i], queries[i] = begin(t, h, local, "/")
		check(t, len(h.client.pending.entries) <= 3)
	}
	for i, ref := range refs {
		_, err := h.finish(t, local, ref, queries[i])
		if i == 0 {
			equal(t, err, ErrUnknownPending)
		} else {
			noErr(t, err)
		}
	}
}

func TestLoginFailures(t *testing.T) {
	h := newProvider(t, false, false)
	ctx := t.Context()
	c := h.client
	for range 12 {
		_, e := c.FinishLogin(ctx, local, secret.Secret{}, CallbackParams{})
		equal(t, e, ErrNoPending)
		_, e = c.FinishLogin(ctx, local, randomToken(), CallbackParams{})
		equal(t, e, ErrUnknownPending)
		_, e = h.login(t, local)
		noErr(t, e)
	}
	for i := range 10 {
		_, ref, p := begin(t, h, local, "/")
		q := ""
		if i%2 == 0 {
			q = "state=" + p.Get("state") + "&error=denied"
		}
		_, e := c.FinishLogin(ctx, local, ref, ParseCallback(q))
		check(t, e != nil && e != ErrRateLimited)
	}
	_, e := c.FinishLogin(ctx, local, secret.Secret{}, CallbackParams{})
	equal(t, e, ErrRateLimited)
	_, e = h.login(t, ip("1.2.3.4"))
	noErr(t, e)
	h.clock.Advance(599)
	_, ref, p := begin(t, h, local, "/")
	_, e = c.FinishLogin(ctx, local, ref, CallbackParams{})
	equal(t, e, ErrRateLimited)
	h.clock.Advance(1)
	_, e = h.finish(t, local, ref, p)
	noErr(t, e)
}

func TestConcurrentLogin(t *testing.T) {
	h := newProvider(t, false, false)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			v, e := h.login(t, netip.AddrFrom4([4]byte{10, 0, 0, byte(i)}))
			if e != nil || v.Identity != alice {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	equal(t, h.discovery.Load(), int32(1))
	equal(t, h.keys.Load(), int32(1))
}
