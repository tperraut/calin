package auth

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"calin/internal/secret"
)

type behavior struct {
	edit          func(obj, obj)
	tamper        func(string) string
	publish       func(obj) obj
	endpoint      string
	status        int
	body          string
	chunked, hang bool
	sign          string
}

type provider struct {
	server                  *httptest.Server
	clock                   *ManualClock
	client                  *OIDCClient
	issuer                  string
	confidential            bool
	rsa                     *rsa.PrivateKey
	ec                      *ecdsa.PrivateKey
	discovery, keys, tokens atomic.Int32
	mode                    atomic.Pointer[behavior]
	codes                   sync.Map
}

const clientID = "my id:1"
const clientPassword = "p@ss/w~rd+"

func newProvider(t *testing.T, confidential, rsaKey bool) *provider {
	t.Helper()
	h := &provider{clock: NewManualClock(start), confidential: confidential}
	h.mode.Store(&behavior{})
	var e error
	if rsaKey {
		h.rsa, e = rsa.GenerateKey(rand.Reader, 2048)
	} else {
		h.ec, e = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	}
	noErr(t, e)
	h.server = httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(h.server.Close)
	h.issuer = h.server.URL + "/realm"
	v := env{
		EnvPublicURL:    "http://localhost:4680",
		EnvIssuer:       h.issuer,
		EnvClientID:     clientID,
		EnvAllowedUsers: "alice@example.com,sub:listed",
	}
	if confidential {
		v[EnvClientSecret] = clientPassword
	}
	m, e := v.read(true)
	noErr(t, e)
	h.client = NewOIDCClient(*m.Public, h.clock, Cookies{Suffix: "_go"})
	return h
}

func (h *provider) jwk() obj {
	if h.rsa != nil {
		return obj{"kty": "RSA", "kid": "key-1", "n": raw64.EncodeToString(h.rsa.N.Bytes()), "e": "AQAB"}
	}
	pub, e := h.ec.PublicKey.Bytes()
	if e != nil {
		panic(e)
	}
	return obj{
		"kty": "EC",
		"kid": "key-1",
		"crv": "P-256",
		"x":   raw64.EncodeToString(pub[1:33]),
		"y":   raw64.EncodeToString(pub[33:]),
	}
}

func (h *provider) serve(w http.ResponseWriter, r *http.Request) {
	b := h.mode.Load()
	path := strings.TrimPrefix(r.URL.Path, "/realm/")
	if r.Header.Get("Accept") != "application/json" || r.Header.Get("User-Agent") != "calin-auth/0.0.1" ||
		r.Header.Get("Cookie") != "" {
		w.WriteHeader(401)
		return
	}
	if path != "token" &&
		(r.Method != "GET" || r.Header.Get("Authorization") != "" || r.ContentLength != 0 || r.Header.Get("Content-Type") != "") {
		w.WriteHeader(401)
		return
	}
	switch path {
	case ".well-known/openid-configuration":
		h.discovery.Add(1)
	case "keys":
		h.keys.Add(1)
	case "token":
		h.tokens.Add(1)
	default:
		w.WriteHeader(404)
		return
	}
	if path == b.endpoint {
		if b.hang {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
			return
		}
		if b.status == 302 {
			w.Header().Set("Location", h.server.URL+"/realm/keys")
		}
		if !b.chunked {
			w.Header().Set("Content-Length", fmt.Sprint(len(b.body)))
		}
		w.WriteHeader(b.status)
		if b.chunked {
			w.(http.Flusher).Flush()
		}
		fmt.Fprint(w, b.body)
		return
	}
	switch path {
	case ".well-known/openid-configuration":
		w.Write(encode(document(h.issuer)))
	case "keys":
		k := h.jwk()
		if b.publish != nil {
			k = b.publish(k)
		}
		w.Write(encode(obj{"keys": []obj{k}}))
	case "token":
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" ||
			r.ParseForm() != nil {
			w.WriteHeader(400)
			return
		}
		f := r.PostForm
		user, pw, basic := r.BasicAuth()
		if h.confidential &&
			(!basic || user != "my+id%3A1" || pw != "p%40ss%2Fw%7Erd%2B" || f.Has("client_id")) ||
			!h.confidential && (basic || f.Get("client_id") != clientID) {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"invalid_client"}`)
			return
		}
		p, ok := h.codes.LoadAndDelete(f.Get("code"))
		if !ok {
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":"invalid_grant"}`)
			return
		}
		q := p.(url.Values)
		verifier := f.Get("code_verifier")
		sum := sha256.Sum256([]byte(verifier))
		if f.Get("grant_type") != "authorization_code" || f.Get("redirect_uri") != q.Get("redirect_uri") ||
			!tokenShape(verifier) ||
			q.Get("code_challenge") != raw64.EncodeToString(sum[:]) ||
			f.Has("client_secret") {
			w.WriteHeader(403)
			return
		}
		w.Write(encode(obj{"id_token": h.sign(b, q.Get("nonce"))}))
	}
}

func (h *provider) sign(b *behavior, nonce string) string {
	head := obj{"alg": "ES256", "kid": "key-1"}
	if h.rsa != nil {
		head["alg"] = "RS256"
	}
	c := claims()
	c["iss"] = h.issuer
	c["nonce"] = nonce
	c["exp"] = h.clock.Now() + 300
	c["iat"] = h.clock.Now()
	c["aud"] = clientID
	if b.edit != nil {
		b.edit(head, c)
	}
	signed := raw64.EncodeToString(encode(head)) + "." + raw64.EncodeToString(encode(c))
	sum := sha256.Sum256([]byte(signed))
	var sig []byte
	var e error
	switch b.sign {
	case "none":
	case "client", "public":
		key := []byte(clientPassword)
		if b.sign == "public" {
			key, e = h.ec.PublicKey.Bytes()
		}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(signed))
		sig = mac.Sum(nil)
	default:
		if h.rsa != nil {
			sig, e = rsa.SignPKCS1v15(rand.Reader, h.rsa, crypto.SHA256, sum[:])
		} else {
			key := h.ec
			if b.sign == "other" {
				key, e = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
				if e != nil {
					panic(e)
				}
			}
			r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
			e = err
			sig = make([]byte, 64)
			r.FillBytes(sig[:32])
			s.FillBytes(sig[32:])
		}
	}
	if e != nil {
		panic(e)
	}
	result := signed + "." + raw64.EncodeToString(sig)
	if b.tamper != nil {
		return b.tamper(result)
	}
	return result
}

func (h *provider) finish(
	t *testing.T,
	addr netip.Addr,
	ref secret.Secret,
	p url.Values,
) (LoginSuccess, error) {
	t.Helper()
	code := "a/b+c d&e=f" + randomText(16)
	h.codes.Store(code, p)
	q := ParseCallback("state=" + p.Get("state") + "&code=" + url.QueryEscape(code))
	return h.client.FinishLogin(t.Context(), addr, ref, q)
}

func (h *provider) login(t *testing.T, addr netip.Addr) (LoginSuccess, error) {
	t.Helper()
	_, ref, p := begin(t, h, addr, "/sessions/42?tab=diff#top")
	return h.finish(t, addr, ref, p)
}
