package agents

import "calin/internal/proto"

type tokenMeter struct {
	reported TokenTotals
	threads  map[string]threadTokens
	turns    map[string]bool
}

type threadTokens struct {
	base, now TokenTotals
}

func newTokenMeter(reported TokenTotals) tokenMeter {
	if reported.CacheRead == nil {
		reported.CacheRead = new(uint64)
	}
	if reported.CacheWrite == nil {
		reported.CacheWrite = new(uint64)
	}
	return tokenMeter{reported: reported, threads: make(map[string]threadTokens), turns: make(map[string]bool)}
}

func tokenTotals(m obj) TokenTotals {
	return TokenTotals{Input: unsigned(m["inputTokens"]), Output: unsigned(m["outputTokens"]), CacheRead: uintPtr(m["cachedInputTokens"]), CacheWrite: uintPtr(m["cacheWriteInputTokens"])}
}

func (n TokenTotals) since(base TokenTotals) TokenTotals {
	cache := func(now, before *uint64) *uint64 {
		if now == nil || before == nil {
			return now
		}
		return new(*now - min(*now, *before))
	}
	return TokenTotals{
		Input: n.Input - min(n.Input, base.Input), Output: n.Output - min(n.Output, base.Output),
		CacheRead: cache(n.CacheRead, base.CacheRead), CacheWrite: cache(n.CacheWrite, base.CacheWrite),
	}
}

func (n *TokenTotals) add(other TokenTotals) {
	cache := func(a, b *uint64) *uint64 {
		if a == nil || b == nil {
			return nil
		}
		return new(*a + *b)
	}
	n.Input += other.Input
	n.Output += other.Output
	n.CacheRead = cache(n.CacheRead, other.CacheRead)
	n.CacheWrite = cache(n.CacheWrite, other.CacheWrite)
}

func (m *tokenMeter) reading(p obj) Event {
	thread, usage := p.str("threadId"), p.child("tokenUsage")
	meter, seen := m.threads[thread]
	meter.now = tokenTotals(usage.child("total"))
	if !seen {
		// A resumed thread first repeats the last turn of its previous process.
		if turn, ok := p["turnId"].(string); ok && !m.turns[turn] {
			meter.base = meter.now
		} else if last := usage.child("last"); last != nil {
			meter.base = meter.now.since(tokenTotals(last))
		}
	}
	m.threads[thread] = meter
	total := m.reported
	for _, t := range m.threads {
		total.add(t.now.since(t.base))
	}
	return Event{&proto.EventUsage{TokensIn: total.Input, TokensOut: total.Output, CacheRead: total.CacheRead, CacheWrite: total.CacheWrite}}
}
