package core

import (
	"math"
	"testing"
	"time"
)

func TestLocalDate(t *testing.T) {
	c := NewManualClock(1)
	c.Advance(-2)
	if c.NowMS() != -1 || LocalDate(time.UTC, c.NowMS()).Format(time.DateOnly) != "1969-12-31" {
		t.Fatal(c.NowMS())
	}
	c.Set(math.MaxInt64)
	if LocalDate(time.FixedZone("west", -3600), c.NowMS()).Format(time.DateOnly) != "1969-12-31" {
		t.Fatal("expected epoch fallback")
	}
}
