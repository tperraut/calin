package auth

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"strings"
	"testing"

	"calin/internal/secret"
)

type obj = map[string]any

func encode(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}

func modified(o obj, k string, v any) obj {
	out := maps.Clone(o)
	if v == nil {
		delete(out, k)
	} else {
		out[k] = v
	}
	return out
}

func TestKeySet(t *testing.T) {
	for _, s := range []string{"", "no", "[]", "null", "{}", `{"keys":null}`, `{"keys":{}}`, `{"keys":"a"}`} {
		_, e := parseKeys([]byte(s))
		check(t, e != nil, s)
	}
	r := obj{
		"kty": "RSA",
		"kid": "r1",
		"e":   "AQAB",
		"n":   raw64.EncodeToString(append([]byte{128}, make([]byte, 255)...)),
	}
	e := obj{"kty": "EC", "kid": "e1", "x": randomText(32), "y": randomText(32), "crv": "P-256"}
	set := func(items ...any) []verificationKey {
		keys, err := parseKeys(encode(obj{"keys": items}))
		noErr(t, err)
		return keys
	}
	good := []any{
		r,
		e,
		modified(r, "alg", "RS256"),
		modified(r, "use", "sig"),
		modified(r, "key_ops", []string{"verify"}),
		modified(e, "alg", "ES256"),
		modified(e, "kid", strings.Repeat("x", 256)),
		modified(e, "x5c", []string{"ignored"}),
	}
	keys := set(good...)
	equal(t, len(keys), len(good))
	equal(t, keys[0].alg, "RS256")
	equal(t, keys[1].alg, "ES256")
	repeated := `{"keys":[{"kid":23,"use":"enc","use":"sig",` + string(encode(r)[1:]) + `]}`
	keys, err := parseKeys([]byte(repeated))
	noErr(t, err)
	equal(t, len(keys), 1)
	equal(t, keys[0].id, "r1")
	for field, values := range map[string][]any{
		"kid":     {nil, "", strings.Repeat("k", 257), 1},
		"use":     {"enc"},
		"alg":     {"PS256", "RSA-OAEP", "HS256", "none"},
		"key_ops": {[]string{"sign", "encrypt"}, []any{"verify", nil}},
		"n":       {nil, "+++", randomText(128), strings.Repeat("A", 1368)},
		"e":       {nil, "AA"},
		"kty":     {nil, "OKP", "oct", "rsa"},
	} {
		for _, v := range values {
			equal(t, len(set(modified(r, field, v))), 0)
		}
	}
	for field, values := range map[string][]any{"crv": {nil, "P-384"}, "x": {randomText(31)}, "y": {nil, randomText(33)}, "alg": {"RS256", "ECDH-ES"}} {
		for _, v := range values {
			equal(t, len(set(modified(e, field, v))), 0)
		}
	}
	keys = set(nil, "key", modified(r, "use", "enc"), e, r)
	equal(t, len(keys), 2)
	equal(t, keys[0].id, "e1")
	equal(t, keys[1].id, "r1")
	n := append([]byte{0, 0, 128}, make([]byte, 255)...)
	keys = set(modified(modified(r, "n", raw64.EncodeToString(n)), "e", "AAEAAQ"))
	equal(t, len(keys), 1)
	equal(t, keys[0].rsa.E, 65537)
	equal(t, keys[0].rsa.Size(), 256)
	many := make([]any, 70)
	for i := range many {
		many[i] = e
	}
	many[0] = nil
	equal(t, len(set(many...)), 63)
}

func TestCompact(t *testing.T) {
	b64 := func(s string) string { return raw64.EncodeToString([]byte(s)) }
	head := b64(`{"alg":"ES256","kid":"k1"}`)
	sig := randomText(63)
	s := head + ".AQ." + sig
	_, e := parseToken(b64(`{"alg":"RS256"}`) + "..")
	equal(t, e, errNoKeyID)
	_, e = parseToken(b64(`{"alg":"RS256","kid":"one","kid":"two"}`) + "..")
	equal(t, e, errMalformed)
	tok, err := parseToken(s)
	noErr(t, err)
	equal(t, tok.id, "k1")
	equal(t, tok.alg, "ES256")
	equal(t, tok.signed, head+".AQ")
	equal(t, len(tok.signature), 63)
	for _, bad := range []string{
		"",
		"..",
		"a.b", s + ".extra", head + ".AQ", head + "=.AQ." + sig, s + "==", head + ".!." + sig,
		" " + s, s + "\n",
		b64("not json") + "..",
		b64("[]") + "..",
		b64(`{"kid":"k"}`) + "..",
		b64(`{"alg":"ES256","alg":"ES256","kid":"k"}`) + "..",
		b64(`{"alg":"ES256","kid":"k","crit":[]}`) + "..",
	} {
		_, e := parseToken(bad)
		equal(t, e, errMalformed)
	}
	sized := head + "." + strings.Repeat("A", 65536-len(head)-len(sig)-2) + "." + sig
	_, err = parseToken(sized)
	noErr(t, err)
	_, err = parseToken(sized + "A")
	equal(t, err, errMalformed)
	for _, alg := range []string{"none", "HS256", "rs256", "ES384", "EdDSA", "x\ny", ""} {
		_, err = parseToken(raw64.EncodeToString(encode(obj{"alg": alg})) + "..")
		equal(t, fmt.Sprint(err), `it is signed with the unsupported algorithm "`+logSafe(alg)+`"`)
	}
	for _, n := range []int{0, 256, 257, 300} {
		_, err = parseToken(
			raw64.EncodeToString(encode(obj{"alg": "RS256", "kid": strings.Repeat("x", n)})) + "..",
		)
		if n == 256 {
			noErr(t, err)
		} else {
			equal(t, err, errNoKeyID)
		}
	}
}

