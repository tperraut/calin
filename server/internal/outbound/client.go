package outbound

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/x509roots/fallback/bundle"
)

type Config struct {
	MaxIdleConnsPerHost int
	Timeout             time.Duration
	MaxBytes            int64
	LoopbackHTTP        bool
	HTTPProbe           bool
	AllowAddress        func(netip.Addr) bool
}

type Deadline time.Duration

func (d Deadline) Error() string { return fmt.Sprintf("no answer within %s", time.Duration(d)) }

type TooLarge int64

func (n TooLarge) Error() string {
	return fmt.Sprintf("the response is larger than %d bytes", int64(n))
}

type Client struct {
	config    Config
	transport *http.Transport
}

type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

var roots = sync.OnceValue(func() *x509.CertPool {
	p := x509.NewCertPool()
	for c := range bundle.Roots() {
		cert, err := x509.ParseCertificate(c.Certificate)
		if err != nil {
			panic(err)
		}
		if c.Constraint == nil {
			p.AddCert(cert)
		} else {
			p.AddCertWithConstraint(cert, c.Constraint)
		}
	}
	return p
})

func addressFilter(allow func(netip.Addr) bool) func(context.Context, string, string, syscall.RawConn) error {
	return func(_ context.Context, _, addr string, _ syscall.RawConn) error {
		a, err := netip.ParseAddrPort(addr)
		if err != nil || !allow(a.Addr().Unmap()) {
			return errors.New("address refused")
		}
		return nil
	}
}

func New(cfg Config) *Client {
	d := net.Dialer{Timeout: min(5*time.Second, cfg.Timeout)}
	if cfg.AllowAddress != nil {
		d.ControlContext = addressFilter(cfg.AllowAddress)
	}
	return &Client{
		cfg,
		&http.Transport{
			DialContext:            d.DialContext,
			MaxResponseHeaderBytes: 8192 + 4096*100, // hyper HTTP/1 DEFAULT_MAX_BUFFER_SIZE
			DisableCompression:     true,
			DisableKeepAlives:      cfg.MaxIdleConnsPerHost <= 0,
			MaxIdleConnsPerHost:    cfg.MaxIdleConnsPerHost,
			IdleConnTimeout:        time.Minute,
			TLSHandshakeTimeout:    cfg.Timeout,
			TLSClientConfig:        &tls.Config{RootCAs: roots(), MinVersion: tls.VersionTLS12},
		},
	}
}

func (c *Client) CloseIdleConnections() { c.transport.CloseIdleConnections() }

func CheckScheme(u *url.URL, loopback bool) error {
	host := u.Hostname()
	if host == "" {
		return errors.New("has no host")
	}
	if u.Scheme == "https" ||
		loopback && u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1") && u.Port() != "" &&
			u.Port() != "80" {
		return nil
	}
	return errors.New("must be an https URL")
}

func (c *Client) Do(req *http.Request) (Response, error) {
	return c.do(req, false)
}

func (c *Client) DoPrefix(req *http.Request) (Response, error) { return c.do(req, true) }

func (c *Client) do(req *http.Request, prefix bool) (Response, error) {
	if err := CheckScheme(req.URL, c.config.LoopbackHTTP); err != nil && !(c.config.HTTPProbe && req.Method == "GET" && req.URL.Scheme == "http" && req.URL.Hostname() != "") {
		return Response{}, fmt.Errorf("the URL %w", err)
	}
	if req.URL.Fragment != "" {
		return Response{}, errors.New("the URL must not have a fragment")
	}
	ctx, cancel := context.WithTimeout(req.Context(), c.config.Timeout)
	defer cancel()
	r, err := c.exchange(req.WithContext(ctx), prefix)
	if (!prefix || r.Status == 0) && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return Response{}, Deadline(c.config.Timeout)
	}
	return r, err
}

func (c *Client) exchange(req *http.Request, prefix bool) (Response, error) {
	resp, err := c.transport.RoundTrip(req)
	if err != nil {
		return Response{}, err
	}
	defer resp.Body.Close()
	limit := c.config.MaxBytes
	if prefix {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, limit))
		return Response{resp.StatusCode, resp.Header, body}, nil
	}
	if resp.ContentLength <= limit {
		body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if int64(len(body)) <= limit {
			return Response{resp.StatusCode, resp.Header, body}, err
		}
	}
	return Response{}, TooLarge(limit)
}
