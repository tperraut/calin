package server

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"

	"calin/internal/auth"
	"calin/internal/proto"
	"calin/internal/push"
)

const PushKeyFile = "push-vapid-key.json"
const PushSubscriptionsFile = "push-subscriptions.json"

func VAPIDSubject(origin string, contact *string) (string, error) {
	if contact == nil {
		if strings.HasPrefix(origin, "https://") {
			return origin, nil
		}
		return "mailto:calin@localhost.invalid", nil
	}
	address, ok := strings.CutPrefix(*contact, "mailto:")
	user, host, _ := strings.Cut(address, "@")
	if !ok || user == "" || host == "" || strings.ContainsFunc(address, unicode.IsSpace) || strings.ContainsFunc(address, unicode.IsControl) {
		return "", fmt.Errorf("%q is not a mailto: URI, for example mailto:admin@example.com", *contact)
	}
	return *contact, nil
}

type notifications struct {
	key     proto.PushKey
	store   *push.SubscriptionStore
	sender  *push.Sender
	policy  push.EndpointPolicy
	pending sync.WaitGroup
}

func openPush(c Config, origin string) (*notifications, error) {
	var contact *string
	if s, _ := c.Lookup("CALIN_PUSH_CONTACT"); s != "" {
		contact = &s
	}
	subject, err := VAPIDSubject(origin, contact)
	if err != nil {
		return nil, fmt.Errorf("CALIN_PUSH_CONTACT: %w", err)
	}
	keys, err := push.LoadOrGenerate(filepath.Join(c.Home, PushKeyFile))
	if err != nil {
		return nil, err
	}
	clock := push.SystemClock{}
	store, err := push.Open(filepath.Join(c.Home, PushSubscriptionsFile), clock)
	if err != nil {
		return nil, fmt.Errorf("cannot open the push subscription store: %w", err)
	}
	if report := store.LoadReport(); report.File == auth.Corrupt {
		slog.Warn("the push subscription store could not be read and starts empty: every device subscribes again", "report", report)
	}
	cfg := push.NewConfig(subject)
	if c.Dev {
		cfg.EndpointPolicy = push.AllowLoopbackHTTPForDevelopment
	}
	sender, err := push.NewSender(keys, store, clock, cfg)
	if err != nil {
		return nil, fmt.Errorf("cannot set up push notifications: %w", err)
	}
	return &notifications{key: keys.PushKey(), store: store, sender: sender, policy: cfg.EndpointPolicy}, nil
}

type viewers struct {
	mu     sync.Mutex
	counts map[[2]string]int
}

func (v *viewers) watch(identity, session string) func() {
	key := [2]string{identity, session}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.counts == nil {
		v.counts = make(map[[2]string]int)
	}
	v.counts[key]++
	return sync.OnceFunc(func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.counts[key]--
		if v.counts[key] == 0 {
			delete(v.counts, key)
		}
	})
}
func (v *viewers) viewing(identity, session string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.counts[[2]string{identity, session}] > 0
}

func (r *request) pushKey() response {
	if r.who == nil {
		return localMode()
	}
	return jsonResponse(200, &r.app.push.key)
}
func (r *request) subscriptions() response {
	if r.who == nil {
		return localMode()
	}
	list := r.app.push.store.List(r.who.Identity.String())
	slices.Reverse(list)
	refs := make([]*proto.PushSubscriptionInfo, len(list))
	for i := range list {
		refs[i] = &list[i]
	}
	return jsonList(refs)
}
func (r *request) subscribe() response {
	sub, bad := readJSON[proto.PushSubscriptionRequest](r.Request)
	if r.who == nil {
		return localMode()
	}
	if r.who.Device {
		return failure(403, "a device token cannot subscribe to notifications: subscribe from a browser")
	}
	if bad.code != 0 {
		return bad
	}
	p := r.app.push
	info, err := p.store.Subscribe(r.who.Identity.String(), sub, headerASCII(r.UserAgent()), p.policy)
	switch err {
	case nil:
		return jsonResponse(201, &info)
	case push.ErrP256dh, push.ErrAuth, push.ErrTooLong, push.ErrNotURL, push.ErrNotHTTPS, push.ErrCredentials, push.ErrPort, push.ErrFragment, push.ErrHost:
		return failure(400, err.Error())
	}
	return internalError("a push request failed", err)
}

func (r *request) unsubscribe() response {
	if r.who == nil {
		return localMode()
	}
	removed, err := r.app.push.store.Remove(r.who.Identity.String(), r.PathValue("id"))
	if err != nil {
		return internalError("a push request failed", err)
	}
	if !removed {
		return failure(404, "no such push subscription")
	}
	return response{code: 204}
}

func (r *request) preferences() response {
	if r.who == nil {
		return localMode()
	}
	p := r.app.push.store.Preferences(r.who.Identity.String())
	return jsonResponse(200, &p)
}

func (r *request) setPreferences() response {
	p, bad := readJSON[proto.PushPreferences](r.Request)
	if r.who == nil {
		return localMode()
	}
	if bad.code != 0 {
		return bad
	}
	if err := r.app.push.store.SetPreferences(r.who.Identity.String(), p); err != nil {
		return internalError("a push request failed", err)
	}
	return r.preferences()
}

func (r *request) testPush() response {
	if r.who == nil {
		return localMode()
	}
	p := r.app.push
	identity := r.who.Identity.String()
	ctx := context.WithoutCancel(r.Context())
	p.pending.Go(func() {
		payload := proto.PushPayload{Kind: proto.PushKindTest, Title: "Calin", Body: "Notifications work on this device.", Path: "/settings"}
		_, _ = p.sender.Send(ctx, identity, proto.PushKindTest, payload)
	})
	return response{code: 202}
}
