// Command calin is the Go server of Calin (docs/specs/2026-12-28-go-server.md).
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"calin/internal/server"
)

const version = server.Version

func main() {
	os.Exit(calin(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

func calin(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	inv, stopped := parse(args)
	if stopped != nil {
		_, _ = io.WriteString(stdout, stopped.stdout)
		_, _ = io.WriteString(stderr, stopped.stderr)
		return stopped.code
	}
	initLogging(stderr)
	defaults, err := instanceDefaults()
	if err == nil {
		err = inv.command.action(ctx, inv, defaults, stdout)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "Error: %s\n", describe(err))
		return 1
	}
	return 0
}

func untilStopped(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	// A second signal kills the process.
	context.AfterFunc(ctx, stop)
	return ctx, stop
}

type caused struct {
	message string
	cause   error
}

func (e caused) Error() string { return e.message + ": " + e.cause.Error() }
func (e caused) Unwrap() error { return e.cause }

// describe prints an error and its cause as the Rust binary does.
func describe(err error) string {
	if with, ok := errors.AsType[caused](err); ok {
		return with.message + "\n\nCaused by:\n    " + with.cause.Error()
	}
	return err.Error()
}
