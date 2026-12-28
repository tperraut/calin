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

func sameIssuer(configured, published string) bool {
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
	if !sameIssuer(issuer, d.Issuer) {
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
func (c *OIDCClient) ready(ctx context.Context) (*ready, error) {
	if r := c.held.Load(); r != nil {
		return r, nil
	}
	c.fetching.Lock()
	defer c.fetching.Unlock()
	if r := c.held.Load(); r != nil {
		return r, nil
	}
	now := c.clock.Now()
	if wait := elapsed(c.retryAt, now); c.failures > 0 && wait > 0 && wait <= 60 {
		return nil, fmt.Errorf(
			"the provider is not available: %s (next attempt in %d s)",
			c.lastError,
			wait,
		)
	}
	r, err := c.discover(ctx)
	if err != nil {
		c.failures++
		c.lastError = err.Error()
		c.retryAt = plus(c.clock.Now(), backoff(c.failures))
		return nil, fmt.Errorf("the provider is not available: %w", err)
	}
	c.failures = 0
	c.requested = now
	c.held.Store(r)
	return r, nil
}

func (c *OIDCClient) refresh(ctx context.Context, id string) *ready {
	r := c.held.Load()
	if r.has(id) {
		return r
	}
	c.fetching.Lock()
	defer c.fetching.Unlock()
	r = c.held.Load()
	now := c.clock.Now()
	if !r.has(id) && (now < c.requested || now-c.requested >= 60) {
		c.requested = now
		if fresh, err := c.discover(ctx); err == nil {
			r = fresh
			c.held.Store(r)
		}
	}
	return r
}
