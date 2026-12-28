package server

import (
	"context"
	"slices"
	"sync"
	"time"

	"calin/internal/auth"
)

type revocations struct {
	mu      sync.Mutex
	changed chan struct{}
}

func (v *revocations) signal() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.changed != nil {
		close(v.changed)
		v.changed = nil
	}
}

func (v *revocations) subscribe() <-chan struct{} {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.changed == nil {
		v.changed = make(chan struct{})
	}
	return v.changed
}

func (a *App) holds(who *auth.Authenticated, paired *auth.Holder) bool {
	if who == nil {
		return paired != nil && a.browsers.StillPaired(*paired)
	}
	if who.Device {
		return slices.ContainsFunc(a.store.ListDeviceTokens(who.Identity), func(t auth.DeviceTokenInfo) bool { return t.ID == who.ID })
	}
	return slices.ContainsFunc(a.store.ListSessions(who.Identity), func(s auth.SessionInfo) bool { return s.ID == who.ID })
}

// The socket owns parent and cancels it when it closes.
func (r *request) credentialContext(parent context.Context) context.Context {
	a, who, paired := r.app, r.who, r.pairedBy
	ctx, cancel := context.WithCancel(parent)
	changed := a.revoked.subscribe()
	if a.closing.Err() != nil || !a.holds(who, paired) {
		cancel()
		return ctx
	}
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case <-a.closing.Done():
				return
			case <-changed:
			case <-time.After(time.Minute):
			}
			changed = a.revoked.subscribe()
			if !a.holds(who, paired) {
				return
			}
		}
	}()
	return ctx
}
