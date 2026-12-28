package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"calin/internal/core/store"
	"calin/internal/proto"
	"calin/internal/push"
)

// maxPending is how many notifications wait behind a push service that hangs; more are dropped.
const maxPending = 256

type notification struct {
	status  proto.SessionStatus
	payload proto.PushPayload
}

// decision is what became of a status change for one identity. Kind and identity are empty when the
// change notifies nobody.
type decision struct {
	session  string
	status   proto.SessionStatus
	kind     proto.PushKind
	identity string
	outcome  outcome
	accepted int
}

type outcome string

const (
	notNotified  outcome = "ignored"
	sessionOpen  outcome = "viewing"
	notSent      outcome = "refused"
	pushSent     outcome = "sent"
	pushDisabled outcome = "disabled"
	pushThrottle outcome = "throttled"
)

// watcher turns the status changes that need the user into notifications (remote-access spec,
// section 6).
type watcher struct {
	store   *store.Store
	queue   chan notification
	known   map[string]proto.SessionStatus
	started int64
	decided func(decision)
}

// notify sends notifications until the app closes. What startup recovery settled is in the first
// snapshot of the sessions, and so is not news.
func (a *App) notify() {
	if a.push == nil || a.manager == nil {
		return
	}
	w := &watcher{
		store: a.manager.Store(), queue: make(chan notification, maxPending), known: map[string]proto.SessionStatus{},
		started: time.Now().UnixMilli(), decided: a.decided,
	}
	sessions, live, err := w.store.SubscribeSessions(a.closing)
	if err != nil {
		slog.Warn("push notifications do not start", "error", err)
		return
	}
	for i := range sessions {
		w.known[sessions[i].ID] = sessions[i].Status
	}
	a.push.pending.Go(func() {
		defer close(w.queue)
		w.watch(a.closing, live)
	})
	a.push.pending.Go(func() { a.deliver(a.closing, w.queue) })
}

func (w *watcher) watch(ctx context.Context, live *store.Live[store.Feed]) {
	for {
		err := w.follow(ctx, live)
		live.Close()
		if _, lagged := errors.AsType[*store.LaggedError](err); !lagged {
			return
		}
		slog.Warn("push notifications fell behind; catching up", "error", err)
		var sessions []proto.Session
		if sessions, live, err = w.store.SubscribeSessions(ctx); err != nil {
			slog.Warn("push notifications stop: the store is closed", "error", err)
			return
		}
		for i := range sessions {
			w.seen(ctx, &sessions[i])
		}
	}
}

func (w *watcher) follow(ctx context.Context, live *store.Live[store.Feed]) error {
	for {
		update, err := live.Next(ctx)
		if err != nil {
			return err
		}
		if update.Session != nil {
			w.seen(ctx, update.Session)
		}
	}
}

// seen acts on a change of the session's status. A session that was not known was just created, and
// a change stamped before the start is a replay.
func (w *watcher) seen(ctx context.Context, session *proto.Session) {
	previous, known := w.known[session.ID]
	w.known[session.ID] = session.Status
	if !known || previous == session.Status || session.UpdatedAt < w.started {
		return
	}
	kind := pushKind(previous, session)
	if kind == "" {
		if slices.Contains(notifying, session.Status) {
			w.decided(decision{session: session.ID, status: session.Status, outcome: notNotified})
		}
		return
	}
	title, body := session.Title, w.reason(ctx, kind, session)
	if session.ParentSessionID != nil {
		body = fmt.Sprintf("In \"%s\": %s", oneLine(session.Title), body)
		if root, err := w.store.Session(ctx, session.RootSessionID); err == nil {
			title = root.Session.Title
		}
	}
	payload := proto.PushPayload{Kind: kind, Title: title, Body: body, Path: "/tasks/" + session.ID, SessionID: &session.ID}
	select {
	case w.queue <- notification{session.Status, payload}:
	default:
		slog.Warn("a push notification was dropped: too many pending", "session", session.ID)
	}
}

// notifying are the statuses that notify, for some sessions at least.
var notifying = []proto.SessionStatus{proto.SessionStatusWaiting, proto.SessionStatusReview, proto.SessionStatusFailed, proto.SessionStatusDone}

// pushKind is the notification a status change makes, empty for none. A child that waits for the
// user blocks its whole tree; its other changes are its parent's to follow.
func pushKind(previous proto.SessionStatus, session *proto.Session) proto.PushKind {
	if session.Status == proto.SessionStatusWaiting {
		return proto.PushKindWaiting
	}
	if session.ParentSessionID != nil {
		return ""
	}
	switch {
	case session.Status == proto.SessionStatusReview:
		return proto.PushKindReview
	case session.Status == proto.SessionStatusFailed:
		return proto.PushKindFailed
	case session.Status == proto.SessionStatusDone && previous == proto.SessionStatusShipping:
		return proto.PushKindMerged
	}
	return ""
}

// deliver sends each notification to every allowed identity (spec section 8: one shared workspace)
// that does not look at the session. What still waits when ctx ends is not sent.
func (a *App) deliver(ctx context.Context, queue <-chan notification) {
	for n := range queue {
		for _, identity := range a.public.AllowList.Identities() {
			if ctx.Err() != nil {
				return
			}
			a.deliverTo(ctx, identity.String(), n)
		}
	}
}

func (a *App) deliverTo(ctx context.Context, identity string, n notification) {
	made := decision{session: *n.payload.SessionID, status: n.status, kind: n.payload.Kind, identity: identity}
	if a.viewers.viewing(identity, made.session) {
		made.outcome = sessionOpen
		a.decided(made)
		return
	}
	report, err := a.push.sender.Send(ctx, identity, n.payload.Kind, n.payload)
	switch {
	case err != nil:
		slog.Warn("push not sent", "session", made.session, "error", err)
		made.outcome = notSent
	case report.Status == push.Disabled:
		made.outcome = pushDisabled
	case report.Status == push.Throttled:
		made.outcome = pushThrottle
	default:
		made.outcome = pushSent
		for _, delivery := range report.Deliveries {
			if delivery.Outcome == push.Accepted {
				made.accepted++
			}
		}
	}
	a.decided(made)
}
