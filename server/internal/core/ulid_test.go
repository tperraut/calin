package core

import (
	"math"
	"strings"
	"sync"
	"testing"
)

func TestIDsIncreaseWithinAMillisecondAndWhenTheClockGoesBack(t *testing.T) {
	var ids IDs
	last := ids.at(1_700_000_000_000)
	for _, ms := range []int64{1_700_000_000_000, 1_699_999_999_999, 1_700_000_000_000, 1_700_000_000_001} {
		next := ids.at(ms)
		if next <= last || !IsULID(next) {
			t.Fatalf("%s does not follow %s", next, last)
		}
		last = next
	}
	full := IDs{high: 5<<16 | math.MaxUint16, low: math.MaxUint64}
	if got, want := full.at(5), encodeULID(6<<16, 0); got != want {
		t.Errorf("the random part overflowed to %s, want %s", got, want)
	}
}

func TestULIDsAreCrockfordBase32(t *testing.T) {
	const want = "21850M2GA1850M2GA1850M2GA1"
	if got := encodeULID(0x4141414141414141, 0x4141414141414141); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	for text, valid := range map[string]bool{
		want:                         true,
		strings.ToLower(want):        true,
		want[1:]:                     false,
		"backup":                     false,
		"01ARZ3NDEKTSV4RRFFQ69G5FAU": false,
		"01ARZ3NDEKTSV4RRFFQ69G5FA/": false,
	} {
		if IsULID(text) != valid {
			t.Errorf("IsULID(%q) = %v", text, !valid)
		}
	}
}

func TestULIDsMadeAtTheSameTimeByManyDiffer(t *testing.T) {
	var ids IDs
	made := make(chan string, 1000)
	var makers sync.WaitGroup
	for range 10 {
		makers.Go(func() {
			for range 100 {
				made <- ids.Next()
			}
		})
	}
	makers.Wait()
	close(made)
	seen := map[string]bool{}
	for id := range made {
		seen[id] = true
	}
	if len(seen) != 1000 {
		t.Errorf("%d different ids of 1000", len(seen))
	}
}
