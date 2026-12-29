package core

import (
	"sync/atomic"
	"time"
	_ "time/tzdata"
)

type Clock interface{ NowMS() int64 }
type SystemClock struct{}

func (SystemClock) NowMS() int64 { return max(time.Now().UnixMilli(), 0) }

type ManualClock struct{ now atomic.Int64 }

func NewManualClock(ms int64) *ManualClock { c := &ManualClock{}; c.Set(ms); return c }
func (c *ManualClock) Set(ms int64)        { c.now.Store(ms) }
func (c *ManualClock) Advance(ms int64)    { c.now.Add(ms) }
func (c *ManualClock) NowMS() int64        { return c.now.Load() }

// The first and the last moment of the calendar, in milliseconds.
func ValidTimestamp(ms int64) bool { return ms >= -377705023201000 && ms <= 253402207200999 }

// LocalDate represents a civil date as midnight UTC, even when local midnight does not exist.
func LocalDate(zone *time.Location, ms int64) time.Time {
	if !ValidTimestamp(ms) {
		ms = 0
	}
	y, m, d := time.UnixMilli(ms).In(zone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
