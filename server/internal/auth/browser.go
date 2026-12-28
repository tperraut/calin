package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"slices"
	"strings"
	"sync"

	"calin/internal/proto"
	"calin/internal/secret"
)

const (
	BrowserCookie       = "calin_browser"
	PairingCodeLifetime = 600
	BrowserKeyHeader    = proto.BrowserKeyHeader
)

var (
	ErrNotPaired       = errors.New("this browser is not paired")
	ErrAlreadyPaired   = errors.New("a browser is already paired: pairing another needs a code")
	ErrCodeRequired    = errors.New("this browser may only pair with a code")
	ErrWrongCode       = errors.New("the pairing code is wrong or expired")
	ErrTooManyBrowsers = errors.New("too many browsers are paired")
	ErrUnknownBrowser  = errors.New("no paired browser has this id")
	ErrLastBrowser     = errors.New("the only paired browser cannot be revoked")
	ErrNotSaved        = errors.New("the paired browsers could not be saved")
	ErrLocked          = errors.New(
		"the file of paired browsers could not be read: nothing pairs until it is fixed or deleted",
	)
)

type BrowserSecret struct {
	cookie secret.Secret
	Key    secret.Secret
}

func (b BrowserSecret) digest() string {
	sum := sha256.Sum256([]byte(b.cookie.Reveal() + "." + b.Key.Reveal()))
	return raw64.EncodeToString(sum[:])
}

func (c Cookies) Browser(headers []string, key string) *BrowserSecret {
	if !tokenShape(key) {
		return nil
	}
	token := c.single(headers, BrowserCookie)
	if token.Reveal() == "" {
		return nil
	}
	return &BrowserSecret{token, secret.New(key)}
}

func (c Cookies) SetBrowser(b *BrowserSecret, secure bool) string {
	s := BrowserCookie + c.Suffix + "=" + b.cookie.Reveal() + "; Path=/api; Max-Age=34560000; HttpOnly; SameSite=Strict"
	if secure {
		s += "; Secure"
	}
	return s
}

func (c Cookies) ClearBrowser() string {
	return BrowserCookie + c.Suffix + "=; Path=/api; Max-Age=0; HttpOnly; SameSite=Strict"
}

type IssuedCode struct {
	Code      secret.Secret
	ExpiresAt uint64
}

type openCode struct {
	digest  [32]byte
	expires uint64
	holder  Holder
}

type PairedBrowsers struct {
	mu              sync.Mutex
	clock           Clock
	path            string
	browsers        []browserRecord
	codes           []openCode
	failures        int
	locked, unsaved bool
}

func NewPairedBrowsers(clock Clock) *PairedBrowsers { return &PairedBrowsers{clock: clock} }
func (p *PairedBrowsers) NonePaired() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.browsers) == 0 && !p.locked
}

func (p *PairedBrowsers) Holder(b *BrowserSecret) *Holder {
	if b == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen(b, p.clock.Now())
}

func (p *PairedBrowsers) seen(b *BrowserSecret, now uint64) *Holder {
	h := b.digest()
	for i, r := range p.browsers {
		if subtle.ConstantTimeCompare([]byte(h), []byte(r.Hash)) == 1 {
			if r.LastSeen == nil || now >= plus(*r.LastSeen, 60) || now < *r.LastSeen {
				p.browsers[i].LastSeen = &now
				p.unsaved = true
			}
			return new(browserHolder(r.ID))
		}
	}
	return nil
}

func (p *PairedBrowsers) StillPaired(h Holder) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.ContainsFunc(
		p.browsers,
		func(r browserRecord) bool { return h.Equal(browserHolder(r.ID)) },
	)
}

func (p *PairedBrowsers) Pair(code *string, agent string) (*BrowserSecret, error) {
	return p.pair(code, agent, true)
}

func (p *PairedBrowsers) PairWithCode(code *string, agent string) (*BrowserSecret, error) {
	return p.pair(code, agent, false)
}

