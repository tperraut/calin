package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"math"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"calin/internal/secret"
)

type Clock interface{ Now() uint64 }
type SystemClock struct{}

func (SystemClock) Now() uint64 { return uint64(max(0, time.Now().Unix())) }

type ManualClock struct{ now atomic.Uint64 }

func NewManualClock(start uint64) *ManualClock {
	c := new(ManualClock)
	c.Set(start)
	return c
}

func (c *ManualClock) Set(v uint64)         { c.now.Store(v) }
func (c *ManualClock) Advance(delta uint64) { c.now.Add(delta) }
func (c *ManualClock) Now() uint64          { return c.now.Load() }
func plus(a, b uint64) uint64               { return a + min(math.MaxUint64-a, b) }
func elapsed(now, then uint64) uint64       { return max(now, then) - then }

var raw64 = base64.RawURLEncoding.Strict()

func decode64(s string) ([]byte, error) {
	if strings.ContainsAny(s, "\r\n") {
		return nil, errors.New("invalid base64url")
	}
	return raw64.DecodeString(s)
}

var ErrRandom = errors.New("the operating system's random source failed")

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return nil, ErrRandom
	}
	return b, nil
}

func encoded(b []byte) secret.Secret { return secret.New(raw64.EncodeToString(b)) }

func newCredential(prefix string) (secret.Secret, string, error) {
	b, err := randomBytes(32 + 16)
	if err != nil {
		return secret.Secret{}, "", err
	}
	return secret.New(prefix + raw64.EncodeToString(b[:32])), raw64.EncodeToString(b[32:]), nil
}

func hash(s secret.Secret) [32]byte { return sha256.Sum256([]byte(s.Reveal())) }
func sameHash(a, b [32]byte) bool   { return subtle.ConstantTimeCompare(a[:], b[:]) == 1 }
func tokenChar(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}

func tokenShape(s string) bool {
	if len(s) != 43 {
		return false
	}
	for _, c := range s {
		if !tokenChar(c) {
			return false
		}
	}
	return true
}

func logSafe(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() == 120 {
			return b.String() + "..."
		}
		if r < 32 || r > 126 {
			r = '?'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func NextPath(raw string) string {
	if len(raw) > 2048 || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "/"
	}
	for _, c := range raw {
		if c < 33 || c > 126 || c == '\\' {
			return "/"
		}
	}
	if !resolvesLocally(raw) {
		return "/"
	}
	return raw
}

func resolvesLocally(raw string) bool {
	base := url.URL{Scheme: "https", Host: "calin.invalid"}
	joined, err := base.Parse(raw)
	var escape url.EscapeError
	if errors.As(err, &escape) {
		joined, err = base.Parse(strings.ReplaceAll(raw, "%", "%25"))
	}
	return err == nil && joined.Scheme == base.Scheme && joined.Host == base.Host && strings.HasPrefix(joined.String(), base.String())
}
