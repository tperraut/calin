package server

import (
	"context"
	"log/slog"
	"time"

	"calin/internal/proto"
)

func (a *App) updateStatus() proto.UpdateStatus {
	status := a.updates.Status()
	running, err := a.manager.TasksARestartStops(context.Background())
	if err != nil {
		slog.Error("cannot count the tasks a restart stops", "error", err)
	}
	status.RunningTasks = uint32(running)
	return status
}

// WatchUpdates looks for new versions of Calin until ctx is done.
func (a *App) WatchUpdates(ctx context.Context) {
	a.updates.Run(ctx, func() time.Duration {
		return time.Duration(*a.manager.Settings().UpdateCheckMinutes) * time.Minute
	})
}

func (r *request) getUpdate() response {
	status := r.app.updateStatus()
	return ok(&status, nil)
}

func (r *request) checkForUpdate() response {
	if err := r.app.updates.Check(r.Context()); err != nil {
		return coreFailure(err)
	}
	return r.getUpdate()
}

func (r *request) applyUpdate() response {
	body, bad := readJSON[proto.ApplyUpdateRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	if bad := r.redeem(&proto.ConfirmUpdate{Version: body.Version}); bad.code != 0 {
		return bad
	}
	return accepted(r.app.updates.Apply(body.Version))
}
