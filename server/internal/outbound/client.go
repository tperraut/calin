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

const maxRedirects = 5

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
	if err := c.check(req); err != nil {
		return Response{}, err
	}
	ctx, cancel := context.WithTimeout(req.Context(), c.config.Timeout)
	defer cancel()
	r, err := c.exchange(req.WithContext(ctx), prefix)
	if (!prefix || r.Status == 0) && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return Response{}, Deadline(c.config.Timeout)
	}
	return r, err
}

func (c *Client) check(req *http.Request) error {
	if err := CheckScheme(req.URL, c.config.LoopbackHTTP); err != nil && !(c.config.HTTPProbe && req.Method == "GET" && req.URL.Scheme == "http" && req.URL.Hostname() != "") {
		return fmt.Errorf("the URL %w", err)
	}
	if req.URL.Fragment != "" {
		return errors.New("the URL must not have a fragment")
	}
	return nil
}

// Save writes the body of a 200 answer to w as it arrives, and gives the status. It follows
// redirects, each under the same rules as the first URL.
func (c *Client) Save(req *http.Request, w io.Writer) (int, error) {
	ctx, cancel := context.WithTimeout(req.Context(), c.config.Timeout)
	defer cancel()
	status, err := c.save(req.WithContext(ctx), w)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return 0, Deadline(c.config.Timeout)
	}
	return status, err
}

func (c *Client) save(req *http.Request, w io.Writer) (int, error) {
	for range maxRedirects + 1 {
		if err := c.check(req); err != nil {
			return 0, err
		}
		resp, err := c.transport.RoundTrip(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			n, err := io.Copy(w, io.LimitReader(resp.Body, c.config.MaxBytes+1))
			if n > c.config.MaxBytes {
				return 0, TooLarge(c.config.MaxBytes)
			}
			return resp.StatusCode, err
		}
		if resp.StatusCode < 300 || resp.StatusCode >= 400 {
			return resp.StatusCode, nil
		}
		next, err := resp.Location()
		if err != nil {
			return 0, err
		}
		next.Fragment = ""
		req = req.Clone(req.Context())
		req.URL, req.Host = next, ""
	}
	return 0, errors.New("too many redirects")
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
