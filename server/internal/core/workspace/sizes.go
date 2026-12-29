package workspace

import (
	"sync"
	"time"
)

const (
	FreshFor  = 10 * time.Minute
	WalkLimit = 5 * time.Second
)

type SizeState int

const (
	Measure SizeState = iota
	Pending
	Known
)

type Lookup struct {
	State SizeState
	Bytes *uint64
}
type size struct {
	bytes     *uint64
	at        time.Time
	measuring bool
}
type SizeCache struct {
	mu      sync.Mutex
	entries map[string]size
}

func (c *SizeCache) Lookup(path string, now time.Time) Lookup {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[path]; ok {
		if e.measuring {
			return Lookup{State: Pending}
		}
		if now.Sub(e.at) < FreshFor {
			result := Lookup{State: Known}
			if e.bytes != nil {
				result.Bytes = new(*e.bytes)
			}
			return result
		}
	}
	if c.entries == nil {
		c.entries = make(map[string]size)
	}
	c.entries[path] = size{measuring: true}
	return Lookup{State: Measure}
}
func (c *SizeCache) Record(path string, bytes *uint64, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries[path].measuring {
		if bytes != nil {
			bytes = new(*bytes)
		}
		c.entries[path] = size{bytes: bytes, at: now}
	}
}
func (c *SizeCache) Forget(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, path)
}
