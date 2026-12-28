package git

import (
	"context"
	"testing"
	"time"
)

func TestTimeoutSaysItsLimitInWholeSecondsOrElseInMilliseconds(t *testing.T) {
	for limit, said := range map[time.Duration]string{
		30 * time.Second:        "30 seconds",
		time.Second:             "1 seconds",
		1500 * time.Millisecond: "1500 ms",
		400 * time.Millisecond:  "400 ms",
		0:                       "0 ms",
	} {
		equal(t, howLong(limit), said, limit)
	}
}

func TestCancelledCallSaysSo(t *testing.T) {
	t.Parallel()
	repo := newSandbox(t).repo("repo")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := HeadCommit(ctx, repo)
	equal(t, fails[*IOError](t, err).Err, context.Canceled)
}
