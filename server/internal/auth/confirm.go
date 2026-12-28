package auth

import (
	"errors"
	"slices"
	"sync"

	"calin/internal/secret"
)

const ConfirmationLifetime = 600

var (
	ErrMissing     = errors.New("no confirmation token was sent")
	ErrUnknown     = errors.New("the confirmation token is not one this server issued, or it was used")
	ErrExpired     = errors.New("the confirmation token expired")
	ErrOtherHolder = errors.New("the confirmation token was issued to another browser")
	ErrOtherAction = errors.New("the confirmation token was issued for another action")
)

type Holder struct{ value secret.Secret }

func SessionHolder(id string) Holder     { return Holder{secret.New("session:" + id)} }
func browserHolder(id string) Holder     { return Holder{secret.New("browser:" + id)} }
func (h Holder) Equal(other Holder) bool { return h.value.Equal(other.value) }

type IssuedToken struct {
	Token     secret.Secret
	ExpiresAt uint64
}

type confirmation struct {
	digest  [32]byte
	holder  Holder
	action  string
	expires uint64
}

type Confirmations struct {
	mu      sync.Mutex
	clock   Clock
	pending []confirmation
}

func NewConfirmations(c Clock) *Confirmations { return &Confirmations{clock: c} }
func makeRoom[T any](items []T, capacity, perOwner int, mine func(T) bool) []T {
	count, first := 0, -1
	for i := range items {
		if mine(items[i]) {
			count++
			if first < 0 {
				first = i
			}
		}
	}
	if count >= perOwner {
		items = slices.Delete(items, first, first+1)
	}
	if len(items) >= capacity {
		items = slices.Delete(items, 0, 1)
	}
	return items
}

func (q *Confirmations) Issue(holder Holder, action string) (IssuedToken, error) {
	b, err := randomBytes(32)
	if err != nil {
		return IssuedToken{}, err
	}
	token := encoded(b)
	now := q.clock.Now()
	expires := now + ConfirmationLifetime
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = slices.DeleteFunc(q.pending, func(p confirmation) bool { return p.expires <= now })
	q.pending = makeRoom(q.pending, 256, 16, func(p confirmation) bool { return holder.Equal(p.holder) })
	q.pending = append(q.pending, confirmation{hash(token), holder, action, expires})
	return IssuedToken{token, expires}, nil
}

func (q *Confirmations) Redeem(token *string, holder Holder, action string) error {
	if token == nil {
		return ErrMissing
	}
	if !tokenShape(*token) {
		return ErrUnknown
	}
	digest := hash(secret.New(*token))
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.IndexFunc(q.pending, func(p confirmation) bool { return sameHash(digest, p.digest) })
	if i < 0 {
		return ErrUnknown
	}
	p := q.pending[i]
	q.pending = slices.Delete(q.pending, i, i+1)
	switch {
	case p.expires <= q.clock.Now():
		return ErrExpired
	case !holder.Equal(p.holder):
		return ErrOtherHolder
	case action != p.action:
		return ErrOtherAction
	}
	return nil
}
