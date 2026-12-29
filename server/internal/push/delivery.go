package push

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"calin/internal/outbound"
	"calin/internal/proto"
	"calin/internal/text"
)

type Outcome string

const (
	Accepted Outcome = "accepted"
	Gone     Outcome = "gone"
	Failed   Outcome = "failed"
)

type Delivery struct {
	SubscriptionID, Service string
	Outcome                 Outcome
	Removed                 bool
	Failure                 *Failure
}
type FailureKind string

const (
	TooLarge     FailureKind = "payload_too_large"
	RateLimited  FailureKind = "rate_limited"
	ServiceError FailureKind = "service_error"
	Redirect     FailureKind = "redirect"
	Refused      FailureKind = "refused"
	Timeout      FailureKind = "timeout"
	Transport    FailureKind = "transport"
	BadEndpoint  FailureKind = "endpoint"
	Crypto       FailureKind = "crypto"
)

type Failure struct {
	Kind    FailureKind
	Status  int
	Excerpt string
}

func (f Failure) IsRetryable() bool {
	return f.Kind == RateLimited || f.Kind == ServiceError || f.Kind == Timeout || f.Kind == Transport
}

func (f Failure) Error() string {
	switch f.Kind {
	case TooLarge:
		return "the push service refused the payload as too large: " + f.Excerpt
	case RateLimited:
		return "the push service is rate limiting: " + f.Excerpt
	case ServiceError:
		return fmt.Sprintf("the push service failed with %d: %s", f.Status, f.Excerpt)
	case Redirect:
		return fmt.Sprintf("the push service redirected with %d; redirects are not followed", f.Status)
	case Refused:
		return fmt.Sprintf("the push service refused the message with %d: %s", f.Status, f.Excerpt)
	case Timeout, Transport, BadEndpoint, Crypto:
		return f.Excerpt
	}
	return ""
}

func statusFailure(status int, excerpt string) *Failure {
	k := Refused
	switch {
	case status == 413:
		k = TooLarge
	case status == 429:
		k = RateLimited
	case status >= 300 && status < 400:
		k = Redirect
		excerpt = ""
	case status >= 500 && status < 600:
		k = ServiceError
	}
	return &Failure{k, status, excerpt}
}

func (s *Sender) deliver(ctx context.Context, who string, t target, p proto.PushPayload, data []byte) Delivery {
	d := Delivery{SubscriptionID: t.id, Service: t.endpoint.Service()}
	status, failure := s.post(ctx, t, p, data)
	switch status {
	case 201, 202:
		d.Outcome = Accepted
		s.store.recordSuccess(who, t.id)
	case 404, 410:
		d.Outcome = Gone
		var err error
		d.Removed, err = s.store.remove(who, t.id, t.endpoint.url.Reveal())
		if err != nil {
			slog.Warn("could not remove a gone push subscription", "error", err)
		}
	default:
		d.Outcome = Failed
		d.Failure = failure
		slog.Warn("push not delivered", "subscription", t.id, "service", d.Service, "retryable", failure.IsRetryable(), "failure", failure.Kind, "status", status, "error", failure.Error())
	}
	return d
}

func (e Endpoint) request(ctx context.Context, body []byte) (*http.Request, error) {
	url := e.url.Reveal()
	path := strings.TrimPrefix(url, e.Audience())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err == nil && req.URL.RequestURI() == path {
		return req, nil
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodPost, e.Audience(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.URL.Opaque = path
	if strings.HasPrefix(path, "//") {
		req.URL.Opaque = strings.TrimPrefix(url, req.URL.Scheme+":")
	}
	return req, nil
}

func (s *Sender) post(ctx context.Context, t target, p proto.PushPayload, data []byte) (int, *Failure) {
	url := t.endpoint.url.Reveal()
	if _, err := ValidateEndpoint(url, s.config.EndpointPolicy); err != nil {
		return 0, &Failure{Kind: BadEndpoint, Excerpt: err.Error()}
	}
	body, err := encrypt(data, t.keys)
	if err != nil {
		return 0, &Failure{Kind: Crypto, Excerpt: err.Error()}
	}
	token, err := s.keys.authorization(t.endpoint.Audience(), s.config.Subject, s.clock.NowMillis()/1000)
	if err != nil {
		return 0, &Failure{Kind: Crypto, Excerpt: err.Error()}
	}
	req, err := t.endpoint.request(ctx, body)
	if err != nil {
		return 0, &Failure{Kind: Transport, Excerpt: "invalid push request"}
	}
	req.Header.Set("Authorization", token)
	req.Header.Set("User-Agent", "calin-push/0.0.1")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", strconv.Itoa(TTLSeconds))
	req.Header.Set("Urgency", "normal")
	if p.Kind == proto.PushKindWaiting {
		req.Header.Set("Urgency", "high")
	}
	if p.SessionID != nil {
		hash := sha256.Sum256([]byte(*p.SessionID))
		req.Header.Set("Topic", raw.EncodeToString(hash[:24]))
	}
	return s.sendRequest(t, req)
}

func (s *Sender) sendRequest(t target, req *http.Request) (int, *Failure) {
	client := s.http
	if req.URL.Scheme == "http" {
		client = s.loopback
	}
	r, err := client.DoPrefix(req)
	if err != nil {
		kind := Transport
		if _, ok := errors.AsType[outbound.Deadline](err); ok {
			kind = Timeout
		}
		return 0, &Failure{Kind: kind, Excerpt: safeExcerpt(t, req, []byte(err.Error()))}
	}
	switch r.Status {
	case 201, 202, 404, 410:
		return r.Status, nil
	}
	return r.Status, statusFailure(r.Status, safeExcerpt(t, req, r.Body))
}

func safeExcerpt(t target, req *http.Request, body []byte) string {
	url := t.endpoint.url.Reveal()
	token := req.Header.Get("Authorization")
	excerpt := strings.TrimSpace(text.Lossy(body))
	jwt, key, _ := strings.Cut(strings.TrimPrefix(token, "vapid t="), ", k=")
	for _, v := range []string{token, jwt, key, url, req.URL.RequestURI(), raw.EncodeToString([]byte(t.keys.auth.Reveal())), raw.EncodeToString(t.keys.public.Bytes())} {
		if len(v) > 1 {
			excerpt = strings.ReplaceAll(excerpt, v, "REDACTED")
		}
	}
	return text.LogSafe(excerpt, 200)
}
