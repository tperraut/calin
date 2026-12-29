package manager

import (
	"context"
	"sync"

	"calin/internal/core"
)

// reply is the answer to one command. The first answer stands, and whoever holds the reply owes
// one: a reply let go of without an answer is dropped, which says the session is not active.
type reply[T any] struct {
	once     sync.Once
	answered chan struct{}
	value    T
	err      error
}

func newReply[T any]() *reply[T] { return &reply[T]{answered: make(chan struct{})} }

func (r *reply[T]) send(value T, err error) {
	r.once.Do(func() {
		r.value, r.err = value, err
		close(r.answered)
	})
}

func (r *reply[T]) drop() {
	var none T
	r.send(none, noLongerActive())
}

// wait gives the answer, or the context's error when the caller gives up first: the driver does its
// work all the same.
func (r *reply[T]) wait(ctx context.Context) (T, error) {
	select {
	case <-r.answered:
		return r.value, r.err
	case <-ctx.Done():
		var none T
		return none, ctx.Err()
	}
}

func noLongerActive() error { return core.Errorf(core.Conflict, "the session is no longer active") }
