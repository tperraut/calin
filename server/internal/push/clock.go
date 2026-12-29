package push

import (
	"calin/internal/auth"
	"time"
)

type Clock interface{ NowMillis() uint64 }
type SystemClock struct{}

func (SystemClock) NowMillis() uint64 { return uint64(max(0, time.Now().UnixMilli())) }

type ManualClock struct{ clock *auth.ManualClock }

func NewManualClock(start uint64) *ManualClock { return &ManualClock{auth.NewManualClock(start)} }
func (c *ManualClock) NowMillis() uint64       { return c.clock.Now() }
func (c *ManualClock) Advance(d time.Duration) { c.clock.Advance(uint64(d.Milliseconds())) }
func (c *ManualClock) Set(v uint64)            { c.clock.Set(v) }
