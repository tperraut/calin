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

const maxPending = 256

var silentAgent = fmt.Sprintf("An agent runs but has produced nothing for %.0f minutes.", store.SilentAfter.Minutes())

type notification struct {
	status  proto.SessionStatus
	payload proto.PushPayload
}

// standing is what the watcher compares of a session. silent is for a task: it covers its team.
type standing struct {
	status proto.SessionStatus
	silent bool
}

func standingOf(session *proto.Session) standing {
	silent := session.ParentSessionID == nil && session.Attention != nil && *session.Attention == proto.AttentionSilent
	return standing{session.Status, silent}
}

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
	store      *store.Store
	queue      chan notification
	known      map[string]standing
	started    int64
	onDecision func(decision)
}

func (a *App) notify() {
	if a.push == nil || a.manager == nil {
		return
	}
	w := &watcher{
		store: a.manager.Store(), queue: make(chan notification, maxPending), known: map[string]standing{},
		started: time.Now().UnixMilli(), onDecision: a.onDecision,
	}
	sessions, live, err := w.store.SubscribeSessions(a.closing)
	if err != nil {
		slog.Warn("push notifications do not start", "error", err)
		return
	}
	for i := range sessions {
		w.known[sessions[i].ID] = standingOf(&sessions[i])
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

func (w *watcher) seen(ctx context.Context, session *proto.Session) {
	previous, known := w.known[session.ID]
	now := standingOf(session)
	w.known[session.ID] = now
	if !known {
		return
	}
	// A task that rests while its team works is not updated by what its team does.
	if now.silent && !previous.silent {
		w.notify(session, proto.PushKindWaiting, session.Title, silentAgent)
		return
	}
	if previous.status == now.status || session.UpdatedAt < w.started {
		return
	}
	kind := pushKind(session)
	if previous.status == proto.SessionStatusDone && session.Status == proto.SessionStatusReview {
		// Unarchived: no work of an agent's ended.
		kind = ""
	}
	if kind == "" {
		if slices.Contains(notifying, session.Status) {
			w.onDecision(decision{session: session.ID, status: session.Status, outcome: notNotified})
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
	w.notify(session, kind, title, body)
}

func (w *watcher) notify(session *proto.Session, kind proto.PushKind, title, body string) {
	payload := proto.PushPayload{Kind: kind, Title: title, Body: body, Path: "/tasks/" + session.ID, SessionID: &session.ID}
	select {
	case w.queue <- notification{session.Status, payload}:
	default:
		slog.Warn("a push notification was dropped: too many pending", "session", session.ID)
	}
}

var notifying = []proto.SessionStatus{proto.SessionStatusWaiting, proto.SessionStatusReview, proto.SessionStatusFailed}

func pushKind(session *proto.Session) proto.PushKind {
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
		a.onDecision(made)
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
	a.onDecision(made)
}
