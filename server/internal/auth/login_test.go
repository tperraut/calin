package auth

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"calin/internal/outbound"
	"calin/internal/secret"
)

func TestLogin(t *testing.T) {
	for _, tc := range []struct{ confidential, rsa bool }{{false, false}, {true, false}, {false, true}} {
		h := newProvider(t, tc.confidential, tc.rsa)
		c := h.client
		check(t, !c.IsReady())
		if tc.confidential {
			noErr(t, c.WarmUp(t.Context()))
			check(t, c.IsReady())
		}
		v, ref, p := begin(t, h, local, "/sessions/42?tab=diff#top")
		check(t, strings.HasPrefix(v.SetCookie(), "__Secure-calin_login_go="))
		check(t, c.IsReady())
		for k, w := range map[string]string{
			"tenant": "a b", "response_type": "code", "client_id": clientID, "redirect_uri": "http://localhost:4680/auth/callback", "scope": "openid email", "code_challenge_method": "S256",
		} {
			equal(t, p.Get(k), w)
		}
		for _, k := range []string{"state", "nonce", "code_challenge"} {
			check(t, tokenShape(p.Get(k)))
		}
		q := ParseCallback("state=" + p.Get("state") + "&code=private-code")
		for _, x := range []any{c, v, ref, q} {
			safe(t, x, p.Get("state"), p.Get("nonce"), ref.Reveal(), "private-code", clientPassword)
		}
		result, e := h.finish(t, local, ref, p)
		noErr(t, e)
		equal(t, result.Identity, alice)
		equal(t, result.Next, "/sessions/42?tab=diff#top")
		_, e = c.FinishLogin(t.Context(), local, ref, q)
		equal(t, e, ErrUnknownPending)
		_, ref, p = begin(t, h, local, "//evil.example")
		result, e = h.finish(t, local, ref, p)
		noErr(t, e)
		equal(t, result.Next, "/")
		equal(t, h.discovery.Load(), int32(1))
		equal(t, h.keys.Load(), int32(1))
		equal(t, h.tokens.Load(), int32(2))
		if tc.confidential {
			c.config.clientSecret = secret.New("bad")
			_, e = h.login(t, local)
			equal(
				t,
				fmt.Sprint(e),
				`the code was not exchanged for an ID token: it answered HTTP 401 with the error "invalid_client"`,
			)
		}
	}
}

func TestSignedClaims(t *testing.T) {
	h := newProvider(t, false, false)
	for i, tc := range []struct {
		edits obj
		want  string
	}{
		{obj{"nonce": nil}, "its nonce is missing"},
		{obj{"nonce": "wrong"}, "its nonce is missing"},
		{obj{"aud": "other"}, "its audience"},
		{obj{"aud": []string{clientID, "other"}}, "its authorized party"},
		{obj{"aud": []string{"other", clientID}, "azp": clientID}, "alice@example.com"},
		{obj{"exp": start - 60}, "it has expired"},
		{obj{"iat": start + 61}, "it was issued in the future"},
		{obj{"iss": h.issuer + "/"}, "its issuer"},
		{obj{"email_verified": false}, "sub:user is not on the allow-list"},
		{obj{"email_verified": false, "sub": "listed"}, "sub:listed"},
		{obj{"email": nil, "sub": "listed"}, "sub:listed"},
		{obj{"email": "mallory@example.com", "sub": "listed"}, "mallory@example.com is not on the allow-list"},
		{obj{"email": "ALIce@EXAMPLE.Com"}, "alice@example.com"},
		{obj{"email": "invalid", "sub": "listed"}, "its verified email is not"},
		{obj{"sub": " bad", "email": nil}, "its subject is missing"},
	} {
		h.mode.Store(&behavior{edit: func(_ obj, o obj) {
			for k, v := range tc.edits {
				o[k] = v
			}
		}})
		result, e := h.login(t, netip.AddrFrom4([4]byte{10, 0, 0, byte(i)}))
		if tc.want == "alice@example.com" || tc.want == "sub:listed" {
			noErr(t, e)
			equal(t, result.Identity.String(), tc.want)
		} else {
			check(t, e != nil && strings.Contains(e.Error(), tc.want), e, tc.want)
		}
	}
}

