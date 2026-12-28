package auth

import (
	"errors"
	"net/netip"
	"slices"
	"sync"

	"calin/internal/secret"
)

var ErrRateLimited error = LoginError{errors.New("too many failed sign-in attempts from this address")}

type FailureLimiter struct {
	mu      sync.Mutex
	clock   Clock
	entries map[netip.Addr][]uint64
}

type Attempt struct {
	once    sync.Once
	limiter *FailureLimiter
	key     netip.Addr
	at      uint64
}

func NewFailureLimiter(c Clock) *FailureLimiter {
	return &FailureLimiter{clock: c, entries: make(map[netip.Addr][]uint64)}
}

func (l *FailureLimiter) Begin(addr netip.Addr) (*Attempt, error) {
	key := addressKey(addr)
	now := l.clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	expired := func(stamp uint64) bool { return now >= plus(stamp, 600) }
	if stamps, ok := l.entries[key]; ok {
		l.entries[key] = slices.DeleteFunc(stamps, expired)
		if len(l.entries[key]) >= 10 {
			return nil, ErrRateLimited
		}
	} else if len(l.entries) >= 4096 {
		var stale netip.Addr
		var oldest uint64
		for k, stamps := range l.entries {
			stamps = slices.DeleteFunc(stamps, expired)
			if len(stamps) == 0 {
				delete(l.entries, k)
				continue
			}
			l.entries[k] = stamps
			last := stamps[len(stamps)-1]
			if !stale.IsValid() || last < oldest {
				oldest = last
				stale = k
			}
		}
		if len(l.entries) >= 4096 {
			delete(l.entries, stale)
		}
	}
	l.entries[key] = append(l.entries[key], now)
	return &Attempt{limiter: l, key: key, at: now}, nil
}

func (a *Attempt) Succeeded()    { a.once.Do(a.release) }
func (a *Attempt) NotAnAttempt() { a.once.Do(a.release) }
func (a *Attempt) release() {
	l := a.limiter
	l.mu.Lock()
	defer l.mu.Unlock()
	stamps := l.entries[a.key]
	for i := len(stamps) - 1; i >= 0; i-- {
		if stamps[i] == a.at {
			stamps = slices.Delete(stamps, i, i+1)
			break
		}
	}
	if len(stamps) == 0 {
		delete(l.entries, a.key)
	} else {
		l.entries[a.key] = stamps
	}
}

type pendingLogin struct {
	state, nonce, verifier secret.Secret
	next                   string
}

type pendingEntry struct {
	hash    [32]byte
	owner   netip.Addr
	created uint64
	login   pendingLogin
}

func (e pendingEntry) expired(now uint64) bool {
	return now < e.created || now-e.created >= pendingLifetime
}

type pendingLogins struct {
	mu                   sync.Mutex
	capacity, perAddress int
	entries              []pendingEntry
}

func (p *pendingLogins) insert(ref secret.Secret, addr netip.Addr, login pendingLogin, now uint64) {
	owner := addressKey(addr)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.entries = slices.DeleteFunc(p.entries, func(e pendingEntry) bool { return e.expired(now) })
	p.entries = makeRoom(
		p.entries,
		p.capacity,
		p.perAddress,
		func(e pendingEntry) bool { return e.owner == owner },
	)
	p.entries = append(p.entries, pendingEntry{hash(ref), owner, now, login})
}

func (p *pendingLogins) take(ref secret.Secret, now uint64) *pendingLogin {
	h := hash(ref)
	p.mu.Lock()
	defer p.mu.Unlock()
	i := -1
	for j, e := range p.entries {
		if sameHash(e.hash, h) {
			i = j
		}
	}
	if i < 0 {
		return nil
	}
	e := p.entries[i]
	p.entries = slices.Delete(p.entries, i, i+1)
	if e.expired(now) {
		return nil
	}
	return &e.login
}
