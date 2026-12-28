package auth

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"calin/internal/outbound"
)

type metadata struct {
	issuer                     string
	authorization, token, keys *url.URL
}

func discoveryURL(issuer string) (*url.URL, error) {
	return strictURL(strings.TrimSuffix(issuer, "/") + "/.well-known/openid-configuration")
}

func SameIssuer(configured, published string) bool {
	return configured == published || configured+"/" == published || published+"/" == configured
}

func parseMetadata(data []byte, issuer string, dev bool) (metadata, error) {
	var d struct {
		Issuer        string      `json:"issuer"`
		Authorization string      `json:"authorization_endpoint"`
		Token         string      `json:"token_endpoint"`
		Keys          string      `json:"jwks_uri"`
		Methods       *stringList `json:"code_challenge_methods_supported"`
	}
	if err := parseObject(data, &d, "issuer", "authorization_endpoint", "token_endpoint", "jwks_uri"); err != nil {
		return metadata{}, fmt.Errorf("the discovery document cannot be read: %w", err)
	}
	if !SameIssuer(issuer, d.Issuer) {
		return metadata{}, errors.New(
			"the discovery document is for another issuer than the one configured",
		)
	}
	if d.Methods != nil && !slices.Contains(*d.Methods, "S256") {
		return metadata{}, errors.New("the provider does not support PKCE with S256")
	}
	m := metadata{issuer: d.Issuer}
	for _, endpoint := range []struct {
		name, value string
		dst         **url.URL
	}{
		{"authorization_endpoint", d.Authorization, &m.authorization},
		{"token_endpoint", d.Token, &m.token},
		{"jwks_uri", d.Keys, &m.keys},
	} {
		u, err := providerEndpoint(endpoint.value, dev)
		if err != nil {
			return metadata{}, fmt.Errorf("the discovery document's %s %w", endpoint.name, err)
		}
		*endpoint.dst = u
	}
	return m, nil
}

func providerEndpoint(value string, dev bool) (*url.URL, error) {
	u, err := strictURL(value)
	if err != nil {
		return nil, err
	}
	if err = outbound.CheckScheme(u, dev); err != nil {
		return nil, err
	}
	if strings.Contains(value, "#") {
		return nil, errors.New("must not have a fragment")
	}
	return u, nil
}

type ready struct {
	metadata
	published []verificationKey
}

func (r *ready) has(id string) bool {
	return slices.ContainsFunc(r.published, func(k verificationKey) bool { return k.id == id })
}

func (c *OIDCClient) discover(ctx context.Context) (*ready, error) {
	u, err := discoveryURL(c.config.Issuer)
	if err != nil {
		return nil, fmt.Errorf("the discovery URL %w", err)
	}
	data, err := c.fetch(ctx, u, "the discovery document")
	if err != nil {
		return nil, err
	}
	m, err := parseMetadata(data, c.config.Issuer, c.config.LoopbackHTTP)
	if err != nil {
		return nil, err
	}
	data, err = c.fetch(ctx, m.keys, "the key set")
	if err != nil {
		return nil, err
	}
	keys, err := parseKeys(data)
	if err != nil {
		return nil, err
	}
	return &ready{m, keys}, nil
}

func backoff(failures int) uint64 { return min(60, uint64(1)<<min(6, max(0, failures-1))) }

type metadataFetch struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	started uint64
	result  *ready
	err     error
}

func (c *OIDCClient) ready(ctx context.Context) (*ready, error) {
	return c.metadataFor(ctx, "")
}

func (c *OIDCClient) canReuse(r *ready, id string, now uint64) bool {
	if r == nil {
		return false
	}
	if id == "" || r.has(id) {
		return true
	}
	return c.fetching == nil && now >= c.requested && now-c.requested < 60
}

func (c *OIDCClient) metadataFor(ctx context.Context, id string) (*ready, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	now := c.clock.Now()
	r := c.held.Load()
	if c.canReuse(r, id, now) {
		c.mu.Unlock()
		return r, nil
	}
	if c.fetching == nil {
		if err := c.backoffError(now); err != nil {
			c.mu.Unlock()
			return nil, err
		}
		c.fetching = c.startFetch(ctx, now)
	}
	f := c.fetching
	f.waiters++
	c.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-f.done:
	}
	return c.finishFetch(ctx, f)
}

func (c *OIDCClient) backoffError(now uint64) error {
	wait := elapsed(c.retryAt, now)
	if c.failures == 0 || wait == 0 || wait > 60 {
		return nil
	}
	return fmt.Errorf("the provider is not available: %s (next attempt in %d s)", c.lastError, wait)
}

func (c *OIDCClient) startFetch(ctx context.Context, now uint64) *metadataFetch {
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*providerTimeout)
	f := &metadataFetch{started: now, done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(f.done)
		defer cancel()
		f.result, f.err = c.discover(work)
	}()
	return f
}

func (c *OIDCClient) finishFetch(ctx context.Context, f *metadataFetch) (*ready, error) {
	c.mu.Lock()
	f.waiters--
	if err := ctx.Err(); err != nil {
		last := f.waiters == 0 && c.fetching == f
		if last {
			c.fetching = nil
			f.cancel()
		}
		c.mu.Unlock()
		if last {
			<-f.done
		}
		return nil, err
	}
	defer c.mu.Unlock()
	if c.fetching == f {
		c.recordFetch(f)
	} else if err := c.backoffError(c.clock.Now()); err != nil {
		return nil, err
	}
	if r := c.held.Load(); r != nil {
		return r, nil
	}
	return nil, fmt.Errorf("the provider is not available: %w", f.err)
}

func (c *OIDCClient) recordFetch(f *metadataFetch) {
	c.fetching = nil
	c.requested = f.started
	if f.err == nil {
		c.failures = 0
		c.held.Store(f.result)
	} else if c.held.Load() == nil {
		c.failures++
		c.lastError = f.err.Error()
		c.retryAt = plus(c.clock.Now(), backoff(c.failures))
	}
}