func TestSignatureRefusals(t *testing.T) {
	h := newProvider(t, true, false)
	for _, tc := range []struct{ algo, sign, want string }{{"none", "none", "unsupported algorithm"},
		{"HS256", "client", "unsupported algorithm"},
		{"HS256", "public", "unsupported algorithm"},
		{"ES256", "other", "signature does not verify"},
		{"RS256", "", "signature does not verify"}} {
		h.mode.Store(&behavior{sign: tc.sign, edit: func(head, _ obj) { head["alg"] = tc.algo }})
		_, e := h.login(t, local)
		check(t, strings.Contains(fmt.Sprint(e), tc.want), e)
	}
	h.mode.Store(&behavior{tamper: func(s string) string {
		parts := strings.Split(s, ".")
		parts[1] = raw64.EncodeToString(encode(claims()))
		return strings.Join(parts, ".")
	}})
	_, e := h.login(t, local)
	equal(t, fmt.Sprint(e), "the ID token was refused: its signature does not verify")
	h.mode.Store(&behavior{tamper: func(string) string { return "bad" }})
	_, e = h.login(t, local)
	equal(t, fmt.Sprint(e), "the ID token was refused: it is not a well-formed signed token")
	h.mode.Store(&behavior{edit: func(head, _ obj) { head["kid"] = "ghost" }})
	h.clock.Advance(61)
	_, e = h.login(t, local)
	check(t, strings.Contains(fmt.Sprint(e), "does not publish"))
}

func TestRefresh(t *testing.T) {
	h := newProvider(t, false, false)
	_, e := h.login(t, local)
	noErr(t, e)
	rotated := behavior{
		edit:    func(head, _ obj) { head["kid"] = "key-2" },
		publish: func(k obj) obj { return modified(k, "kid", "key-2") },
	}
	h.mode.Store(&rotated)
	h.clock.Advance(59)
	_, e = h.login(t, local)
	check(t, strings.Contains(fmt.Sprint(e), "does not publish"))
	equal(t, h.keys.Load(), int32(1))
	h.clock.Advance(1)
	down := rotated
	down.endpoint = "keys"
	down.status = 500
	h.mode.Store(&down)
	_, e = h.login(t, local)
	check(t, strings.Contains(fmt.Sprint(e), "does not publish"))
	equal(t, h.keys.Load(), int32(2))
	h.mode.Store(&behavior{})
	_, e = h.login(t, local)
	noErr(t, e)
	h.mode.Store(&rotated)
	h.clock.Advance(59)
	_, e = h.login(t, local)
	check(t, e != nil)
	equal(t, h.keys.Load(), int32(2))
	h.clock.Advance(1)
	_, e = h.login(t, local)
	noErr(t, e)
	equal(t, h.keys.Load(), int32(3))
	_, e = h.login(t, local)
	noErr(t, e)
	equal(t, h.keys.Load(), int32(3))
	h = newProvider(t, false, false)
	badKeys := encode(obj{"keys": []obj{modified(h.jwk(), "use", "enc"), modified(h.jwk(), "kid", nil)}})
	h.mode.Store(&behavior{endpoint: "keys", status: 200, body: string(badKeys)})
	_, e = h.login(t, local)
	equal(t, fmt.Sprint(e), `the ID token was refused: it names the signing key "key-1", which the provider does not publish`)
}

func TestReplay(t *testing.T) {
	h := newProvider(t, false, false)
	ctx := t.Context()
	var saved string
	replayed := make(chan string, 1)
	h.mode.Store(&behavior{tamper: func(s string) string { replayed <- s; return s }})
	_, ref, p := begin(t, h, local, "/")
	h.codes.Store("once", p)
	_, e := h.client.FinishLogin(ctx, local, ref, ParseCallback("code=once&state="+p.Get("state")))
	noErr(t, e)
	saved = <-replayed
	_, ref, p = begin(t, h, local, "/")
	_, e = h.client.FinishLogin(ctx, local, ref, ParseCallback("code=once&state="+p.Get("state")))
	check(t, strings.Contains(fmt.Sprint(e), "invalid_grant"))
	h.mode.Store(&behavior{endpoint: "token", status: 200, body: string(encode(obj{"id_token": saved}))})
	_, ref, p = begin(t, h, local, "/")
	_, e = h.client.FinishLogin(ctx, local, ref, ParseCallback("code=once&state="+p.Get("state")))
	check(t, strings.Contains(fmt.Sprint(e), "nonce"))
}

