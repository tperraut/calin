package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"calin/internal/proto"
)

type privateListener struct {
	addr netip.AddrPort
	up   atomic.Bool
}

func (a *App) privateStatus() *proto.PrivateNetworkStatus {
	if a.private == nil {
		return nil
	}
	status := new(proto.PrivateNetworkStatus)
	for _, origin := range a.private.Origins {
		status.Origins = append(status.Origins, origin.Origin)
	}
	for _, l := range a.listeners {
		status.Listeners = append(status.Listeners, proto.PrivateListener{Address: l.addr.String(), Listening: l.up.Load()})
	}
	return status
}

type Server struct {
	app     *App
	main    net.Listener
	private []net.Listener
}

func Bind(addr netip.AddrPort, a *App) (*Server, error) {
	if !addr.Addr().IsLoopback() {
		return nil, errors.New("the main address must be loopback")
	}
	main, err := net.Listen("tcp", addr.String())
	if err != nil {
		return nil, err
	}
	s := &Server{app: a, main: main}
	for _, private := range a.listeners {
		l, err := bindPrivate(private.addr)
		if err != nil {
			main.Close()
			for i, prev := range s.private {
				if prev != nil {
					prev.Close()
					a.listeners[i].up.Store(false)
				}
			}
			return nil, err
		}
		s.private = append(s.private, l)
		private.up.Store(l != nil)
	}
	if a.manager != nil {
		a.manager.SetToolEndpoint("http://" + main.Addr().String() + apiRoot + "/mcp")
	}
	a.updates.Listening()
	return s, nil
}

func (s *Server) LocalAddr() netip.AddrPort { return s.main.Addr().(*net.TCPAddr).AddrPort() }

func bindPrivate(addr netip.AddrPort) (net.Listener, error) {
	l, err := net.Listen("tcp", addr.String())
	if errors.Is(err, syscall.EADDRNOTAVAIL) {
		slog.Warn("the private address is on no interface yet; Calin serves loopback and will retry", "address", addr)
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot listen on the private address %s: %w", addr, err)
	}
	return l, nil
}

func awaitPrivate(ctx context.Context, addr netip.AddrPort) net.Listener {
	for tries := 0; ; tries++ {
		delay := 5 * time.Second
		if tries >= 6 {
			delay = 30 * time.Second
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		l, err := net.Listen("tcp", addr.String())
		if err == nil {
			return l
		}
		if !errors.Is(err, syscall.EADDRNOTAVAIL) {
			slog.Warn("cannot listen on the private address yet", "address", addr, "error", err)
		}
	}
}

func serveUntil(ctx context.Context, l net.Listener, h http.Handler) error {
	srv := http.Server{
		Handler:                      h,
		DisableGeneralOptionsHandler: true,
		// hyper 1.13 defaults. net/http adds 4096 bytes in initialReadLimitSize.
		MaxHeaderBytes: 8192 + 4096*100 - 4096, MaxHeaderValueCount: 100,
		ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second,
		ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelError),
	}
	drained := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() { drained <- srv.Shutdown(context.Background()) })
	err := srv.Serve(l)
	if !stop() {
		return <-drained
	}
	return errors.Join(err, srv.Shutdown(context.Background()))
}

func (s *Server) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(ctx, s.app.shutdown)
	defer stop()
	s.app.notify()
	var private sync.WaitGroup
	for i, l := range s.private {
		p := s.app.listeners[i]
		private.Go(func() {
			if l == nil {
				l = awaitPrivate(ctx, p.addr)
				if l == nil {
					return
				}
				p.up.Store(true)
			}
			slog.Info("listening on the private address", "address", p.addr)
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.app.serve(w, r, true) })
			if err := serveUntil(ctx, l, handler); err != nil {
				p.up.Store(false)
				slog.Error("the private address stopped serving", "address", p.addr, "error", err)
			}
		})
	}
	err := serveUntil(ctx, s.main, s.app)
	cancel()
	private.Wait()
	return errors.Join(err, s.app.Close())
}
func (a *App) Close() error {
	a.shutdown()
	a.updates.Close()
	a.sockets.Wait()
	a.cloud.cancel()
	a.cloud.pending.Wait()
	if a.push == nil {
		return a.browsers.Flush()
	}
	a.push.pending.Wait()
	a.push.sender.Close()
	return errors.Join(a.push.store.Flush(), a.store.Flush())
}
