package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"

	ws "github.com/coder/websocket"
)

const (
	// Frames queued for one client. Replay waits when it is full.
	eventQueue     = 256
	eventFrameSize = 64 << 10
	maxTopics      = 256
)

func (r *request) events() response {
	if refusal := r.upgradeRefusal(); refusal.code != 0 {
		return refusal
	}
	return response{stream: func(w http.ResponseWriter) {
		r.serveSocket(w, eventFrameSize, func(s *socket) {
			c := &eventClient{
				socket: s, store: r.app.manager.Store(), viewers: &r.app.viewers,
				out: make(chan proto.ServerMsg, eventQueue), topics: map[string]*topic{},
			}
			if r.who != nil {
				c.identity = r.who.Identity.String()
			}
			s.reader.Go(c.read)
			c.write()
		})
	}}
}

// eventClient is one connection to the event socket. The store never waits for it: a client that
// cannot keep up overflows its live buffer there, is disconnected, and replays from its last
// sequence number.
type eventClient struct {
	*socket
	store    *store.Store
	viewers  *viewers
	identity string // empty in local mode, where nobody is notified
	out      chan proto.ServerMsg
	topics   map[string]*topic
}

type topic struct {
	stop    context.CancelFunc
	stopped chan struct{}
	unwatch func()
}

func (c *eventClient) write() {
	for {
		select {
		case <-c.ctx.Done():
			return
		case message := <-c.out:
			if !c.sendJSON(message) {
				return
			}
		}
	}
}

func (c *eventClient) read() {
	defer func() {
		c.end()
		for name := range c.topics {
			c.leave(name)
		}
	}()
	for kind, data := range c.frames() {
		reply := c.answer(kind, data)
		if reply == nil {
			continue
		}
		select {
		case c.out <- reply:
		default:
			// The client sends but does not read.
			return
		}
	}
}

func (c *eventClient) answer(kind ws.MessageType, data []byte) proto.ServerMsg {
	if kind == ws.MessageBinary {
		return &proto.ServerError{Message: "binary frames are not supported"}
	}
	message, err := proto.Unmarshal[proto.ClientMsg](data)
	if err != nil {
		return &proto.ServerError{Message: "unreadable frame: " + err.Error()}
	}
	switch m := message.(type) {
	case *proto.ClientPing:
		return &proto.ServerPong{}
	case *proto.ClientUnsubscribe:
		if _, session := proto.ParseSessionTopic(m.Topic); !session && m.Topic != proto.TopicSessions {
			return refusedTopic(m.Topic, "unknown topic "+m.Topic)
		}
		c.leave(m.Topic)
	case *proto.ClientSubscribe:
		return c.subscribe(m)
	}
	return nil
}

func refusedTopic(topic, message string) proto.ServerMsg {
	return &proto.ServerError{Message: message, Topic: &topic}
}

// leave ends a subscription, if there is one, and waits until nothing more is queued for it.
func (c *eventClient) leave(name string) {
	if t := c.topics[name]; t != nil {
		t.stop()
		<-t.stopped
		t.unwatch()
		delete(c.topics, name)
	}
}

func (c *eventClient) subscribe(m *proto.ClientSubscribe) proto.ServerMsg {
	sessionID, session := proto.ParseSessionTopic(m.Topic)
	if !session && m.Topic != proto.TopicSessions {
		return refusedTopic(m.Topic, "unknown topic "+m.Topic)
	}
	unwatch := func() {}
	if session && c.identity != "" {
		unwatch = c.viewers.watch(c.identity, sessionID)
	}
	c.leave(m.Topic)
	if len(c.topics) >= maxTopics {
		unwatch()
		return refusedTopic(m.Topic, fmt.Sprintf("too many subscriptions on one socket (limit %d)", maxTopics))
	}
	ctx, stop := context.WithCancel(c.ctx)
	t := &topic{stop, make(chan struct{}), unwatch}
	c.topics[m.Topic] = t
	go func() {
		defer close(t.stopped)
		if !session {
			c.followSessions(ctx)
			return
		}
		var after uint64
		if m.AfterSeq != nil {
			after = *m.AfterSeq
		}
		c.followSession(ctx, m.Topic, sessionID, after)
	}()
	return nil
}

func (c *eventClient) followSession(ctx context.Context, topic, sessionID string, after uint64) {
	subscription, err := c.store.Subscribe(ctx, sessionID, after)
	if err != nil {
		c.refuse(ctx, topic, err)
		return
	}
	defer subscription.Live.Close()
	frame := func(e *proto.Event) proto.ServerMsg { return &proto.ServerEvent{Topic: topic, Event: *e} }
	backlog := subscription.Backlog
	subscription.Backlog = nil
	for i, event := range backlog {
		backlog[i] = nil
		if !c.queue(ctx, frame(event)) {
			return
		}
	}
	follow(ctx, c, &proto.ServerSubscribed{Topic: topic, HeadSeq: subscription.HeadSeq}, subscription.Live, frame)
}

func (c *eventClient) followSessions(ctx context.Context) {
	sessions, live, err := c.store.SubscribeSessions(ctx)
	if err != nil {
		c.refuse(ctx, proto.TopicSessions, err)
		return
	}
	defer live.Close()
	for i := range sessions {
		if !c.queue(ctx, &proto.ServerSessionUpserted{Session: sessions[i]}) {
			return
		}
	}
	follow(ctx, c, &proto.ServerSubscribed{Topic: proto.TopicSessions}, live, func(f store.Feed) proto.ServerMsg {
		if f.WorkChanged != nil {
			return &proto.ServerWorkChanged{RepoID: *f.WorkChanged}
		}
		return &proto.ServerSessionUpserted{Session: *f.Session}
	})
}

// follow says that the replay is over, then sends each live item until the client leaves or falls
// behind.
func follow[T any](ctx context.Context, c *eventClient, subscribed proto.ServerMsg, live *store.Live[T], frame func(T) proto.ServerMsg) {
	if !c.queue(ctx, subscribed) {
		return
	}
	for {
		item, err := live.Next(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			// Only a new connection, which replays, leaves no gap.
			slog.Debug("closing a websocket that fell behind", "reason", err)
			c.end()
			return
		}
		if !c.queue(ctx, frame(item)) {
			return
		}
	}
}

func (c *eventClient) queue(ctx context.Context, message proto.ServerMsg) bool {
	select {
	case c.out <- message:
		return true
	case <-ctx.Done():
		return false
	}
}

func (c *eventClient) refuse(ctx context.Context, topic string, err error) {
	if ctx.Err() != nil {
		return
	}
	message := "could not subscribe to " + topic
	if e, ok := errors.AsType[*core.Error](err); ok && e.Kind == core.NotFound {
		message = e.Message
	} else {
		slog.Error("could not subscribe", "topic", topic, "err", err)
	}
	c.queue(ctx, refusedTopic(topic, message))
}
