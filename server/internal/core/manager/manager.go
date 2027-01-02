// Package manager runs sessions: it starts their agents, records what they do and hands them what
// they are sent. Each session at work has one driver, a goroutine that alone changes the session;
// everybody else posts commands to it.
package manager

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/automations"
	"calin/internal/core/repos"
	"calin/internal/core/settings"
	"calin/internal/core/store"
	"calin/internal/core/workflows"
	"calin/internal/core/workspace"
	"calin/internal/git"
	"calin/internal/proto"
)

// Manager is safe for concurrent use. Its owner calls Shutdown, then closes the store.
type Manager struct {
	store       *store.Store
	registry    *agents.Registry
	repos       *repos.Registry
	settings    *settings.Store
	workflows   *workflows.Catalog
	automations *automations.Store
	attachments *workspace.AttachmentStore
	sizes       workspace.SizeCache
	disk        diskUse
	config      Config
	github      git.GitHub

	ids    core.IDs
	tokens core.Tokens
	limits core.LimitBoard

	scheduler    *scheduler
	queue        *queue
	drivers      drivers
	background   *background
	messages     inFlight
	trackers     trackers
	autoResumes  timers
	overloads    overloads
	retrying     retrying
	endpoint     toolEndpoint
	githubStatus githubStatus
	budget       githubBudget
	board        *workBoard
	overlay      sampleOverlay
	opened       openedChecks
	downloads    downloads
	githubSlots  chan struct{}
	// worktreeSlots holds one value per read of a session's worktrees.
	worktreeSlots chan struct{}
	terminalOpen  atomic.Pointer[func(string) bool]
	homePull      homePullState
	proposals     sync.Mutex
	links         sync.Mutex
}

// toolEndpoint is where agents reach Calin's tools, without the token: known once the server has
// bound its port. Until then agents start without tools.
type toolEndpoint struct {
	mu   sync.Mutex
	base string
}

func (e *toolEndpoint) set(base string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.base = base
}

func (e *toolEndpoint) get() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.base
}

// Start loads the settings and the repo registry, scans for the repos the home repo declares, and
// settles the sessions that a previous process left in the middle of their work.
func Start(ctx context.Context, s *store.Store, registry *agents.Registry, config Config) (*Manager, error) {
	m := &Manager{
		store:       s,
		registry:    registry,
		repos:       repos.Load(s.Home().ReposPath()),
		settings:    settings.Load(s.Home()),
		workflows:   &workflows.Catalog{},
		automations: automations.Load(s.Home()),
		attachments: workspace.NewAttachmentStore(s.Home()),
		config:      config,
		github:      git.NewGitHub(config.GHBin).WithTimeout(config.GHTimeout),
		drivers:     drivers{live: map[string]*driverHandle{}},
		background:  newBackground(),
		// Nothing missed before the start is made up (integrations spec, section 3).
		scheduler: newScheduler(config.Clock.NowMS()),

		downloads:     downloads{active: map[git.AttachmentID]*download{}, slots: make(chan struct{}, 4)},
		githubSlots:   make(chan struct{}, githubParallel),
		board:         newWorkBoard(),
		worktreeSlots: make(chan struct{}, worktreeReads),
	}
	inEffect := m.settings.Get()
	m.queue = newQueue(maxParallel(inEffect))
	// The repo list must be whole before the first request reads it.
	if err := m.repos.Refresh(ctx, inEffect); err != nil {
		slog.Warn("could not scan for repos; listing the registered ones only", "err", err)
	}
	m.workflows.Reload(inEffect.HomeRepo)
	// Uploads left from before a restart never wait for the next upload to be swept.
	m.attachments.Sweep(time.Now())
	if err := m.recoverOpened(ctx); err != nil {
		m.Shutdown()
		return nil, err
	}
	if err := m.recover(ctx); err != nil {
		m.Shutdown()
		return nil, err
	}
	if err := m.finishArchived(ctx); err != nil {
		m.Shutdown()
		return nil, err
	}
	m.watchDelivered()
	m.watchSilent()
	// After a restart the board is empty: the usage must not wait for an agent to run.
	m.askLimits()
	if config.Automations {
		m.startAutomations()
	}
	m.startHomePull()
	m.startGitHubPoll()
	return m, nil
}

// Shutdown ends every agent without recording anything, for a clean exit, and waits for all the
// manager started. The recovery of the next start fails the sessions that were running.
func (m *Manager) Shutdown() {
	m.background.cancel()
	m.endDrivers()
	m.background.wait()
	m.repos.Wait()
}

func (m *Manager) Store() *store.Store { return m.store }

func (m *Manager) Registry() *agents.Registry { return m.registry }

func maxParallel(s proto.Settings) uint32 {
	if s.MaxParallel == nil {
		return settings.DefaultMaxParallel
	}
	return *s.MaxParallel
}

// Settings are those in effect, with the default clone root and the default session limit filled in.
func (m *Manager) Settings() proto.Settings { return m.settings.Get() }

// UpdateSettings replaces the settings, then reads the home repo again and rescans. A higher
// session limit starts the sessions that wait at once. Invalid when the home repo is not the root
// of a git work tree, a scan root is not an existing directory or the session limit is not between
// 1 and 64; nothing is changed then.
func (m *Manager) UpdateSettings(ctx context.Context, wanted proto.Settings) (proto.Settings, error) {
	stored, err := m.settings.Replace(ctx, wanted)
	if err != nil {
		return proto.Settings{}, err
	}
	return stored, m.settingsChanged(ctx, stored)
}

