package process

import "os"

type collector struct {
	*Drain
	bytes []byte
}

// collect keeps what file holds, up to limit bytes when limit is not zero.
func collect(file *os.File, limit int) *collector {
	c := &collector{}
	c.Drain = NewDrain(file, func(chunk []byte) bool {
		if limit > 0 && len(c.bytes)+len(chunk) >= limit {
			c.bytes = append(c.bytes, chunk[:limit-len(c.bytes)]...)
			return false
		}
		c.bytes = append(c.bytes, chunk...)
		return true
	})
	return c
}

// taken is what was read, or nothing when the stream did not end.
func (c *collector) taken() []byte {
	select {
	case <-c.done:
		if c.complete {
			return c.bytes
		}
	default:
	}
	return nil
}
