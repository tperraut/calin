package git

import (
	"context"
	"time"
)

// operation is the context of work that changes something. It does not end with the caller's: a
// git killed halfway leaves a lock, a stash not put back, a worktree half made or half deleted.
// [writeGit], [GitHub.send] and [resolved.removeFolder] take nothing else, so a new change cannot
// be written without one.
type operation struct{ context.Context }

// begin refuses a caller that has already given up. After it, only a limit ends the operation.
func begin(ctx context.Context) (operation, error) {
	if err := ctx.Err(); err != nil {
		return operation{}, &IOError{"nothing was started", err}
	}
	return operation{context.WithoutCancel(ctx)}, nil
}

func (o operation) within(limit time.Duration) (operation, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(o.Context, limit)
	return operation{ctx}, cancel
}
