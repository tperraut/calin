// Package signin is an OpenID Connect provider for tests and for trying public mode on loopback.
// It signs in whoever asks, so it is never part of the calin binary.
package signin

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
)

const Discovery = ".well-known/openid-configuration"

type Object = map[string]any

type Config struct {
	Issuer, ClientID string
	// User and Password are what a confidential client sends, form-encoded (RFC 6749, section
	// 2.3.1). Both are empty for a public client.
	User, Password string
	// Claims are those of the user, to which each token adds its own.
	Claims Object
	Now    func() uint64
	RSA    bool
}

// Behavior is how the provider strays from an honest one.
type Behavior struct {
	Edit    func(head, claims Object)
	Tamper  func(token string) string
	Publish func(key Object) Object
	// Sign is empty, or none, client, public or other: with what a token is signed instead.
	Sign string
	// Endpoint gives Status and Body as its answer, or none at all with Hang.
	Endpoint      string
	Status        int
	Body          string
	Chunked, Hang bool
}

type Provider struct {
	config                  Config
	rsa                     *rsa.PrivateKey
	ec                      *ecdsa.PrivateKey
	discovery, keys, tokens atomic.Int32
	behavior                atomic.Pointer[Behavior]
	codes                   sync.Map
}

func New(c Config) (*Provider, error) {
	p := &Provider{config: c}
	p.Behave(Behavior{})
	var err error
	if c.RSA {
		p.rsa, err = rsa.GenerateKey(rand.Reader, 2048)
	} else {
		p.ec, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	}
	return p, err
}

func (p *Provider) Behave(b Behavior) { p.behavior.Store(&b) }

func (p *Provider) Discoveries() int { return int(p.discovery.Load()) }
func (p *Provider) KeyReads() int    { return int(p.keys.Load()) }
func (p *Provider) Exchanges() int   { return int(p.tokens.Load()) }

// Grant makes code worth one token, for the authorization request with these parameters.
func (p *Provider) Grant(code string, request url.Values) { p.codes.Store(code, request) }

func Document(issuer string) Object {
	return Object{
		"issuer":                           issuer,
		"authorization_endpoint":           issuer + "/authorize?tenant=a+b",
		"token_endpoint":                   issuer + "/token",
		"jwks_uri":                         issuer + "/keys",
		"code_challenge_methods_supported": []string{"S256"},
	}
}

func (p *Provider) Key() Object {
	if p.rsa != nil {
		return Object{"kty": "RSA", "kid": "key-1", "n": base64URL(p.rsa.N.Bytes()), "e": "AQAB"}
	}
	point := must(p.ec.PublicKey.Bytes())
	return Object{"kty": "EC", "kid": "key-1", "crv": "P-256", "x": base64URL(point[1:33]), "y": base64URL(point[33:])}
}

func (p *Provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b := p.behavior.Load()
	issuer := must(url.Parse(p.config.Issuer))
	endpoint := strings.TrimPrefix(r.URL.Path, issuer.Path+"/")
	if endpoint == "authorize" {
		p.authorize(w, r)
		return
	}
	if !fromCalin(r) || endpoint != "token" && !plainRead(r) {
		w.WriteHeader(401)
		return
	}
	switch endpoint {
	case Discovery:
		p.discovery.Add(1)
	case "keys":
		p.keys.Add(1)
	case "token":
		p.tokens.Add(1)
	default:
		w.WriteHeader(404)
		return
	}
	if endpoint == b.Endpoint {
		p.misbehave(w, r, b)
		return
	}
	switch endpoint {
	case Discovery:
		answer(w, 200, Document(p.config.Issuer))
	case "keys":
		key := p.Key()
		if b.Publish != nil {
			key = b.Publish(key)
		}
		answer(w, 200, Object{"keys": []Object{key}})
	case "token":
		p.exchange(w, r, b)
	}
}

func fromCalin(r *http.Request) bool {
	return r.Header.Get("Accept") == "application/json" && r.Header.Get("User-Agent") == "calin-auth/0.0.1" &&
		r.Header.Get("Cookie") == ""
}

func plainRead(r *http.Request) bool {
	return r.Method == "GET" && r.Header.Get("Authorization") == "" && r.ContentLength == 0 && r.Header.Get("Content-Type") == ""
}