func TestTokenEndpoint(t *testing.T) {
	h := newProvider(t, false, false)
	const missing = "its answer holds no ID token"
	for i, tc := range []struct {
		status     int
		body, want string
	}{{500, "boom", "it answered HTTP 500"},
		{400, `{"error":"invalid_grant","error_description":"secret detail"}`, `it answered HTTP 400 with the error "invalid_grant"`},
		{400, `{"error":"a\nb"}`, `it answered HTTP 400 with the error "a?b"`},
		{302, "", "it answered HTTP 302"},
		{200, "", missing},
		{200, "<html>", missing},
		{200, `{"access_token":"a"}`, missing},
		{200, `{"id_token":42}`, missing},
		{200, `["id_token"]`, missing}} {
		h.mode.Store(&behavior{endpoint: "token", status: tc.status, body: tc.body})
		_, e := h.login(t, netip.AddrFrom4([4]byte{10, 0, 0, byte(i)}))
		equal(t, fmt.Sprint(e), "the code was not exchanged for an ID token: "+tc.want)
	}
	for _, chunked := range []bool{false, true} {
		for n, want := range map[int]string{1048576: missing, 1048577: "the response is larger than 1048576 bytes"} {
			h.mode.Store(
				&behavior{endpoint: "token", status: 200, body: strings.Repeat("x", n), chunked: chunked},
			)
			_, e := h.login(t, local)
			equal(t, fmt.Sprint(e), "the code was not exchanged for an ID token: "+want)
		}
	}
	h.client.http = outbound.New(
		outbound.Config{LoopbackHTTP: true, Timeout: 150 * time.Millisecond, MaxBytes: 1048576},
	)
	h.mode.Store(&behavior{endpoint: "token", hang: true})
	_, e := h.login(t, local)
	equal(t, fmt.Sprint(e), "the code was not exchanged for an ID token: no answer within 150ms")
	h.mode.Store(&behavior{})
	_, e = h.login(t, local)
	noErr(t, e)
}

func TestProviderFailures(t *testing.T) {
	const discovery = ".well-known/openid-configuration"
	h := newProvider(t, false, false)
	ctx := t.Context()
	d := document(h.issuer)
	for _, tc := range []struct {
		path       string
		status     int
		body, want string
	}{
		{discovery, 500, "", "cannot fetch the discovery document: HTTP 500"},
		{discovery, 404, "", "cannot fetch the discovery document: HTTP 404"},
		{discovery, 302, "", "cannot fetch the discovery document: HTTP 302"},
		{discovery, 200, "<html>", "the discovery document cannot be read: not a JSON object"},
		{discovery, 200, "{}", "the discovery document cannot be read: missing field `issuer` at line 1 column 2"},
		{discovery, 200, strings.Repeat("x", 1048577), "cannot fetch the discovery document: the response is larger than 1048576 bytes"},
		{discovery, 200, string(encode(modified(d, "issuer", "other"))), "the discovery document is for another issuer than the one configured"},
		{discovery, 200, string(encode(modified(d, "token_endpoint", "http://example.org:1"))), "the discovery document's token_endpoint must be an https URL"},
		{discovery, 200, string(encode(modified(d, "jwks_uri", "http://10.0.0.1:8080/keys"))), "the discovery document's jwks_uri must be an https URL"},
		{discovery, 200, string(encode(modified(d, "authorization_endpoint", "javascript:alert(1)"))), "the discovery document's authorization_endpoint must be an https URL"},
		{discovery, 200, string(encode(modified(d, "code_challenge_methods_supported", []string{"plain"}))), "the provider does not support PKCE with S256"},
		{"keys", 302, "", "cannot fetch the key set: HTTP 302"},
		{"keys", 200, "bad", "the key set cannot be read: not a JSON object"},
	} {
		before := h.keys.Load()
		h.mode.Store(&behavior{endpoint: tc.path, status: tc.status, body: tc.body})
		e := h.client.WarmUp(ctx)
		equal(t, fmt.Sprint(e), "the provider is not available: "+tc.want)
		check(t, !h.client.IsReady())
		if tc.path == "keys" {
			before++
		}
		equal(t, h.keys.Load(), before)
		h.clock.Advance(120)
		_, e = h.client.BeginLogin(ctx, local, "/")
		equal(t, fmt.Sprint(e), "the provider is not available: "+tc.want)
		h.clock.Advance(120)
	}
	h.mode.Store(&behavior{})
	noErr(t, h.client.WarmUp(ctx))
	h.server.Close()
	_, e := h.login(t, local)
	check(t, strings.Contains(fmt.Sprint(e), "the code was not exchanged"))
	c := NewOIDCClient(h.client.config, h.clock, Cookies{})
	check(t, c.WarmUp(ctx) != nil && !c.IsReady())
	_, e = c.BeginLogin(ctx, local, "/")
	check(t, strings.HasPrefix(fmt.Sprint(e), "the provider is not available: cannot fetch the discovery document:"))
}

