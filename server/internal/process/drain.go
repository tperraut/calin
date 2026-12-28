package process

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"calin/internal/text"
)

// Drain reads a pipe to its end on a goroutine of its own, so that the program at the other end
// never blocks on a full pipe.
type Drain struct {
	file     *os.File
	done     chan struct{}
	complete bool
}

// NewDrain hands each what file holds, piece by piece, until its end or until each returns
// false, then closes file. A piece is only valid during the call.
func NewDrain(file *os.File, each func([]byte) bool) *Drain {
	d := &Drain{file: file, done: make(chan struct{})}
	go d.run(each)
	return d
}

func (d *Drain) run(each func([]byte) bool) {
	defer close(d.done)
	defer d.file.Close()
	chunk := make([]byte, 32*1024)
	for {
		n, err := d.file.Read(chunk)
		if n > 0 && !each(chunk[:n]) {
			d.complete = true
			return
		}
		if err != nil {
			d.complete = errors.Is(err, io.EOF)
			return
		}
	}
}

// Wait waits for the end of the pipe and tells whether it came. When ctx is done first, the pipe
// is given up: it is closed, and a call of each that is running may still end after Wait returns.
func (d *Drain) Wait(ctx context.Context) bool {
	select {
	case <-d.done:
		return d.complete
	default:
	}
	select {
	case <-d.done:
		return d.complete
	case <-ctx.Done():
		_ = d.file.Close()
		return false
	}
}

// WaitFor is [Drain.Wait] with a time instead of a context. Something a program left running can
// hold its pipe open for ever, so what follows its exit has to be bounded.
func (d *Drain) WaitFor(grace time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	return d.Wait(ctx)
}

// Tail keeps the end of a stream of bytes, and how long the stream was. One goroutine may read
// it while another adds to it.
type Tail struct {
	limit int

	mu    sync.Mutex
	bytes []byte
	total int
}

// NewTail keeps the last limit bytes.
func NewTail(limit int) *Tail { return &Tail{limit: limit} }

func (t *Tail) Add(chunk []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.total += len(chunk)
	t.bytes = append(t.bytes, chunk...)
	// Twice the limit before trimming, so that a long output is not shifted on every chunk.
	if len(t.bytes) > 2*t.limit {
		t.bytes = append(t.bytes[:0], t.bytes[len(t.bytes)-t.limit:]...)
	}
}

// Text is the kept end as text, how many bytes that is, and how many there were in all.
func (t *Tail) Text() (kept string, size, total int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	end := t.bytes[max(0, len(t.bytes)-t.limit):]
	return text.Lossy(end), len(end), t.total
}
