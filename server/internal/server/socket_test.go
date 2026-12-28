package server

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"calin/internal/auth"
	"calin/internal/core"
	"calin/internal/proto"

	ws "github.com/coder/websocket"
)

const patience = 20 * time.Second

type served struct {
	*managed
	addr string
	stop func()
}

func serve(t *testing.T, with managedOptions) *served {
	t.Helper()
	m := manage(t, with)
	addr, stop := startServer(t, m.App)
	return &served{m, addr, stop}
}

type peer struct {
	t *testing.T
	*ws.Conn
	header http.Header
}

func dialWithSmallReadBuffer(ctx context.Context, network, addr string) (net.Conn, error) {
	conn, err := new(net.Dialer).DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return conn, conn.(*net.TCPConn).SetReadBuffer(64 << 10)
}

func dial(t *testing.T, addr, path string, headers ...string) (*peer, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), patience)
	defer cancel()
	options := ws.DialOptions{HTTPHeader: http.Header{}, HTTPClient: &http.Client{Transport: &http.Transport{DialContext: dialWithSmallReadBuffer}}}
	for i := 0; i < len(headers); i += 2 {
		if headers[i] == "Sec-WebSocket-Protocol" {
			options.Subprotocols = strings.Split(headers[i+1], ", ")
			continue
		}
		options.HTTPHeader.Add(headers[i], headers[i+1])
	}
	conn, res, err := ws.Dial(ctx, "ws://"+addr+apiRoot+path, &options)
	if res == nil {
		t.Fatal(err)
	}
	if err != nil {
		return nil, res.StatusCode
	}
	conn.SetReadLimit(-1)
	t.Cleanup(func() { conn.CloseNow() })
	return &peer{t, conn, res.Header}, res.StatusCode
}

func (m *managed) credentials() []string {
	return []string{"Cookie", m.browser[5], "Sec-WebSocket-Protocol", proto.SocketProtocol + ", " + proto.SocketKeyPrefix + m.browser[7]}
}

func (s *served) connect(path string) *peer {
	s.t.Helper()
	p, code := dial(s.t, s.addr, path, s.credentials()...)
	equal(s.t, code, 101)
	return p
}

func (p *peer) read() (ws.MessageType, []byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	kind, data, err := p.Read(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		p.t.Helper()
		p.t.Fatal("no frame arrived")
	}
	return kind, data, err
}

func (p *peer) write(kind ws.MessageType, data string) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	check(p.t, p.Write(ctx, kind, []byte(data)))
}

func (p *peer) send(m proto.Message) {
	p.t.Helper()
	data, err := proto.Marshal(m)
	check(p.t, err)
	p.write(ws.MessageText, string(data))
}

func (p *peer) gone() {
	p.t.Helper()
	for {
		if _, _, err := p.read(); err != nil {
			equal(p.t, ws.CloseStatus(err), ws.StatusNoStatusRcvd)
			return
		}
	}
}

func upgradeHeaders(key string) []string {
	return []string{"Connection", "Upgrade", "Upgrade", "websocket", "Sec-WebSocket-Version", "13", "Sec-WebSocket-Key", key}
}

const handshakeKey = "dGhlIHNhbXBsZSBub25jZQ=="

func TestRefusedHandshake(t *testing.T) {
	m := manage(t, managedOptions{})
	swap := func(name string, values ...string) []string {
		var headers []string
		for i, all := 0, upgradeHeaders(handshakeKey); i < len(all); i += 2 {
			if all[i] != name {
				headers = append(headers, all[i], all[i+1])
			}
		}
		for _, value := range values {
			headers = append(headers, name, value)
		}
		return headers
	}
	for _, tc := range []struct {
		headers []string
		text    string
	}{
		{nil, "Connection header did not include 'upgrade'"},
		{swap("Connection", "keep-alive"), "Connection header did not include 'upgrade'"},
		{swap("Upgrade"), "`Upgrade` header did not include 'websocket'"},
		{swap("Upgrade", "h2c"), "`Upgrade` header did not include 'websocket'"},
		{swap("Upgrade", "h2c", "websocket"), "`Upgrade` header did not include 'websocket'"},
		{swap("Sec-WebSocket-Version", "12"), "`Sec-WebSocket-Version` header did not include '13'"},
		{swap("Sec-WebSocket-Key"), "`Sec-WebSocket-Key` header missing"},
		{swap("Sec-WebSocket-Key", "short"), "`Sec-WebSocket-Key` header is not a key"},
	} {
		w := m.call("GET", "/ws", "", tc.headers...)
		status(t, w, 400)
		equal(t, read[proto.ApiError](t, w, 400).Error, tc.text)
	}
	status(t, m.call("HEAD", "/ws", "", upgradeHeaders(handshakeKey)...), 400)
	status(t, call(m, "GET", apiRoot+"/ws", "", upgradeHeaders(handshakeKey)...), 403)
}

