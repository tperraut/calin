package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"calin/internal/outbound"
)

func escape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(url.QueryEscape(s), "~", "%7E"), "%2A", "*")
}

func form(pairs ...string) string {
	var b strings.Builder
	for i := 0; i < len(pairs); i += 2 {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(pairs[i])
		b.WriteByte('=')
		b.WriteString(escape(pairs[i+1]))
	}
	return b.String()
}

func (c *OIDCClient) request(ctx context.Context, u *url.URL, body string) (outbound.Response, error) {
	method := http.MethodGet
	if body != "" {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), strings.NewReader(body))
	if err != nil {
		return outbound.Response{}, errors.New("invalid request URL")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "calin-auth/0.0.1")
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if c.config.HasClientSecret() {
			req.SetBasicAuth(escape(c.config.ClientID), escape(c.config.clientSecret.Reveal()))
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return outbound.Response{}, errors.New(logSafe(err.Error()))
	}
	return resp, nil
}

func (c *OIDCClient) fetch(ctx context.Context, u *url.URL, what string) ([]byte, error) {
	r, err := c.request(ctx, u, "")
	if err != nil {
		return nil, fmt.Errorf("cannot fetch %s: %w", what, err)
	}
	if r.Status != 200 {
		return nil, fmt.Errorf("cannot fetch %s: HTTP %d", what, r.Status)
	}
	return r.Body, nil
}

func (c *OIDCClient) exchange(ctx context.Context, u *url.URL, code, verifier string) (string, error) {
	body := form(
		"grant_type",
		"authorization_code",
		"code",
		code,
		"redirect_uri",
		c.config.RedirectURI(),
		"code_verifier",
		verifier,
	)
	if !c.config.HasClientSecret() {
		body += "&" + form("client_id", c.config.ClientID)
	}
	resp, err := c.request(ctx, u, body)
	if err != nil {
		return "", err
	}
	if resp.Status != 200 {
		var answer struct {
			Error string `json:"error"`
		}
		reason := ""
		if parseObject(resp.Body, &answer, "error") == nil {
			reason = fmt.Sprintf(" with the error \"%s\"", logSafe(answer.Error))
		}
		return "", fmt.Errorf("it answered HTTP %d%s", resp.Status, reason)
	}
	var answer struct {
		IDToken string `json:"id_token"`
	}
	if parseObject(resp.Body, &answer, "id_token") != nil {
		return "", errors.New("its answer holds no ID token")
	}
	return answer.IDToken, nil
}
