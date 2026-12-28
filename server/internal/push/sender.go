package push

import (
	"context"
	"errors"
	"maps"
	"net/netip"
	"strings"
	"sync"
	"time"
	"unicode"

	"calin/internal/outbound"
	"calin/internal/proto"
	whatwg "github.com/nationallibraryofnorway/whatwg-url/url"
)

const (
	MaxTitleChars   = 120
	MaxBodyChars    = 300
	TTLSeconds      = 86400
	SessionThrottle = time.Minute
	TestThrottle    = 10 * time.Second
)

type Config struct {
	Subject        string
	EndpointPolicy EndpointPolicy
	RequestTimeout time.Duration
	Concurrency    int
}

func NewConfig(subject string) Config {
	return Config{Subject: subject, RequestTimeout: 10 * time.Second, Concurrency: 4}
}

type SendStatus string

const (
	Disabled  SendStatus = "disabled"
	Throttled SendStatus = "throttled"
	Sent      SendStatus = "sent"
)

type SendReport struct {
	Status     SendStatus
	Deliveries []Delivery
}
type throttleKey struct {
	identity, session string
	test              bool
}
type Sender struct {
	keys           *VapidKeys
	store          *SubscriptionStore
	clock          Clock
	config         Config
	http, loopback *outbound.Client
	active         sync.RWMutex
	mu             sync.Mutex
	last           map[throttleKey]uint64
}

func validSubject(subject string) bool {
	scheme, rest, _ := strings.Cut(subject, ":")
	switch scheme {
	case "mailto":
		return strings.Contains(rest, "@") && strings.IndexFunc(rest, unicode.IsSpace) < 0
	case "https":
		u, err := whatwg.Parse(subject)
		return err == nil && u.Hostname() != ""
	}
	return false
}

func NewSender(keys *VapidKeys, store *SubscriptionStore, c Clock, cfg Config) (*Sender, error) {
	if !validSubject(cfg.Subject) {
		return nil, errors.New("the VAPID subject must be a mailto: or https: URI")
	}
	cfg.Concurrency = max(cfg.Concurrency, 1)
	s := &Sender{keys: keys, store: store, clock: c, config: cfg, http: pushHTTP(PublicHTTPSOnly, cfg.RequestTimeout), last: make(map[throttleKey]uint64)}
	if cfg.EndpointPolicy == AllowLoopbackHTTPForDevelopment {
		s.loopback = pushClient(cfg.RequestTimeout, true, netip.Addr.IsLoopback)
	}
	return s, nil
}

func allows(p proto.PushPreferences, k proto.PushKind) bool {
	switch k {
	case proto.PushKindWaiting:
		return p.Waiting
	case proto.PushKindReview:
		return p.Review
	case proto.PushKindFailed:
		return p.Failed
	case proto.PushKindMerged:
		return p.Merged
	case proto.PushKindTest:
		return true
	}
	return false
}

func (s *Sender) claim(who string, p proto.PushPayload) bool {
	key := throttleKey{identity: who, test: p.Kind == proto.PushKindTest}
	if !key.test && p.SessionID != nil {
		key.session = *p.SessionID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.NowMillis()
	maps.DeleteFunc(s.last, func(k throttleKey, last uint64) bool {
		window := SessionThrottle
		if k.test {
			window = TestThrottle
		}
		return now < last || now-last >= uint64(window.Milliseconds())
	})
	if _, exists := s.last[key]; exists {
		return false
	}
	s.last[key] = now
	return true
}

func (s *Sender) Close() {
	s.active.Lock()
	defer s.active.Unlock()
	s.http.CloseIdleConnections()
	if s.loopback != nil {
		s.loopback.CloseIdleConnections()
	}
}

func (s *Sender) Send(ctx context.Context, who string, kind proto.PushKind, p proto.PushPayload) (SendReport, error) {
	s.active.RLock()
	defer s.active.RUnlock()
	p.Kind = kind
	p.Title = cleanText(p.Title, MaxTitleChars)
	p.Body = cleanText(p.Body, MaxBodyChars)
	data, err := proto.Marshal(&p)
	if err != nil {
		return SendReport{}, err
	}
	if len(data) > maxPlaintext {
		return SendReport{}, PayloadTooLarge(len(data))
	}
	prefs, targets := s.store.targets(who)
	if !allows(prefs, kind) {
		return SendReport{Status: Disabled}, nil
	}
	if len(targets) > 0 && !s.claim(who, p) {
		return SendReport{Status: Throttled}, nil
	}
	out := make([]Delivery, len(targets))
	limit := make(chan struct{}, min(len(out), s.config.Concurrency))
	var wg sync.WaitGroup
	for n, t := range targets {
		limit <- struct{}{}
		wg.Go(func() {
			defer func() { <-limit }()
			out[n] = s.deliver(ctx, who, t, p, data)
		})
	}
	wg.Wait()
	return SendReport{Sent, out}, nil
}
