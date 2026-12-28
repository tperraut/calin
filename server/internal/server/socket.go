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
	"time"
	"unicode/utf8"

	"calin/internal/proto"

	ws "github.com/coder/websocket"
)

const (
	// A client that accepts nothing for this long is gone.
	socketSendTimeout  = 30 * time.Second
	socketCloseTimeout = time.Second
)

// socket is one open WebSocket. ctx ends with the client, the credential it was opened with and the
// server; from then on the connection has socketCloseTimeout left.
type socket struct {
	conn   *ws.Conn
	ctx    context.Context
	end    context.CancelFunc
	reader sync.WaitGroup
}

// upgradeRefusal answers a handshake that is not one, with the texts of the Rust server's library.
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

type hijacked struct {
	http.ResponseWriter
	conn net.Conn
}

func (h *hijacked) Hijack() (conn net.Conn, buf *bufio.ReadWriter, err error) {
	h.conn, buf, err = http.NewResponseController(h.ResponseWriter).Hijack()
	return h.conn, buf, err
}

// serveSocket upgrades the request, runs serve, then closes the connection.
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
	s := &socket{conn: conn, ctx: r.credentialContext(alive), end: end}
	context.AfterFunc(s.ctx, func() { _ = raw.conn.SetDeadline(time.Now().Add(socketCloseTimeout)) })
	serve(s)
	end()
	_ = conn.Close(ws.StatusNoStatusRcvd, "")
	s.reader.Wait()
}

// frames are the client's messages, until the connection ends.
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

// send reports false when the client is gone or does not read.
func (s *socket) send(kind ws.MessageType, data []byte) bool {
	ctx, cancel := context.WithTimeout(context.Background(), socketSendTimeout)
	defer cancel()
	return s.conn.Write(ctx, kind, data) == nil
}

func (s *socket) sendJSON(m proto.Message) bool {
	data, err := proto.Marshal(m)
	if err != nil {
		slog.Error("could not encode a websocket frame", "error", err)
		return false
	}
	return s.send(ws.MessageText, data)
}
