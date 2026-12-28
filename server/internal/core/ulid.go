package core

import (
	"crypto/rand"
	"encoding/binary"
	"math/bits"
	"sync"
	"time"
)

const (
	ulidLen      = 26
	ulidAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
)

// IDs makes ULIDs (https://github.com/ulid/spec) that sort in the order they were made, even
// within a millisecond or when the clock goes back. It is
// safe for concurrent use. The zero value is ready to use.
type IDs struct {
	mu        sync.Mutex
	high, low uint64
}

func (g *IDs) Next() string { return g.at(time.Now().UnixMilli()) }

func (g *IDs) at(ms int64) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if uint64(max(ms, 0)) <= g.high>>16 {
		var carry uint64
		g.low, carry = bits.Add64(g.low, 1, 0)
		g.high += carry
	} else {
		var random [10]byte
		rand.Read(random[:])
		g.high = uint64(ms)<<16 | uint64(binary.BigEndian.Uint16(random[:2]))
		g.low = binary.BigEndian.Uint64(random[2:])
	}
	return encodeULID(g.high, g.low)
}

func encodeULID(high, low uint64) string {
	var text [ulidLen]byte
	for i := ulidLen - 1; i >= 0; i-- {
		text[i] = ulidAlphabet[low&31]
		low = low>>5 | high<<59
		high >>= 5
	}
	return string(text[:])
}

// IsULID reports whether s reads as a ULID, in either case.
func IsULID(s string) bool {
	if len(s) != ulidLen {
		return false
	}
	for i := range len(s) {
		switch c := s[i] &^ 0x20; {
		case s[i] >= '0' && s[i] <= '9':
		case c >= 'A' && c <= 'Z' && c != 'I' && c != 'L' && c != 'O' && c != 'U':
		default:
			return false
		}
	}
	return true
}
