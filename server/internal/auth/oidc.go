package auth

import (
	"context"
	"fmt"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"calin/internal/outbound"
	"calin/internal/secret"
)

const providerTimeout = 10 * time.Second

type OIDCClient struct {
	config             PublicConfig
	cookies            Cookies
	clock              Clock
	http               *outbound.Client
	held               atomic.Pointer[ready]
	mu                 sync.Mutex
	fetching           *metadataFetch
	failures           int
	retryAt, requested uint64
	lastError          string
	pending            pendingLogins
	limiter            *FailureLimiter
}

type LoginStart struct{ url, cookie secret.Secret }

func (s LoginStart) AuthorizationURL() string { return s.url.Reveal() }
func (s LoginStart) SetCookie() string        { return s.cookie.Reveal() }

type LoginSuccess struct {
	Identity Identity
	Next     string
}

func providerHTTPConfig(loopback bool) outbound.Config {
	return outbound.Config{LoopbackHTTP: loopback, MaxBytes: 1 << 20, Timeout: providerTimeout}
}

func NewOIDCClient(config PublicConfig, clock Clock, cookies Cookies) *OIDCClient {
	return &OIDCClient{
		config: config, cookies: cookies, clock: clock,
		http:    outbound.New(providerHTTPConfig(config.LoopbackHTTP)),
		pending: pendingLogins{capacity: 2048, perAddress: 8},
		limiter: NewFailureLimiter(clock),
	}
}

func (c *OIDCClient) IsReady() bool { return c.held.Load() != nil }
func (c *OIDCClient) WarmUp(ctx context.Context) error {
	_, err := c.ready(ctx)
	if err != nil {
		return LoginError{err}
	}
	return nil
}

func (c *OIDCClient) BeginLogin(ctx context.Context, addr netip.Addr, next string) (LoginStart, error) {
	r, err := c.ready(ctx)
	if err != nil {
		return LoginStart{}, LoginError{err}
	}
	b, err := randomBytes(4 * 32)
	if err != nil {
		return LoginStart{}, LoginError{err}
	}
	ref := encoded(b[:32])
	login := pendingLogin{
		state: encoded(b[32:64]), nonce: encoded(b[64:96]),
		verifier: encoded(b[96:]), next: NextPath(next),
	}
	challenge := hash(login.verifier)
	u := *r.authorization
	if u.RawQuery != "" {
		u.RawQuery += "&"
	}
	u.RawQuery += form(
		"response_type", "code",
		"client_id", c.config.ClientID,
		"redirect_uri", c.config.RedirectURI(),
		"scope", "openid email",
		"state", login.state.Reveal(),
		"nonce", login.nonce.Reveal(),
		"code_challenge", raw64.EncodeToString(challenge[:]),
		"code_challenge_method", "S256",
	)
	c.pending.insert(ref, addr, login, c.clock.Now())
	return LoginStart{secret.New(u.String()), secret.New(c.cookies.SetPending(ref))}, nil
}

func (c *OIDCClient) FinishLogin(
	ctx context.Context,
	addr netip.Addr,
	ref secret.Secret,
	params CallbackParams,
) (LoginSuccess, error) {
	attempt, err := c.limiter.Begin(addr)
	if err != nil {
		return LoginSuccess{}, err
	}
	if ref.Reveal() == "" {
		attempt.NotAnAttempt()
		return LoginSuccess{}, ErrNoPending
	}
	login := c.pending.take(ref, c.clock.Now())
	if login == nil {
		attempt.NotAnAttempt()
		return LoginSuccess{}, ErrUnknownPending
	}
	code, err := params.codeFor(login.state)
	if err != nil {
		return LoginSuccess{}, err
	}
	r := c.held.Load()
	text, err := c.exchange(ctx, r.token, code, login.verifier.Reveal())
	if err != nil {
		return LoginSuccess{}, LoginError{fmt.Errorf("the code was not exchanged for an ID token: %w", err)}
	}
	id, err := c.verify(ctx, text, r.issuer, login.nonce)
	if err != nil {
		return LoginSuccess{}, LoginError{fmt.Errorf("the ID token was refused: %w", err)}
	}
	if !c.config.AllowList.Allows(id) {
		return LoginSuccess{}, LoginError{fmt.Errorf("%s is not on the allow-list", logSafe(id.String()))}
	}
	attempt.Succeeded()
	return LoginSuccess{id, login.next}, nil
}

func (c *OIDCClient) verify(
	ctx context.Context,
	text, issuer string,
	nonce secret.Secret,
) (Identity, error) {
	token, err := parseToken(text)
	if err != nil {
		return Identity{}, err
	}
	r, err := c.metadataFor(ctx, token.id)
	if err != nil {
		return Identity{}, err
	}
	if err = token.verify(r.published); err != nil {
		return Identity{}, err
	}
	return validateClaims(token.payload, issuer, c.config.ClientID, nonce, c.clock.Now())
}
