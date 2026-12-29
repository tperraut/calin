package install

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"os/exec"
	"sync/atomic"
	"syscall"
	"time"

	"calin/internal/outbound"
	"calin/internal/process"
	"calin/internal/text"
)

type CommandOutput struct {
	Code           *int
	Stdout, Stderr string
}
type HTTPResponse struct {
	Status int
	Body   []byte
}
type FileInfo struct{ Mode, UID uint32 }

var (
	ErrNotFound       = errors.New("not found")
	ErrCommandTimeout = errors.New("did not finish in time")
	ErrConnect        = errors.New("could not connect")
	ErrTLS            = errors.New("TLS failed")
	ErrHTTPTimeout    = errors.New("no answer in time")
)

type Probes interface {
	Run(ctx context.Context, program string, args ...string) (CommandOutput, error)
	Get(ctx context.Context, url string) (HTTPResponse, error)
	Metadata(path string) (FileInfo, error)
	Read(path string) ([]byte, error)
}

type SystemProbes struct{}

func (p SystemProbes) Get(ctx context.Context, url string) (HTTPResponse, error) {
	return p.GetLimited(ctx, url, 256*1024)
}

func (SystemProbes) GetLimited(ctx context.Context, url string, maxBytes int64) (HTTPResponse, error) {
	var failedHandshake atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) { failedHandshake.Store(err != nil) },
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return HTTPResponse{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "calin-install/0.0.1")
	client := outbound.New(outbound.Config{Timeout: 10 * time.Second, MaxBytes: maxBytes, HTTPProbe: true})
	r, err := client.Do(req)
	if err != nil {
		return HTTPResponse{}, classify(err, failedHandshake.Load())
	}
	return HTTPResponse{r.Status, r.Body}, nil
}

func classify(err error, failedHandshake bool) error {
	if _, ok := errors.AsType[outbound.Deadline](err); ok {
		return ErrHTTPTimeout
	}
	if n, ok := errors.AsType[outbound.TooLarge](err); ok {
		return fmt.Errorf("the answer is larger than %d bytes", int64(n))
	}
	op, network := errors.AsType[*net.OpError](err)
	if tlsFailure(err) || network && op.Op == "remote error" {
		return fmt.Errorf("%w: %s", ErrTLS, err)
	}
	if failedHandshake || network && op.Op == "dial" {
		return fmt.Errorf("%w: %s", ErrConnect, err)
	}
	return err
}

func tlsFailure(err error) bool {
	_, badHeader := errors.AsType[tls.RecordHeaderError](err)
	_, badCert := errors.AsType[*tls.CertificateVerificationError](err)
	_, alert := errors.AsType[tls.AlertError](err)
	return badHeader || badCert || alert
}

func (SystemProbes) Run(ctx context.Context, program string, args ...string) (CommandOutput, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.Command(program, args...)
	cmd.Env = process.UserEnviron()
	r, err := process.Run(ctx, cmd, process.Options{LeaveRunning: true})
	if errors.Is(err, context.DeadlineExceeded) {
		return CommandOutput{}, ErrCommandTimeout
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return CommandOutput{}, ErrNotFound
	}
	if err != nil {
		return CommandOutput{}, errors.New(text.OSError(err))
	}
	out := CommandOutput{Stdout: text.Lossy(r.Stdout), Stderr: text.Lossy(r.Stderr)}
	if code, ok := r.Status.Code(); ok {
		out.Code = &code
	}
	return out, nil
}

func (SystemProbes) Metadata(path string) (FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return FileInfo{}, err
	}
	st := info.Sys().(*syscall.Stat_t)
	return FileInfo{uint32(st.Mode) & 07777, st.Uid}, nil
}

func (SystemProbes) Read(path string) ([]byte, error) { return os.ReadFile(path) }
