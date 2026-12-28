package server

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"calin/internal/auth"
	"calin/internal/proto"
)

var free = netip.MustParseAddrPort("127.0.0.1:0")

func startServer(t *testing.T, a *App) (string, func()) {
	t.Helper()
	srv, err := Bind(free, a)
	check(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	stopped := false
	stop := func() {
		t.Helper()
		if !stopped {
			stopped = true
			cancel()
			select {
			case err := <-done:
				check(t, err)
			case <-time.After(5 * time.Second):
				t.Fatal("shutdown timed out")
			}
		}
	}
	t.Cleanup(stop)
	return srv.LocalAddr().String(), stop
}
func exchange(t *testing.T, address, target, host string, headers ...string) *http.Response {
	t.Helper()
	return exchangeMethod(t, address, "GET", target, host, headers...)
}

func exchangeMethod(t *testing.T, address, method, target, host string, headers ...string) *http.Response {
	t.Helper()
	conn, err := net.DialTimeout("tcp", address, time.Second)
	check(t, err)
	defer conn.Close()
	check(t, conn.SetDeadline(time.Now().Add(4*time.Second)))
	_, err = fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n%s\r\n", method, target, host, strings.Join(headers, ""))
	check(t, err)
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	check(t, err)
	defer res.Body.Close()
	_, err = io.Copy(io.Discard, res.Body)
	check(t, err)
	return res
}
func TestPrivateListeners(t *testing.T) {
	ln, err := net.Listen("tcp", "[::1]:0")
	check(t, err)
	private := ln.Addr().String()
	c := config(t, environment{auth.EnvPrivateURLs: "http://" + private})
	var endpoint string
	c.SetToolEndpoint = func(s string) { endpoint = s }
	a := open(t, c)
	status := func() proto.PrivateNetworkStatus {
		return *read[proto.Health](t, call(a, "GET", "/api/v1/health", ""), 200).PrivateNetwork
	}
	before := status()
	equal(t, len(before.Origins), 1)
	equal(t, before.Origins[0], "http://"+private)
	equal(t, before.Listeners[0], proto.PrivateListener{Address: private})
	probe, err := net.Listen("tcp", free.String())
	check(t, err)
	mainAddr := probe.Addr().(*net.TCPAddr).AddrPort()
	check(t, probe.Close())
	if _, err := Bind(mainAddr, a); err == nil || !strings.Contains(err.Error(), "private address") {
		t.Fatal("port conflict did not stop startup")
	}
	probe, err = net.Listen("tcp", mainAddr.String())
	check(t, err)
	check(t, probe.Close())
	equal(t, status().Listeners[0].Listening, false)
	check(t, ln.Close())
	main, stop := startServer(t, a)
	equal(t, endpoint, "http://"+main+apiRoot+"/mcp")
	equal(t, status().Listeners[0].Listening, true)
	equal(t, exchange(t, private, "/", main).StatusCode, 403)
	equal(t, exchangeMethod(t, private, "OPTIONS", "*", main).StatusCode, 403)
	equal(t, exchange(t, private, "/", private).StatusCode, 200)
	equal(t, exchange(t, private, "/api/v1/me", private).StatusCode, 403)
	first := pair(t, a, main, "")
	visitor := pair(t, a, private, issueCode(t, a, first))
	equal(t, exchange(t, private, "/api/v1/me", private, "Cookie: "+visitor[5]+"\r\n", proto.BrowserKeyHeader+": "+visitor[7]+"\r\n").StatusCode, 200)
	equal(t, exchange(t, main, "/api/v1/me", main).StatusCode, 200)
	stop()
	for _, addr := range []string{main, private} {
		l, err := net.Listen("tcp", addr)
		check(t, err)
		check(t, l.Close())
	}
}
func TestUnavailable(t *testing.T) {
	addr := netip.MustParseAddrPort("192.0.2.1:0")
	l, err := bindPrivate(addr)
	check(t, err)
	if l != nil {
		l.Close()
		t.Fatal("unexpected interface")
	}
	if _, err := Bind(addr, open(t, config(t, nil))); err == nil {
		t.Fatal("non-loopback main address accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if awaitPrivate(ctx, addr) != nil {
		t.Fatal("bound after cancellation")
	}
}
func TestTransport(t *testing.T) {
	a := open(t, config(t, nil))
	main, _ := startServer(t, a)
	options := exchangeMethod(t, main, "OPTIONS", "*", main)
	equal(t, options.StatusCode, 405)
	equal(t, options.Header.Get("Allow"), "GET, HEAD")
	equal(t, options.Header.Get("X-Frame-Options"), "DENY")
	for path, want := range map[string]int{"/api/v1/me": 200, "/api//v1/me": 404, "//api/v1/me": 200, "/api/v1/../me": 404, "/api/v1%2Fme": 404, "/api/v1/me/": 404, "/API/v1/me": 200} {
		res := exchange(t, main, path, main)
		equal(t, res.StatusCode, want)
		equal(t, res.Header.Get("Location"), "")
		equal(t, res.Header.Get("X-Frame-Options"), "DENY")
	}
	equal(t, exchange(t, main, "/", main, strings.Repeat("X: 1\r\n", 98)).StatusCode, 200)
	equal(t, exchange(t, main, "/", main, strings.Repeat("X: 1\r\n", 99)).StatusCode, 431)
}
func TestShutdownFlush(t *testing.T) {
	c := config(t, publicEnv())
	var endpoint string
	c.SetToolEndpoint = func(url string) { endpoint = url }
	a := open(t, c)
	cookie := session(t, a, "alice@example.com")
	main, stop := startServer(t, a)
	equal(t, endpoint, "http://"+main+"/api/v1/mcp")
	c.Clock.(*auth.ManualClock).Advance(7)
	equal(t, exchange(t, main, "/api/v1/me", main, "Cookie: "+cookie+"\r\n").StatusCode, 200)
	id, err := auth.Email("alice@example.com")
	check(t, err)
	last := func() uint64 { return open(t, c).store.ListSessions(id)[0].LastUsed }
	equal(t, last(), c.Clock.Now()-7)
	stop()
	equal(t, last(), c.Clock.Now())
}

func TestPublicMainAddress(t *testing.T) {
	srv, err := Bind(netip.MustParseAddrPort("0.0.0.0:0"), open(t, config(t, nil)))
	if srv != nil {
		srv.main.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatal("public main bind was not refused")
	}
}

func TestUnavailableListenerStatus(t *testing.T) {
	a := open(t, config(t, privateEnv()))
	a.listeners[0].addr = netip.MustParseAddrPort("192.0.2.1:0")
	_, stop := startServer(t, a)
	defer stop()
	equal(t, a.privateStatus().Listeners[0].Listening, false)
}
