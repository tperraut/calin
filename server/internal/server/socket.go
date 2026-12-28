package server

import (
	"bufio"
	"context"
	"encoding/base64"
	"iter"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"calin/internal/proto"

	ws "github.com/coder/websocket"
)

const (
	socketSendTimeout  = 30 * time.Second
	socketCloseTimeout = time.Second
	socketBatchSize    = 32 << 10
)

type socket struct {
	conn   *ws.Conn
	raw    *batchedConn
	ctx    context.Context
	end    context.CancelFunc
	reader sync.WaitGroup
}

func (r *request) upgradeRefusal() response {
	header := func(name string) string { return strings.ToLower(headerASCII(r.Header.Get(name))) }
	key, err := base64.StdEncoding.DecodeString(r.Header.Get("Sec-WebSocket-Key"))
	upgrades := false
	for token := range strings.SplitSeq(header("Connection"), ",") {
		upgrades = upgrades || strings.TrimSpace(token) == "upgrade"
	}
	switch {
	case r.Method != "GET":
		return failure(400, "Request method must be `GET`")
	case !upgrades:
		return failure(400, "Connection header did not include 'upgrade'")
	case header("Upgrade") != "websocket":
		return failure(400, "`Upgrade` header did not include 'websocket'")
	case len(r.Header.Values("Sec-WebSocket-Key")) == 0:
		return failure(400, "`Sec-WebSocket-Key` header missing")
	case len(r.Header.Values("Sec-WebSocket-Key")) > 1 || err != nil || len(key) != 16:
		return failure(400, "`Sec-WebSocket-Key` header is not a key")
	case header("Sec-WebSocket-Version") != "13":
		return failure(400, "`Sec-WebSocket-Version` header did not include '13'")
	case !r.ProtoAtLeast(1, 1):
		return failure(400, "WebSocket request couldn't be upgraded since no upgrade state was present")
	}
	return response{}
}

// batchedConn joins small writes while more is set. The websocket library never writes two frames at
// once, and flushes after each.
type batchedConn struct {
	net.Conn
	more    atomic.Bool
	waiting []byte
}

func (b *batchedConn) Write(p []byte) (int, error) {
	if b.more.Load() && len(b.waiting)+len(p) <= socketBatchSize {
		b.waiting = append(b.waiting, p...)
		return len(p), nil
	}
	if len(b.waiting) == 0 {
		return b.Conn.Write(p)
	}
	joined := append(b.waiting, p...)
	b.waiting = nil
	if _, err := b.Conn.Write(joined); err != nil {
		return 0, err
	}
	return len(p), nil
}

type hijacked struct {
	http.ResponseWriter
	conn *batchedConn
}

func (h *hijacked) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, buf, err := http.NewResponseController(h.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	h.conn = &batchedConn{Conn: conn}
	buf.Writer.Reset(h.conn)
	return h.conn, buf, nil
}

func (r *request) serveSocket(w http.ResponseWriter, frameLimit int64, serve func(*socket)) {
	r.app.sockets.Add(1)
	defer r.app.sockets.Done()
	raw := &hijacked{ResponseWriter: w}
	conn, err := ws.Accept(raw, r.Request, &ws.AcceptOptions{
		Subprotocols: []string{proto.SocketProtocol},
		// The guard has judged the origin of every handshake, by the rules of the mode.
		InsecureSkipVerify: true,
	})
	if err != nil {
		slog.Debug("a websocket could not be opened", "error", err)
		return
	}
	conn.SetReadLimit(frameLimit)
	alive, end := context.WithCancel(context.Background())
	defer end()
	s := &socket{conn: conn, raw: raw.conn, ctx: r.credentialContext(alive), end: end}
	context.AfterFunc(s.ctx, func() { _ = raw.conn.SetDeadline(time.Now().Add(socketCloseTimeout)) })
	serve(s)
	end()
	_ = conn.Close(ws.StatusNoStatusRcvd, "")
	s.reader.Wait()
}

func (s *socket) frames() iter.Seq2[ws.MessageType, []byte] {
	return func(yield func(ws.MessageType, []byte) bool) {
		for {
			// Not s.ctx: the library would drop the connection without a close frame.
			kind, data, err := s.conn.Read(context.Background())
			if err != nil || s.ctx.Err() != nil || kind == ws.MessageText && !utf8.Valid(data) || !yield(kind, data) {
				return
			}
		}
	}
}

// send writes the frames together.
func (s *socket) send(kind ws.MessageType, frames ...[]byte) bool {
	ctx, cancel := context.WithTimeout(context.Background(), socketSendTimeout)
	defer cancel()
	defer s.raw.more.Store(false)
	for i, frame := range frames {
		s.raw.more.Store(i < len(frames)-1)
		if s.conn.Write(ctx, kind, frame) != nil {
			return false
		}
	}
	return true
}

func (s *socket) sendJSON(m proto.Message) bool {
	data, encoded := encodeFrame(m)
	return encoded && s.send(ws.MessageText, data)
}

func encodeFrame(m proto.Message) (data []byte, encoded bool) {
	data, err := proto.Marshal(m)
	if err != nil {
		slog.Error("could not encode a websocket frame", "error", err)
	}
	return data, err == nil
}