func TestBackoff(t *testing.T) {
	h := newProvider(t, false, false)
	ctx := t.Context()
	h.mode.Store(&behavior{endpoint: ".well-known/openid-configuration", status: 500})
	for i, w := range []uint64{1, 2, 4, 8, 16, 32, 60, 60} {
		check(t, h.client.WarmUp(ctx) != nil)
		_, e := h.client.BeginLogin(ctx, local, "")
		check(t, strings.Contains(fmt.Sprint(e), fmt.Sprintf("next attempt in %d s", w)))
		equal(t, h.discovery.Load(), int32(i+1))
		h.clock.Advance(w)
	}
	h.mode.Store(&behavior{})
	noErr(t, h.client.WarmUp(ctx))
	h = newProvider(t, false, false)
	h.mode.Store(&behavior{endpoint: ".well-known/openid-configuration", status: 500})
	check(t, h.client.WarmUp(ctx) != nil)
	h.mode.Store(&behavior{})
	h.clock.Set(start - 86400)
	noErr(t, h.client.WarmUp(ctx))
}

func TestLoginError(t *testing.T) {
	h := newProvider(t, false, false)
	_, err := h.client.FinishLogin(t.Context(), local, secret.Secret{}, CallbackParams{})
	var failure LoginError
	check(t, errors.As(err, &failure) && errors.Unwrap(err) != nil)
	equal(t, failure.PublicMessage(), "Sign-in failed. Please try again.")
	h.client.config.Issuer = "https://example.com/" + strings.Repeat("a", 2030)
	equal(t, fmt.Sprint(h.client.WarmUp(t.Context())), "the provider is not available: the discovery URL is too long")
	for _, err := range []error{ErrRateLimited, ErrNoPending, ErrUnknownPending, ErrMalformedCallback, ErrStateMismatch, ErrNoCode, errNonce, errMalformed} {
		equal(t, LoginError{err}.PublicMessage(), "Sign-in failed. Please try again.")
	}
}

func TestUnsignedToken(t *testing.T) {
	h := newProvider(t, false, false)
	for alg, want := range map[string]string{"none": `it is signed with the unsupported algorithm "none"`, "ES256": "its signature does not verify"} {
		h.mode.Store(&behavior{sign: "none", edit: func(head, _ obj) { head["alg"] = alg }})
		_, err := h.login(t, local)
		equal(t, fmt.Sprint(err), "the ID token was refused: "+want)
	}
}

