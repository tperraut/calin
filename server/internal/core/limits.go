package core

import (
	"calin/internal/proto"
	"maps"
	"math"
	"slices"
	"sync"
)

type Forced int

const (
	Started Forced = iota
	Running
	TooSoon
)

type LimitBoard struct {
	mu      sync.Mutex
	runners map[string]*runnerLimits
	logged  map[AgentRef]proto.RunnerLimits
}
type runnerLimits struct {
	report             *proto.RunnerLimits
	asked, forcedEnded *int64
	asking, forced     bool
}

func (b *LimitBoard) runner(name string) *runnerLimits {
	if b.runners == nil {
		b.runners = make(map[string]*runnerLimits)
	}
	if b.runners[name] == nil {
		b.runners[name] = &runnerLimits{}
	}
	return b.runners[name]
}
func copyWindows(w []proto.LimitWindow) []proto.LimitWindow {
	out := slices.Clone(w)
	for i, v := range out {
		if v.ResetsAt != nil {
			out[i].ResetsAt = new(*v.ResetsAt)
		}
	}
	return out
}
func elapsed(now, at, limit int64) bool { return now >= at && uint64(now)-uint64(at) >= uint64(limit) }
func (b *LimitBoard) Report(runner, session, agent string, w []proto.LimitWindow, now int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	report := proto.RunnerLimits{Runner: runner, Windows: copyWindows(w), ReportedAt: now}
	b.runner(runner).report = &report
	key := AgentRef{session, agent}
	if last, ok := b.logged[key]; ok && !elapsed(now, last.ReportedAt, 60000) && !moved(last.Windows, w) {
		return false
	}
	if b.logged == nil {
		b.logged = make(map[AgentRef]proto.RunnerLimits)
	}
	maps.DeleteFunc(b.logged, func(_ AgentRef, v proto.RunnerLimits) bool { return elapsed(now, v.ReportedAt, 3600000) })
	logged := report
	logged.Windows = copyWindows(w)
	b.logged[key] = logged
	return true
}
func moved(prev, current []proto.LimitWindow) bool {
	if len(prev) != len(current) {
		return true
	}
	for _, w := range current {
		i := slices.IndexFunc(prev, func(p proto.LimitWindow) bool { return p.Name == w.Name })
		if i < 0 || w.Refused != prev[i].Refused || math.Abs(w.Used-prev[i].Used) > .01 {
			return true
		}
	}
	return false
}
func (b *LimitBoard) BeginQuestion(name string, now int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.runner(name)
	if r.asking || r.asked != nil && !elapsed(now, *r.asked, 300000) || r.report != nil && !elapsed(now, r.report.ReportedAt, 300000) {
		return false
	}
	r.asked, r.asking, r.forced = &now, true, false
	return true
}
func (b *LimitBoard) BeginForcedQuestion(name string, now int64) Forced {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.runner(name)
	if r.asking {
		return Running
	}
	if r.forcedEnded != nil && !elapsed(now, *r.forcedEnded, 10000) {
		return TooSoon
	}
	r.asked, r.asking, r.forced = &now, true, true
	return Started
}
func (b *LimitBoard) IsAsking(name string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.runners[name]
	return r != nil && r.asking
}
func (b *LimitBoard) EndQuestion(name string, now int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.runner(name)
	if r.asking && r.forced {
		r.forcedEnded = &now
	}
	r.asking = false
}
func (b *LimitBoard) Answer(name string, w []proto.LimitWindow, asked, now int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.runner(name)
	if r.report != nil && r.report.ReportedAt > asked {
		return false
	}
	r.report = &proto.RunnerLimits{Runner: name, Windows: copyWindows(w), ReportedAt: now}
	return true
}
func (b *LimitBoard) Newest() []proto.RunnerLimits {
	b.mu.Lock()
	defer b.mu.Unlock()
	var all []proto.RunnerLimits
	for _, name := range slices.Sorted(maps.Keys(b.runners)) {
		if report := b.runners[name].report; report != nil {
			v := *report
			v.Windows = copyWindows(v.Windows)
			all = append(all, v)
		}
	}
	return all
}
func (b *LimitBoard) Refuse(runner string, window *string, resets *int64, now int64) []proto.LimitWindow {
	spent := proto.LimitWindow{Name: "plan", Used: 1, Refused: true}
	if window != nil {
		spent.Name = *window
	}
	if resets != nil && *resets > now {
		spent.ResetsAt = new(*resets)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.runner(runner)
	if r.report == nil {
		r.report = &proto.RunnerLimits{Runner: runner}
	}
	r.report.ReportedAt = now
	w := r.report.Windows
	i := slices.IndexFunc(w, func(v proto.LimitWindow) bool { return v.Name == spent.Name })
	if i < 0 {
		r.report.Windows = append(w, spent)
	} else {
		if spent.ResetsAt == nil {
			spent.ResetsAt = w[i].ResetsAt
		}
		w[i] = spent
	}
	return copyWindows(r.report.Windows)
}
func (b *LimitBoard) Refusing(name string, now int64) *proto.LimitWindow {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.runners[name]
	if r == nil || r.report == nil {
		return nil
	}
	var last *proto.LimitWindow
	for _, w := range r.report.Windows {
		if !w.Refused || w.ResetsAt != nil && *w.ResetsAt <= now {
			continue
		}
		if last == nil || w.ResetsAt == nil || last.ResetsAt != nil && *w.ResetsAt >= *last.ResetsAt {
			last = &w
		}
	}
	if last != nil && last.ResetsAt != nil {
		last.ResetsAt = new(*last.ResetsAt)
	}
	return last
}
func (b *LimitBoard) Lift(name string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.runners[name]
	if r != nil && r.report != nil {
		for i := range r.report.Windows {
			r.report.Windows[i].Refused = false
		}
	}
}