func (p *Provider) misbehave(w http.ResponseWriter, r *http.Request, b *Behavior) {
	if b.Hang {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
		return
	}
	if b.Status == 302 {
		w.Header().Set("Location", p.config.Issuer+"/keys")
	}
	if !b.Chunked {
		w.Header().Set("Content-Length", fmt.Sprint(len(b.Body)))
	}
	w.WriteHeader(b.Status)
	if b.Chunked {
		w.(http.Flusher).Flush()
	}
	_, _ = io.WriteString(w, b.Body)
}

// authorize is the page where a user signs in: here they always have, and go back with a code.
func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || r.Method != "GET" || redirect.Path != "/auth/callback" || q.Get("client_id") != p.config.ClientID ||
		q.Get("response_type") != "code" || q.Get("scope") != "openid email" || q.Get("code_challenge_method") != "S256" ||
		len(q.Get("code_challenge")) != 43 || q.Get("state") == "" || q.Get("nonce") == "" {
		http.Error(w, "not a request Calin makes", 400)
		return
	}
	code := rand.Text()
	p.Grant(code, q)
	redirect.RawQuery = url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
	w.Header().Set("Location", redirect.String())
	w.WriteHeader(302)
}

func (p *Provider) exchange(w http.ResponseWriter, r *http.Request, b *Behavior) {
	if r.Method != "POST" || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.ParseForm() != nil {
		w.WriteHeader(400)
		return
	}
	form := r.PostForm
	user, password, basic := r.BasicAuth()
	known := !basic && form.Get("client_id") == p.config.ClientID
	if p.config.Password != "" {
		known = basic && user == p.config.User && password == p.config.Password && !form.Has("client_id")
	}
	if !known {
		answer(w, 401, Object{"error": "invalid_client"})
		return
	}
	granted, ok := p.codes.LoadAndDelete(form.Get("code"))
	if !ok {
		answer(w, 400, Object{"error": "invalid_grant"})
		return
	}
	request := granted.(url.Values)
	verifier := form.Get("code_verifier")
	challenge := sha256.Sum256([]byte(verifier))
	if form.Get("grant_type") != "authorization_code" || form.Get("redirect_uri") != request.Get("redirect_uri") ||
		len(verifier) != 43 || request.Get("code_challenge") != base64URL(challenge[:]) || form.Has("client_secret") {
		w.WriteHeader(403)
		return
	}
	answer(w, 200, Object{"id_token": p.token(b, request.Get("nonce"))})
}

func (p *Provider) token(b *Behavior, nonce string) string {
	head := Object{"alg": "ES256", "kid": "key-1"}
	if p.rsa != nil {
		head["alg"] = "RS256"
	}
	now := p.config.Now()
	claims := maps.Clone(p.config.Claims)
	maps.Copy(claims, Object{"iss": p.config.Issuer, "aud": p.config.ClientID, "nonce": nonce, "iat": now, "exp": now + 300})
	if b.Edit != nil {
		b.Edit(head, claims)
	}
	signed := base64URL(encode(head)) + "." + base64URL(encode(claims))
	token := signed + "." + base64URL(p.signature(b.Sign, signed))
	if b.Tamper != nil {
		return b.Tamper(token)
	}
	return token
}

func (p *Provider) signature(with, signed string) []byte {
	sum := sha256.Sum256([]byte(signed))
	key := p.ec
	switch with {
	case "none":
		return nil
	case "client":
		return hmacOf([]byte(must(url.QueryUnescape(p.config.Password))), signed)
	case "public":
		return hmacOf(must(p.ec.PublicKey.Bytes()), signed)
	case "other":
		key = must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	}
	if p.rsa != nil {
		return must(rsa.SignPKCS1v15(rand.Reader, p.rsa, crypto.SHA256, sum[:]))
	}
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		panic(err)
	}
	out := make([]byte, 64)
	r.FillBytes(out[:32])
	s.FillBytes(out[32:])
	return out
}

func hmacOf(key []byte, signed string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(signed))
	return mac.Sum(nil)
}

func answer(w http.ResponseWriter, status int, body Object) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(encode(body))
}

func base64URL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func encode(v any) []byte { return must(json.Marshal(v)) }

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}
