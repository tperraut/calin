package store

import (
	"context"
	"fmt"
	"sync"

	"calin/internal/core"
)

// LaggedError says how many updates were dropped because the receiver was too slow. The receiver
// goes on with the oldest update still there.
type LaggedError struct{ Missed uint64 }

func (e *LaggedError) Error() string {
	return fmt.Sprintf("the receiver fell behind and missed %d updates", e.Missed)
}

// broadcast hands every update to every receiver and never waits for one.
type broadcast[T any] struct {
	mu        sync.Mutex
	slots     []slot[T]
	next      uint64
	receivers int
	closed    bool
	// news is closed at the next update, when somebody waits for one.
	news chan struct{}
}

type slot[T any] struct {
	update T
	unread int
}

func newBroadcast[T any](capacity int) *broadcast[T] {
	return &broadcast[T]{slots: make([]slot[T], capacity)}
}

func (b *broadcast[T]) slot(n uint64) *slot[T] { return &b.slots[n%uint64(len(b.slots))] }

func (b *broadcast[T]) oldest() uint64 { return b.next - min(b.next, uint64(len(b.slots))) }

func (b *broadcast[T]) wake() {
	if b.news != nil {
		close(b.news)
		b.news = nil
	}
}

func (b *broadcast[T]) send(update T) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.receivers == 0 {
		return false
	}
	*b.slot(b.next) = slot[T]{update, b.receivers}
	b.next++
	b.wake()
	return true
}

// close lets the receivers read what is left, then ends their streams.
func (b *broadcast[T]) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.wake()
}

func (b *broadcast[T]) subscribe() *Live[T] {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.receivers++
	return &Live[T]{from: b, at: b.next}
}

// Live is a stream of updates that never slows the writer down. It is for one goroutine at a time.
type Live[T any] struct {
	from *broadcast[T]
	at   uint64
	done bool
}

// Next waits for the next update. Its error is a [*LaggedError] after the receiver fell behind, a
// [core.Closed] one once the store closed or gave up on the session, or the context's.
func (l *Live[T]) Next(ctx context.Context) (T, error) {
	for {
		update, news, err := l.take()
		if news == nil {
			return update, err
		}
		select {
		case <-news:
		case <-ctx.Done():
			return update, ctx.Err()
		}
	}
}

func (l *Live[T]) take() (update T, news <-chan struct{}, err error) {
	b := l.from
	b.mu.Lock()
	defer b.mu.Unlock()
	if oldest := b.oldest(); l.at < oldest {
		missed := oldest - l.at
		l.at = oldest
		return update, nil, &LaggedError{missed}
	}
	switch {
	case l.done:
		return update, nil, core.ErrClosed()
	case l.at < b.next:
		return l.read(), nil, nil
	case b.closed:
		return update, nil, core.ErrClosed()
	}
	if b.news == nil {
		b.news = make(chan struct{})
	}
	return update, b.news, nil
}

func (l *Live[T]) read() T {
	s := l.from.slot(l.at)
	update := s.update
	l.at++
	if s.unread--; s.unread == 0 {
		*s = slot[T]{}
	}
	return update
}

// Close ends the subscription.
func (l *Live[T]) Close() {
	b := l.from
	b.mu.Lock()
	defer b.mu.Unlock()
	if l.done {
		return
	}
	l.done = true
	b.receivers--
	for l.at = max(l.at, b.oldest()); l.at < b.next; {
		l.read()
	}
}