func TestLoginFailureAccounting(t *testing.T) {
	h := newProvider(t, false, false)
	for range 25 {
		result, err := h.login(t, local)
		noErr(t, err)
		equal(t, result.Identity, alice)
	}
	h.mode.Store(&behavior{edit: func(_ obj, c obj) { c["aud"] = "another-client" }})
	for range 3 {
		_, err := h.login(t, local)
		check(t, errors.Is(err, errAudience), err)
	}
	h.mode.Store(&behavior{edit: func(_ obj, c obj) { c["email"] = "mallory@example.com" }})
	_, err := h.login(t, local)
	equal(t, fmt.Sprint(err), "mallory@example.com is not on the allow-list")
	h.mode.Store(&behavior{endpoint: "token", status: 500})
	_, err = h.login(t, local)
	equal(t, fmt.Sprint(err), "the code was not exchanged for an ID token: it answered HTTP 500")
	h.mode.Store(&behavior{})
	for _, tc := range []struct {
		query string
		want  error
	}{
		{"code=x&state=wrong", ErrStateMismatch}, {"code=x", ErrStateMismatch},
		{"code=x&code=y&state=STATE", ErrMalformedCallback}, {"state=STATE", ErrNoCode},
		{"error=access_denied&state=STATE", errors.New(`the provider answered the authorization request with the error "access_denied"`)},
	} {
		_, ref, p := begin(t, h, local, "/")
		params := ParseCallback(strings.ReplaceAll(tc.query, "STATE", p.Get("state")))
		_, err = h.client.FinishLogin(t.Context(), local, ref, params)
		equal(t, fmt.Sprint(err), tc.want.Error())
	}
	_, err = h.login(t, local)
	equal(t, err, ErrRateLimited)
}

func TestProviderRequestTimeout(t *testing.T) {
	equal(t, providerHTTPConfig(false).Timeout, 10*time.Second)
	equal(t, providerHTTPConfig(true).Timeout, 10*time.Second)
}

func TestPublishedIssuerSlash(t *testing.T) {
	for _, tc := range []struct{ configured, published string }{{"", "/"}, {"/", ""}, {"", "//"}} {
		h := newProvider(t, false, false)
		h.client.config.Issuer += tc.configured
		published := h.issuer + tc.published
		d := modified(document(h.issuer), "issuer", published)
		h.mode.Store(&behavior{endpoint: ".well-known/openid-configuration", status: 200, body: string(encode(d)), edit: func(_ obj, c obj) { c["iss"] = published }})
		if tc.published == "//" {
			err := h.client.WarmUp(t.Context())
			equal(t, fmt.Sprint(err), "the provider is not available: the discovery document is for another issuer than the one configured")
			continue
		}
		result, err := h.login(t, local)
		noErr(t, err)
		equal(t, result.Identity, alice)
	}
}

func TestLoginSecrets(t *testing.T) {
	h := newProvider(t, true, false)
	signed := make(chan string, 1)
	h.mode.Store(&behavior{edit: func(_ obj, c obj) { c["nonce"] = "other" }, tamper: func(s string) string { signed <- s; return s }})
	initial, ref, params := begin(t, h, local, "/")
	verifier := h.client.pending.entries[0].login.verifier.Reveal()
	code := "sensitive-code"
	h.codes.Store(code, params)
	callback := ParseCallback("state=" + params.Get("state") + "&code=" + code)
	_, err := h.client.FinishLogin(t.Context(), local, ref, callback)
	check(t, errors.Is(err, errNonce), err)
	token := <-signed
	outputs := []any{initial, ref, callback, h.client, err}
	for _, b := range []*behavior{
		{endpoint: "token", status: 400, body: `{"error":"invalid_grant"}`},
		{endpoint: "token", status: 200, body: string(encode(obj{"id_token": token + "x"}))},
		{sign: "client", edit: func(head, _ obj) { head["alg"] = "HS256" }},
		{edit: func(_ obj, c obj) { c["email"] = "mallory@example.com" }},
	} {
		h.mode.Store(b)
		_, err = h.login(t, local)
		var failure LoginError
		check(t, errors.As(err, &failure))
		equal(t, failure.PublicMessage(), "Sign-in failed. Please try again.")
		outputs = append(outputs, err)
	}
	equal(t, fmt.Sprint(err), "mallory@example.com is not on the allow-list")
	_, err = h.client.FinishLogin(t.Context(), local, ref, callback)
	equal(t, err, ErrUnknownPending)
	h.mode.Store(&behavior{})
	result, err := h.login(t, local)
	noErr(t, err)
	outputs = append(outputs, ErrUnknownPending, result)
	for _, v := range outputs {
		safe(t, v, clientPassword, ref.Reveal(), params.Get("state"), params.Get("nonce"), params.Get("code_challenge"), verifier, code, token, strings.Split(token, ".")[2])
	}
}
