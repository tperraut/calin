package auth

import (
	"fmt"
	"net/netip"
	"testing"

	"calin/internal/secret"
)

func TestLimiter(t *testing.T) {
	c := NewManualClock(start)
	l := NewFailureLimiter(c)
	a := ip("1.2.3.4")
	begin := func(addr netip.Addr) *Attempt { t.Helper(); v, e := l.Begin(addr); noErr(t, e); return v }
	blocked := func() { t.Helper(); _, e := l.Begin(a); equal(t, e, ErrRateLimited) }
	for range 100 {
		begin(a).Succeeded()
		begin(a).NotAnAttempt()
	}
	equal(t, len(l.entries), 0)
	var inFlight []*Attempt
	for range 10 {
		inFlight = append(inFlight, begin(a))
	}
	blocked()
	for _, v := range inFlight {
		v.Succeeded()
	}
	for range 4 {
		begin(a)
	}
	c.Advance(300)
	for range 6 {
		begin(a)
	}
	blocked()
	begin(ip("1.2.3.5"))
	c.Set(start - 5000)
	blocked()
	c.Set(start + 599)
	blocked()
	c.Advance(1)
	for range 4 {
		begin(a)
	}
	blocked()
	c.Advance(300)
	for range 6 {
		begin(a)
	}
	blocked()
	for i := range 10 {
		begin(ip(fmt.Sprintf("2001:db8:1:2::%d", i)))
	}
	a = ip("2001:db8:1:2::abcd")
	blocked()
	begin(ip("2001:db8:1:3::abcd"))
}

func TestLimiterCap(t *testing.T) {
	c := NewManualClock(start)
	l := NewFailureLimiter(c)
	addr := func(i int) netip.Addr { return netip.AddrFrom4([4]byte{10, 0, byte(i >> 8), byte(i)}) }
	for i := range 4596 {
		_, e := l.Begin(addr(i))
		noErr(t, e)
		if i < 2 {
			c.Advance(1)
		}
	}
	equal(t, len(l.entries), 4096)
	check(t, l.entries[addr(0)] == nil && l.entries[addr(1)] == nil)
	c.Advance(600)
	_, e := l.Begin(ip("127.0.0.1"))
	noErr(t, e)
	equal(t, len(l.entries), 1)
}

func TestPending(t *testing.T) {
	p := pendingLogins{capacity: 3, perAddress: 2}
	a, b := ip("1.2.3.4"), ip("1.2.3.5")
	add := func(addr netip.Addr, now uint64) string {
		v := randomToken()
		p.insert(v, addr, pendingLogin{next: "/ok"}, now)
		return v.Reveal()
	}
	take := func(s string, now uint64, ok bool) {
		v := p.take(secret.New(s), now)
		equal(t, v != nil, ok)
		if ok {
			equal(t, v.next, "/ok")
		}
	}
	s := add(a, 1)
	take(s, 600, true)
	take(s, 600, false)
	take(add(a, 1), 601, false)
	take(add(a, 5), 4, false)
	x, y, z := add(a, 1), add(b, 1), add(b, 1)
	last := add(b, 1)
	take(y, 1, false)
	take(x, 1, true)
	take(z, 1, true)
	take(last, 1, true)
	first := add(a, 2)
	add(b, 2)
	add(a, 2)
	add(b, 2)
	take(first, 2, false)
	add(a, 602)
	equal(t, len(p.entries), 1)
	for i := range 1000 {
		add(netip.AddrFrom4([4]byte{10, 0, 0, byte(i)}), 602)
	}
	equal(t, len(p.entries), 3)
}

func TestPendingFloodByAddress(t *testing.T) {
	p := pendingLogins{capacity: 2048, perAddress: 8}
	victim := secret.New("victim")
	p.insert(victim, local, pendingLogin{state: victim}, start)
	flood := pendingLogin{state: secret.New("flood")}
	var last secret.Secret
	for i := range 3 * 2048 {
		last = secret.New(fmt.Sprint(i))
		p.insert(last, ip("192.0.2.1"), flood, start+1)
		p.insert(secret.New(fmt.Sprint("v6-", i)), ip(fmt.Sprintf("2001:db8:1:2::%x", i)), flood, start+1)
	}
	equal(t, len(p.entries), 17)
	equal(t, p.take(last, start+2).state.Reveal(), "flood")
	equal(t, p.take(victim, start+2).state.Reveal(), "victim")
}
