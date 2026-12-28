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
		modified(e, "use", "sig"),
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
}

func TestAlgorithmNames(t *testing.T) {
	for _, alg := range []string{"RS256", "ES256"} {
		check(t, supported(alg))
	}
	for _, alg := range []string{"none", "None", "NONE", "", "HS256", "HS384", "HS512", "rs256", "RS384", "RS512", "PS256", "ES384", "ES256K", "EdDSA", "RS256 "} {
		check(t, !supported(alg), alg)
	}
}

func TestUnusableKeys(t *testing.T) {
	r := obj{"kty": "RSA", "kid": "r1", "e": "AQAB", "n": raw64.EncodeToString(append([]byte{128}, make([]byte, 255)...))}
	e := obj{"kty": "EC", "kid": "e1", "x": randomText(32), "y": randomText(32), "crv": "P-256"}
	invalid := []any{"key", obj{"kty": "oct", "kid": "s1", "k": "c2VjcmV0"}, obj{"kty": "OKP", "crv": "Ed25519", "kid": "o1", "x": randomText(32)}}
	for field, values := range map[string][]any{
		"kid": {nil, "", strings.Repeat("k", 257), strings.Repeat("k", 300), 1},
		"use": {"enc"}, "alg": {"PS256", "RSA-OAEP", "HS256", "none"},
		"key_ops": {[]string{"sign", "encrypt"}, []any{"verify", nil}},
		"n":       {nil, "+++", randomText(128), randomText(2048)}, "e": {nil, "AA"}, "kty": {nil, "OKP", "oct", "rsa"},
	} {
		for _, v := range values {
			invalid = append(invalid, modified(r, field, v))
		}
	}
	for field, values := range map[string][]any{"crv": {nil, "P-384"}, "x": {randomText(31)}, "y": {nil, randomText(33)}, "alg": {"RS256", "ECDH-ES"}, "kty": {nil}} {
		for _, v := range values {
			invalid = append(invalid, modified(e, field, v))
		}
	}
	for _, key := range invalid {
		keys, err := parseKeys(encode(obj{"keys": []any{key}}))
		noErr(t, err)
		equal(t, len(keys), 0)
	}
}

func TestTokenSizeLimit(t *testing.T) {
	head := raw64.EncodeToString([]byte(`{"alg":"ES256","kid":"k1"}`))
	signature := strings.Repeat("\x01", 63)
	sig := raw64.EncodeToString([]byte(signature))
	for _, size := range []int{65536, 65537} {
		token := head + "." + strings.Repeat("A", size-len(head)-len(sig)-2) + "." + sig
		equal(t, len(token), size)
		got, err := parseToken(token)
		if size == 65536 {
			noErr(t, err)
			equal(t, got.id, "k1")
			equal(t, string(got.signature), signature)
		} else {
			equal(t, err, errMalformed)
		}
	}
}

func TestUnsupportedAlgorithmsAndKeyIDs(t *testing.T) {
	token := func(h obj, sig string) string {
		return raw64.EncodeToString(encode(h)) + "." + raw64.EncodeToString(encode(claims())) + "." + sig
	}
	for _, alg := range []string{"none", "None", "HS256", "HS512", "rs256", "RS512", "PS256", "ES384", "EdDSA", "x\ny", ""} {
		_, err := parseToken(token(obj{"alg": alg, "kid": "k1"}, ""))
		equal(t, fmt.Sprint(err), `it is signed with the unsupported algorithm "`+logSafe(alg)+`"`)
	}
	for _, n := range []int{-1, 0, 256, 257, 300} {
		h := obj{"alg": "RS256"}
		if n >= 0 {
			h["kid"] = strings.Repeat("x", n)
		}
		got, err := parseToken(token(h, randomText(256)))
		if n == 256 {
			noErr(t, err)
			equal(t, got.id, strings.Repeat("x", 256))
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

func TestAudience(t *testing.T) {
	for _, tc := range []struct {
		aud  any
		azp  string
		want error
	}{
		{"calin", "", nil}, {"calin", "calin", nil}, {[]string{"calin"}, "", nil},
		{[]string{"other-api", "calin"}, "calin", nil}, {[]string{"calin", "other-api"}, "calin", nil},
		{"other", "", errAudience}, {"Calin", "", errAudience}, {"calin2", "", errAudience}, {[]string{}, "", errAudience},
		{[]string{"other", "another"}, "calin", errAudience},
		{[]string{"calin", "other-api"}, "", errParty}, {[]string{"calin", "other-api"}, "other-api", errParty},
		{"calin", "other", errParty}, {[]string{"calin"}, "other", errParty},
	} {
		c := modified(claims(), "aud", tc.aud)
		if tc.azp != "" {
			c["azp"] = tc.azp
		}
		_, err := validate(encode(c))
		equal(t, err, tc.want)
	}
}

func TestVerificationKeyBoundaries(t *testing.T) {
	zero := raw64.EncodeToString(make([]byte, 32))
	keys, err := parseKeys(encode(obj{"keys": []obj{{"kty": "EC", "kid": "a", "crv": "P-256", "x": zero, "y": zero}}}))
	noErr(t, err)
	equal(t, len(keys), 1)
	equal(t, (unverified{alg: "ES256", id: "a", signed: "data", signature: make([]byte, 64)}).verify(keys), errSignature)
	for bits, want := range map[int]int{2040: 0, 2041: 1, 2048: 1, 8192: 1, 8193: 0} {
		n := make([]byte, (bits+7)/8)
		n[0] = 1 << ((bits - 1) % 8)
		n[len(n)-1] = 1
		keys, err = parseKeys(encode(obj{"keys": []obj{{"kty": "RSA", "kid": "b", "n": raw64.EncodeToString(n), "e": "AQAB"}}}))
		noErr(t, err)
		equal(t, len(keys), want)
	}
}