func claims() obj {
	return obj{
		"iss":            "https://idp/",
		"aud":            "calin",
		"exp":            start + 300,
		"iat":            start,
		"nonce":          "nonce",
		"sub":            "user",
		"email":          "ALICE@example.com",
		"email_verified": true,
	}
}

func validate(data []byte) (Identity, error) {
	return validateClaims(data, "https://idp/", "calin", secret.New("nonce"), start)
}

func TestClaims(t *testing.T) {
	good := claims()
	_, err := validate([]byte(`{"nonce":"first",` + string(encode(good))[1:]))
	check(t, strings.Contains(fmt.Sprint(err), "duplicate field `nonce`"))
	id, e := validate(encode(good))
	noErr(t, e)
	equal(t, id, alice)
	for k, values := range map[string][]any{
		"iss":   {"https://idp", "https://IDP/", "other"},
		"aud":   {"other", "Calin", "calin2", []string{}, []string{"a", "b"}},
		"exp":   {start - 60, start - 100, 0},
		"iat":   {start + 61},
		"nbf":   {start + 61},
		"nonce": {nil, "", "Nonce", "nonce2"},
		"sub":   {""},
		"azp":   {"other"},
	} {
		for _, v := range values {
			_, err := validate(encode(modified(good, k, v)))
			equal(
				t,
				err,
				map[string]error{"iss": errIssuer, "aud": errAudience, "exp": errExpiredID, "iat": errFuture, "nbf": errNotYet, "nonce": errNonce, "sub": errSubject, "azp": errParty}[k],
			)
		}
	}
	for _, aud := range []any{"calin", []string{"calin"}, []string{"other", "calin"}, []string{"calin", "other"}} {
		o := modified(good, "aud", aud)
		_, e := validate(encode(o))
		if many, ok := aud.([]string); ok && len(many) > 1 {
			equal(t, e, errParty)
		} else {
			noErr(t, e)
		}
		_, e = validate(encode(modified(o, "azp", "calin")))
		noErr(t, e)
	}
	for k, values := range map[string][]any{"exp": {start - 59, start + 0.5}, "iat": {start + 60}, "nbf": {start + 60}} {
		for _, v := range values {
			_, e := validate(encode(modified(good, k, v)))
			noErr(t, e)
		}
	}
	for _, k := range []string{"iss", "sub", "aud", "iat", "exp"} {
		_, e := validate(encode(modified(good, k, nil)))
		check(t, strings.Contains(fmt.Sprint(e), "missing field `"+k+"`"))
	}
	for k, values := range map[string][]any{
		"exp":   {"1800000001", -1},
		"iat":   {"now", -5.5, []int{start}},
		"nbf":   {"0", -1},
		"sub":   {42},
		"aud":   {7, []any{"calin", 7}, []any{"calin", nil}},
		"iss":   {[]string{"x"}},
		"azp":   {1},
		"nonce": {1},
	} {
		for _, v := range values {
			_, e := validate(encode(modified(good, k, v)))
			check(t, strings.HasPrefix(fmt.Sprint(e), "its claims cannot be read:"), k, v, e)
		}
	}
	_, e = validate([]byte(`{"iss":"double",` + string(encode(good))[1:]))
	check(t, strings.Contains(fmt.Sprint(e), "duplicate field"))
	for _, v := range []any{nil, false, "true", "True", 1, []bool{true}} {
		id, e := validate(encode(modified(good, "email_verified", v)))
		noErr(t, e)
		equal(t, id.String(), "sub:user")
	}
	id, e = validate(encode(modified(good, "email", []string{"a"})))
	noErr(t, e)
	equal(t, id.String(), "sub:user")
}

func TestClaimOrder(t *testing.T) {
	o := obj{"iss": "bad", "sub": "", "aud": "other", "exp": 0, "iat": start + 100, "nbf": start + 100}
	for _, v := range []struct {
		k     string
		value any
		err   error
	}{{"iss", "https://idp/", errIssuer},
		{"aud", []string{"calin", "other"}, errAudience},
		{"azp", "calin", errParty},
		{"exp", start + 300, errExpiredID},
		{"iat", start, errFuture},
		{"nbf", start, errNotYet},
		{"nonce", "nonce", errNonce},
		{"sub", "user", errSubject}} {
		_, e := validate(encode(o))
		equal(t, e, v.err)
		o[v.k] = v.value
	}
	_, e := validate(encode(o))
	noErr(t, e)
	for _, tc := range []struct {
		k   string
		v   any
		bad string
		err error
	}{{"iss", "bad", "exp", errIssuer}, {"exp", 0, "iat", errExpiredID}, {"iat", start + 100, "nbf", errFuture}} {
		_, e := validate(encode(modified(modified(o, tc.k, tc.v), tc.bad, -1)))
		equal(t, e, tc.err)
	}
}
