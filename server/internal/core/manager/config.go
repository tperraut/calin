package manager

import (
	"context"
	"time"

	"calin/internal/containers"
	"calin/internal/core"
)

// Config is what a manager can be told to do differently. Every value of DefaultConfig works;
// tests shorten the waits.
type Config struct {
	CheckOutput bool
	// SetupLimit is how long the setup command of a new worktree may run before it is stopped and
	// counted as failed.
	SetupLimit time.Duration
	// IdleHandoff starts a fresh conversation after idle time; nil leaves it to the settings.
	IdleHandoff *IdleHandoff
	// CleanLimit is how long a repo's clean command may run when its task is archived before it is
	// killed with what it started.
	CleanLimit time.Duration
	// GHBin is the GitHub CLI that reads and changes pull requests: a name looked up on PATH, or a
	// path. Never run in dry run.
	GHBin string
	// GHTimeout is how long one invocation of it may take before it is killed.
	GHTimeout time.Duration
	// PullRequestPoll is how often GitHub is looked at: what could not be read when a turn ended, then
	// the rest of its state; 0 never does.
	PullRequestPoll time.Duration
	// Clock tells the time for usage ranges, limits and automations.
	Clock core.Clock
	// TimeZone is where usage days begin and what automation schedules mean.
	TimeZone *time.Location
	// TriggerPoll is how often issue and pull request triggers ask GitHub.
	TriggerPoll time.Duration
	// Automations runs automations in the background.
	Automations bool
	// CommitTimeout is how long a commit Calin makes (at a workflow's `commit` node) may take before
	// git and its hooks are killed.
	CommitTimeout time.Duration
	// PushTimeout is how long fetching a branch of `origin`, or deleting one there, may take before git
	// and what it started are killed.
	PushTimeout time.Duration
	// ClaudeDir is Claude Code's configuration folder, where its agents, skills and commands are
	// read from (`GET /catalog`). Empty reads none: tests never look at the real one.
	ClaudeDir string
	// AutoResume says when a session that waits on a usage limit continues by itself.
	AutoResume AutoResumeTiming
	// HomePullPoll is how often to check whether the home repo is due for a pull; 0 never does.
	HomePullPoll time.Duration
	// HomePullLimit is how long a pull of the home repo may take before git is killed.
	HomePullLimit time.Duration
	// Containers are the container engines of this machine. The default has none: dry run and tests
	// never look at the real ones.
	Containers ContainerEngines
	// InterruptGrace is how long an interrupted turn may take to end before the agent is restarted
	// on its conversation: a tool call the CLI cannot cut short must not keep the session
	// `running` for good.
	InterruptGrace time.Duration
}

// ContainerEngines lists, reads again and removes the containers agents labelled with their session.
// List never fails and never takes long; the errors of the others are written for the user.
type ContainerEngines interface {
	List(ctx context.Context) []containers.Container
	Get(ctx context.Context, engine, id string) (containers.Container, error)
	Remove(ctx context.Context, engine, id string) error
}

// IdleHandoff says when a lead that rested for long starts over on a checkpoint.
type IdleHandoff struct {
	ObserveOnly bool
	MinIdle     time.Duration
	MinTokens   uint64
}

func DefaultIdleHandoff() IdleHandoff {
	return IdleHandoff{ObserveOnly: true, MinIdle: time.Hour, MinTokens: 100_000}
}

func DefaultConfig() Config {
	return Config{
		SetupLimit:      10 * time.Minute,
		CleanLimit:      5 * time.Minute,
		GHBin:           "gh",
		GHTimeout:       time.Minute,
		PullRequestPoll: time.Minute,
		Clock:           core.SystemClock{},
		TimeZone:        time.Local,
		TriggerPoll:     5 * time.Minute,
		Automations:     true,
		CommitTimeout:   2 * time.Minute,
		PushTimeout:     5 * time.Minute,
		AutoResume:      defaultAutoResumeTiming(),
		HomePullPoll:    15 * time.Second,
		HomePullLimit:   2 * time.Minute,
		InterruptGrace:  15 * time.Second,
		Containers:      containers.New(),
	}
}