func TestSocketOrigin(t *testing.T) {
	s := serve(t, managedOptions{})
	paired := s.credentials()
	p, code := dial(t, s.addr, "/ws", append(paired, "Origin", "http://localhost:5173")...)
	equal(t, code, 101)
	equal(t, p.Subprotocol(), proto.SocketProtocol)
	equal(t, p.header.Get("Sec-WebSocket-Extensions"), "")
	p.send(&proto.ClientPing{})
	p.wants(&proto.ServerPong{})
	for _, headers := range [][]string{
		append(paired, "Origin", "https://evil.example"),
		append(paired, "Origin", "https://evil.example", "Origin", "http://"+s.addr),
		append(paired, "Origin", "null"),
		{"Origin", "http://localhost:5173"},
	} {
		if _, code := dial(t, s.addr, "/ws", headers...); code != 403 {
			t.Errorf("HTTP %d with %q", code, headers[len(headers)-2:])
		}
	}
	request := "GET " + apiRoot + "/ws HTTP/1.1\r\nHost: " + s.addr + "\r\nOrigin: https://evil.example\r\nCookie: " + s.browser[5] +
		"\r\n" + proto.BrowserKeyHeader + ": " + s.browser[7] +
		"\r\nConnection: Upgrade, close\r\nUpgrade: h2c\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + handshakeKey + "\r\n\r\n"
	answer := rawAnswer(t, s.addr, request)
	equal(t, strings.HasPrefix(answer, "HTTP/1.1 400 "), true)
}

func TestPrivateSockets(t *testing.T) {
	probe, err := net.Listen("tcp", "[::1]:0")
	check(t, err)
	private := probe.Addr().String()
	check(t, probe.Close())
	s := serve(t, managedOptions{app: func(c *Config) { c.Lookup = environment{auth.EnvPrivateURLs: "http://" + private}.lookup }})
	loopback := s.browser
	s.browser = pair(t, s.App, private, issueCode(t, s.App, loopback))
	paired := s.credentials()
	for _, path := range []string{"/ws", homeTerminals, terminalsOf("x")} {
		for _, headers := range [][]string{
			{"Origin", "http://" + private},
			append(paired, "Origin", "http://"+s.addr),
			append(paired, "Origin", "http://localhost:5173"),
		} {
			if _, code := dial(t, private, path, headers...); code != 403 {
				t.Errorf("%s with %q: HTTP %d", path, headers[len(headers)-2:], code)
			}
		}
	}
	p, code := dial(t, private, "/ws", append(paired, "Origin", "http://"+private)...)
	equal(t, code, 101)
	p.send(&proto.ClientPing{})
	p.wants(&proto.ServerPong{})
	s.stop()
	p.gone()
}

func TestSocketHeaders(t *testing.T) {
	s := serve(t, managedOptions{app: func(c *Config) { c.Lookup = publicEnv().lookup }})
	p, code := dial(t, s.addr, "/ws", "Cookie", session(t, s.App, "alice@example.com"))
	equal(t, code, 101)
	equal(t, p.header.Get("X-Content-Type-Options"), "nosniff")
	equal(t, p.header.Get("X-Frame-Options"), "DENY")
	equal(t, p.header.Get("Strict-Transport-Security"), "max-age=31536000")
	equal(t, p.header.Get("Cache-Control"), "no-store")
	equal(t, p.header.Get("Content-Security-Policy") != "", true)
	equal(t, p.header.Get("Sec-WebSocket-Protocol"), "")
}

func TestShutdownWithSilentClient(t *testing.T) {
	s := serve(t, managedOptions{})
	conn, err := net.Dial("tcp", s.addr)
	check(t, err)
	defer conn.Close()
	check(t, conn.SetDeadline(time.Now().Add(patience)))
	_, err = io.WriteString(conn, "GET "+apiRoot+"/ws HTTP/1.1\r\nHost: "+s.addr+"\r\nCookie: "+s.browser[5]+"\r\n"+proto.BrowserKeyHeader+": "+s.browser[7]+
		"\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: "+handshakeKey+"\r\n\r\n")
	check(t, err)
	_, err = io.ReadAtLeast(conn, make([]byte, 4096), len("HTTP/1.1 101 "))
	check(t, err)
	s.stop()
	rest, err := io.ReadAll(conn)
	check(t, err)
	// An empty close frame, RFC 6455 section 5.5.1.
	equal(t, strings.HasSuffix(string(rest), "\x88\x00"), true)
}

func TestASubscriptionThatFailsInsideDoesNotSayWhy(t *testing.T) {
	c := eventClient{out: make(chan proto.ServerMsg, 1)}
	c.refuse(t.Context(), "session:example", &core.Error{Kind: core.Closed, Message: "store closed"})
	equal(t, (<-c.out).(*proto.ServerError).Message, "could not subscribe to session:example")
}

type writes struct {
	net.Conn
	all []string
}

func (w *writes) Write(p []byte) (int, error) {
	w.all = append(w.all, string(p))
	return len(p), nil
}

func TestFramesThatFollowEachOtherShareAWrite(t *testing.T) {
	var sent writes
	conn := &batchedConn{Conn: &sent}
	big := strings.Repeat("x", socketBatchSize)
	for _, frame := range []struct {
		data string
		more bool
	}{{"alone", false}, {"a", true}, {"b", true}, {"c", false}, {"d", true}, {big, true}, {"e", false}} {
		conn.more.Store(frame.more)
		_, err := conn.Write([]byte(frame.data))
		check(t, err)
	}
	same(t, sent.all, []string{"alone", "abc", "d" + big, "e"})
}

func TestTheCloseFrameNeverWaits(t *testing.T) {
	ctx, end := context.WithCancel(t.Context())
	end()
	c := &eventClient{socket: &socket{ctx: ctx, raw: &batchedConn{}}}
	c.raw.more.Store(true)
	c.write()
	equal(t, c.raw.more.Load(), false)
}