// ModifySettings is UpdateSettings with one change to what is stored.
func (m *Manager) ModifySettings(ctx context.Context, change func(*proto.Settings)) (proto.Settings, error) {
	stored, err := m.settings.Modify(ctx, change)
	if err != nil {
		return proto.Settings{}, err
	}
	return stored, m.settingsChanged(ctx, stored)
}

func (m *Manager) settingsChanged(ctx context.Context, stored proto.Settings) error {
	m.retuneSuggestions(m.settings.CompactionThreshold())
	m.queue.setLimit(maxParallel(stored))
	m.workflows.Reload(stored.HomeRepo)
	return m.repos.Refresh(ctx, stored)
}

func (m *Manager) catalogRoots() settings.Roots {
	roots := settings.Roots{ClaudeDir: m.config.ClaudeDir}
	if home := m.settings.Get().HomeRepo; home != nil {
		roots.HomeRepo = *home
	}
	return roots
}

// Catalog lists the agents, skills and slash commands Claude Code finds in files: agents first,
// then skills, then commands, each by name.
func (m *Manager) Catalog() []proto.CatalogEntry { return m.catalogRoots().Read() }

// CatalogFile is the text of the file of one catalog entry, found by the catalog's own resolution.
// Missing when it lists no such entry.
func (m *Manager) CatalogFile(kind proto.CatalogKind, name string, source proto.CatalogSource) (proto.CatalogFile, error) {
	return m.catalogRoots().ReadFile(kind, name, source)
}

// Workflows lists the workflows a session can run: the built-in `quick` first, then the home
// repo's by id. A file that does not validate is listed with its problems and no graph.
func (m *Manager) Workflows() []proto.WorkflowInfo { return m.workflows.List() }

// WorkflowRun is the session's workflow run: the graph it started with and where each node stands.
// NotFound for an unknown session, Missing for one that runs no workflow.
func (m *Manager) WorkflowRun(ctx context.Context, sessionID string) (*proto.WorkflowRun, error) {
	run, err := m.store.WorkflowRun(ctx, sessionID)
	if err == nil && run == nil {
		return nil, core.Errorf(core.Missing, "session %s runs no workflow", sessionID)
	}
	return run, err
}

// TasksARestartStops counts the root sessions that are queued, at work or waiting for the user, or
// that have a child session or background work that is.
func (m *Manager) TasksARestartStops(ctx context.Context) (int, error) {
	sessions, err := m.store.Sessions(ctx)
	if err != nil {
		return 0, err
	}
	background, err := m.store.SessionsWithSubagents(ctx)
	if err != nil {
		return 0, err
	}
	stopped := map[string]bool{}
	for _, session := range sessions {
		if m.refuseImported(session.ID) != nil || !lostByRestart(&session) && !background[session.ID] {
			continue
		}
		root := &session
		for root.ParentSessionID != nil {
			parent := sessionByID(sessions, *root.ParentSessionID)
			if parent == nil {
				break
			}
			root = parent
		}
		stopped[root.ID] = true
	}
	return len(stopped), nil
}

// List gives every session, newest first.
func (m *Manager) List(ctx context.Context) ([]proto.Session, error) { return m.store.Sessions(ctx) }

// Get gives a session, its agents, its repo set and its pull requests.
func (m *Manager) Get(ctx context.Context, sessionID string) (*proto.SessionDetail, error) {
	return m.store.Session(ctx, sessionID)
}

// Graph is the graph of the whole tree the session belongs to, as it was at a moment (Unix
// milliseconds) or as it is now.
func (m *Manager) Graph(ctx context.Context, sessionID string, at *int64) (*proto.Graph, error) {
	return m.store.Graph(ctx, sessionID, at)
}

// Team gives every agent of the team the session belongs to: each session of its tree with its
// lead, the root first.
func (m *Manager) Team(ctx context.Context, sessionID string) ([]proto.TeamMember, error) {
	return m.store.Team(ctx, sessionID, store.DisplayCost)
}

// Timeline is the timeline of the whole tree the session belongs to.
func (m *Manager) Timeline(ctx context.Context, sessionID string) (*proto.Timeline, error) {
	return m.store.Timeline(ctx, sessionID)
}

// Usage is what agents spent in [from, to) (Unix milliseconds; the last 30 days by default, at
// most 366, or since the first record for from 0), in total and broken down in the server's time
// zone (integrations spec, section 1). Invalid for a range that ends before it starts.
func (m *Manager) Usage(ctx context.Context, from, to *int64, by proto.UsageBy, filter store.UsageFilter) (*proto.Usage, error) {
	query, err := m.usageQuery(from, to, by, filter)
	if err != nil {
		return nil, err
	}
	return m.store.Usage(ctx, query)
}

// SessionUsage is what one root session spent in the same range and filters, by role and agent.
// NotFound for a session that is not a root.
func (m *Manager) SessionUsage(ctx context.Context, sessionID string, from, to *int64, filter store.UsageFilter) (*proto.UsageSession, error) {
	query, err := m.usageQuery(from, to, proto.UsageByDay, filter)
	if err != nil {
		return nil, err
	}
	return m.store.SessionUsage(ctx, query, sessionID)
}

func (m *Manager) usageQuery(from, to *int64, by proto.UsageBy, filter store.UsageFilter) (*store.UsageQuery, error) {
	start, end, err := store.ResolveRange(from, to, m.config.Clock.NowMS())
	if err != nil {
		return nil, err
	}
	return &store.UsageQuery{From: start, To: end, By: by, Zone: m.config.TimeZone, Filter: filter}, nil
}
