package auth

import (
	"calin/internal/testkit/signin"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestCancelledLoginDoesNotBackOff(t *testing.T) {
	h := newProvider(t, false, false)
	for i := range 7 {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := h.client.BeginLogin(ctx, local, "/")
		check(t, errors.Is(err, context.Canceled), err)
		h.clock.Advance(1 << i)
	}
	equal(t, h.client.failures, 0)
	noErr(t, h.client.WarmUp(t.Context()))
	equal(t, h.Discoveries(), 1)
}

func TestDiscoveryCancellation(t *testing.T) {
	entered := make(chan struct{}, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		<-r.Context().Done()
	}))
	defer srv.Close()
	h := newProvider(t, false, false)
	h.client.config.Issuer = srv.URL
	owner, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := make(chan error, 1)
	go func() { first <- h.client.WarmUp(owner) }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("no discovery request")
	}
	waiter, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	next := make(chan error, 1)
	go func() { next <- h.client.WarmUp(waiter) }()
	select {
	case err := <-next:
		check(t, errors.Is(err, context.DeadlineExceeded), err)
	case <-time.After(time.Second):
		cancel()
		<-first
		<-next
		t.Fatal("waiter blocked on discovery after its deadline")
	}
	cancel()
	select {
	case err := <-first:
		check(t, errors.Is(err, context.Canceled), err)
	case <-time.After(time.Second):
		t.Fatal("cancelled owner still waiting")
	}
	equal(t, h.client.failures, 0)
	equal(t, len(entered), 0)
	h.client.config.Issuer = h.issuer
	noErr(t, h.client.WarmUp(t.Context()))
}

type waitingContext struct {
	context.Context
	waiting chan struct{}
}

func (c waitingContext) Done() <-chan struct{} {
	select {
	case c.waiting <- struct{}{}:
	default:
	}
	return c.Context.Done()
}

func TestDiscoverySurvivesFirstCaller(t *testing.T) {
	h := newProvider(t, false, false)
	started, release := make(chan struct{}, 2), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-r.Context().Done():
			return
		case <-release:
		}
		d := modified(signin.Document(h.issuer), "issuer", "http://"+r.Host)
		w.Write(encode(d))
	}))
	defer srv.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	c := h.client
	c.config.Issuer = srv.URL
	owner, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := make(chan error, 1)
	go func() { first <- c.WarmUp(owner) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("no discovery request")
	}
	waiter := waitingContext{t.Context(), make(chan struct{}, 1)}
	second := make(chan error, 1)
	go func() { second <- c.WarmUp(waiter) }()
	select {
	case <-waiter.waiting:
	case <-time.After(time.Second):
		t.Fatal("second caller not waiting")
	}
	cancel()
	select {
	case err := <-first:
		check(t, errors.Is(err, context.Canceled), err)
	case <-time.After(time.Second):
		t.Fatal("first caller still waiting")
	}
	unblock()
	noErr(t, <-second)
	equal(t, len(started), 0)
	equal(t, h.KeyReads(), 1)
	equal(t, c.failures, 0)
}

func TestConcurrentDiscoveryFailure(t *testing.T) {
	h := newProvider(t, false, false)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		w.WriteHeader(500)
	}))
	defer srv.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	h.client.config.Issuer = srv.URL
	results := make(chan error, 2)
	for range 2 {
		waiter := waitingContext{t.Context(), make(chan struct{}, 1)}
		go func() { results <- h.client.WarmUp(waiter) }()
		select {
		case <-waiter.waiting:
		case <-time.After(2 * time.Second):
			t.Fatal("no caller waiting")
		}
	}
	unblock()
	const reason = "the provider is not available: cannot fetch the discovery document: HTTP 500"
	got := map[string]int{}
	for range 2 {
		got[(<-results).Error()]++
	}
	equal(t, got[reason], 1)
	equal(t, got[reason+" (next attempt in 1 s)"], 1)
	equal(t, h.client.failures, 1)
}
