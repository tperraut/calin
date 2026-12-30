package update

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"sync/atomic"
	"syscall"

	"calin/internal/proto"
	"calin/internal/text"
)

// envHandover is what a process leaves for the one it becomes. No setting: it is taken out of the
// environment at once.
const envHandover = "CALIN_UPDATE_HANDOVER"

const maxReason = 1000

type handover struct {
	From string `json:"from"`
	To   string `json:"to"`

	// Failed is why To did not start: From was put back.
	Failed string `json:"failed"`
}

// Arrival is how this process came to run: started by somebody, as the new version of an update,
// or as the previous version put back.
type Arrival struct {
	binary Binary
	left   handover
	trial  atomic.Bool
}

// Arrive reads what the process before this one left, once.
func Arrive(version string, binary Binary) *Arrival {
	a := &Arrival{binary: binary}
	raw, ok := os.LookupEnv(envHandover)
	_ = os.Unsetenv(envHandover)
	var left handover
	if !ok || json.Unmarshal([]byte(raw), &left) != nil {
		return a
	}
	switch {
	case left.Failed == "" && left.To == version:
		a.left = left
		a.trial.Store(true)
	case left.Failed != "" && left.From == version:
		a.left = left
	}
	return a
}

// OnTrial is true from the start of a new version until it listens.
func (a *Arrival) OnTrial() bool { return a.trial.Load() }

// Listening ends the trial: this version stays.
func (a *Arrival) Listening() { a.trial.Store(false) }

func (a *Arrival) failure() *proto.UpdateFailure {
	if a.left.Failed == "" {
		return nil
	}
	return &proto.UpdateFailure{Version: a.left.To, Message: a.left.Failed, WentBack: true}
}

// GoBack puts the previous version back and becomes it, when this one is on trial. It returns when
// it is not, or when that failed.
func (a *Arrival) GoBack(reason string) error {
	if !a.trial.CompareAndSwap(true, false) {
		return nil
	}
	return a.binary.goBack(a.left, reason)
}

func (b Binary) goBack(left handover, reason string) error {
	if b.err != nil {
		return fmt.Errorf("cannot go back to version %s: %w", left.From, b.err)
	}
	if err := b.rename(b.previous()); err != nil {
		return fmt.Errorf("cannot go back to version %s: %w", left.From, err)
	}
	left.Failed = text.LogSafe(reason, maxReason)
	if left.Failed == "" {
		left.Failed = "it ended before it listened"
	}
	return b.become(left)
}

// become replaces this process by what is at the binary's path now: same process id, arguments,
// environment and terminal. It returns only when that failed.
func (b Binary) become(left handover) error {
	data, err := json.Marshal(left)
	if err != nil {
		return err
	}
	env := append(os.Environ(), envHandover+"="+string(data))
	return fmt.Errorf("cannot start %s: %w", b.path, syscall.Exec(b.path, os.Args, env))
}
