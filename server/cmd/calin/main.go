// Command calin is the server of Calin.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"calin/internal/server"
	"calin/internal/update"
)

var version = server.Version

func main() {
	arrival := update.Arrive(server.Version, update.Running())
	os.Exit(calin(context.Background(), arrival, os.Args[1:], os.Stdout, os.Stderr))
}

func calin(ctx context.Context, arrival *update.Arrival, args []string, stdout, stderr io.Writer) int {
	defer func() {
		if !arrival.OnTrial() {
			return
		}
		if panicked := recover(); panicked != nil {
			_, _ = fmt.Fprintf(stderr, "panic: %v\n\n%s", panicked, debug.Stack())
			goBack(arrival, fmt.Sprintf("panic: %v", panicked), stderr)
			os.Exit(2)
		}
	}()
	inv, stopped := parse(args)
	if stopped != nil {
		_, _ = io.WriteString(stdout, stopped.stdout)
		_, _ = io.WriteString(stderr, stopped.stderr)
		if stopped.code != 0 {
			goBack(arrival, stopped.stderr, stderr)
		}
		return stopped.code
	}
	inv.arrival = arrival
	initLogging(stderr)
	if err := inv.command.action(ctx, inv, stdout); err != nil {
		_, _ = fmt.Fprintf(stderr, "Error: %s\n", describe(err))
		goBack(arrival, err.Error(), stderr)
		return 1
	}
	return 0
}

// goBack does not return when this process is a new version that never listened, unless the
// previous one cannot be started either.
func goBack(arrival *update.Arrival, reason string, stderr io.Writer) {
	if err := arrival.GoBack(reason); err != nil {
		_, _ = fmt.Fprintf(stderr, "Error: %s\n", err)
	}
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

func describe(err error) string {
	if with, ok := errors.AsType[caused](err); ok {
		return with.message + "\n\nCaused by:\n    " + with.cause.Error()
	}
	return err.Error()
}