func (p *PairedBrowsers) pair(code *string, agent string, mayBeFirst bool) (*BrowserSecret, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.locked {
		return nil, ErrLocked
	}
	with, err := p.pairingMethod(code, mayBeFirst)
	if err != nil {
		return nil, err
	}
	if len(p.browsers) >= 16 {
		return nil, ErrTooManyBrowsers
	}
	bytes, err := randomBytes(32 + 32 + 16)
	if err != nil {
		return nil, err
	}
	b := &BrowserSecret{encoded(bytes[:32]), encoded(bytes[32:64])}
	now := p.clock.Now()
	r := browserRecord{ID: raw64.EncodeToString(bytes[64:]), Hash: b.digest(), PairedAt: now, PairedWith: &with, LastSeen: &now}
	if ua := cleanText(strings.TrimSpace(agent)); ua != "" {
		r.UserAgent = &ua
	}
	next := append(p.browsers, r)
	if err := p.save(next); err != nil {
		return nil, err
	}
	p.browsers = next
	p.unsaved = false
	return b, nil
}

func (p *PairedBrowsers) pairingMethod(code *string, mayBeFirst bool) (proto.PairedWith, error) {
	if mayBeFirst && len(p.browsers) == 0 {
		return proto.PairedWithFirst, nil
	}
	if code == nil {
		if mayBeFirst {
			return "", ErrAlreadyPaired
		}
		return "", ErrCodeRequired
	}
	if !p.useCode(*code, p.clock.Now()) {
		return "", ErrWrongCode
	}
	return proto.PairedWithCode, nil
}

func (p *PairedBrowsers) NewCode(b *BrowserSecret) (IssuedCode, error) {
	if b == nil {
		return IssuedCode{}, ErrNotPaired
	}
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	buf, err := randomBytes(8)
	if err != nil {
		return IssuedCode{}, err
	}
	for i, v := range buf {
		buf[i] = alphabet[v%32]
	}
	now := p.clock.Now()
	code := IssuedCode{secret.New(string(buf[:])), now + PairingCodeLifetime}
	p.mu.Lock()
	defer p.mu.Unlock()
	h := p.seen(b, now)
	if h == nil {
		return IssuedCode{}, ErrNotPaired
	}
	p.codes = slices.DeleteFunc(
		p.codes,
		func(c openCode) bool { return c.expires <= now || c.holder.Equal(*h) },
	)
	if len(p.codes) >= 4 {
		p.codes = slices.Delete(p.codes, 0, 1)
	}
	p.codes = append(p.codes, openCode{hash(code.Code), code.ExpiresAt, *h})
	return code, nil
}

func (p *PairedBrowsers) useCode(typed string, now uint64) bool {
	normalized := strings.Map(func(c rune) rune {
		switch {
		case c == ' ' || c == '-':
			return -1
		case c >= 'a' && c <= 'z':
			return c - 32
		}
		return c
	}, typed)
	p.codes = slices.DeleteFunc(p.codes, func(c openCode) bool { return c.expires <= now })
	if len(normalized) == 8 {
		h := sha256.Sum256([]byte(normalized))
		i := slices.IndexFunc(p.codes, func(c openCode) bool { return sameHash(c.digest, h) })
		if i >= 0 {
			p.codes = slices.Delete(p.codes, i, i+1)
			p.failures = 0
			return true
		}
	}
	p.failures++
	if p.failures >= 5 {
		p.codes = nil
		p.failures = 0
	}
	return false
}

func (p *PairedBrowsers) Revoke(id string, asking *Holder) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := slices.IndexFunc(p.browsers, func(r browserRecord) bool { return id == r.ID })
	if i < 0 {
		return false, ErrUnknownBrowser
	}
	if len(p.browsers) == 1 {
		return false, ErrLastBrowser
	}
	p.browsers = slices.Delete(p.browsers, i, i+1)
	h := browserHolder(id)
	p.codes = slices.DeleteFunc(p.codes, func(c openCode) bool { return c.holder.Equal(h) })
	p.unsaved = true
	if err := p.flush(); err != nil {
		return false, err
	}
	return asking != nil && asking.Equal(h), nil
}
