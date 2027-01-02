package manager

import (
	"context"
	"fmt"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/briefing"
	"calin/internal/core/settings"
	"calin/internal/core/workspace"
	"calin/internal/proto"
)

// startAgent starts the lead agent on an input in the session's working directory, with what it may
// reach; its first start puts it on record.
func (d *driver) startAgent(next *input) error {
	runner := d.sessionRunner()
	if runner == nil {
		return d.fail(fmt.Sprintf("runner %s is not available", d.runnerID))
	}
	home := d.m.store.Home()
	cwd, err := workspace.WorkingDirectory(home.WorkDir(d.id), d.repos)
	if err != nil {
		return d.fail(fmt.Sprintf("the working directory cannot be used: %v", err))
	}
	artifacts, err := workspace.MakeArtifactsDir(home.ArtifactsDir(d.id))
	if err != nil {
		return d.fail(fmt.Sprintf("the artifacts folder cannot be used: %v", err))
	}
	agentID := d.startAgentID()
	addDirs, granted := d.startDirs()
	endpoint := d.issueToken(agentID)
	reported, err := d.m.store.ReportedTokens(d.ctx, d.id, agentID)
	if err != nil {
		return err
	}
	params := agents.StartParams{
		SessionID:      d.id,
		AgentID:        agentID,
		Prompt:         d.words(next),
		Cwd:            cwd,
		AddDirs:        append(addDirs, artifacts),
		Env:            []string{core.EnvArtifactsDir + "=" + artifacts},
		PermissionMode: d.startMode(),
		Model:          d.startModel(),
		Effort:         d.setup.Effort,
		ReportedTokens: agents.TokenTotals(reported),
		StartSeq:       d.headSeq,
		ToolEndpoint:   endpoint,
		SystemPrompt:   new(d.startPrompt(cwd, artifacts, endpoint != nil, runner)),
		Agent:          d.setup.Agent,
		Advisor:        d.advisor,
	}
	if d.lead != nil {
		params.Resume = d.lead.nativeSessionID
	}
	handle, err := runner.Start(d.ctx, params)
	if err != nil {
		return d.fail(err.Error())
	}
	d.agent.handle = handle
	d.agent.granted = granted
	d.agent.model, d.agent.effort = d.setup.Model, d.setup.Effort
	d.agent.takesInput = runner.TakesInputMidTurn()
	if d.previousLead == nil {
		model := d.setup.Model
		if model == nil {
			model = runner.Model()
		}
		if err := d.recordLead(agentID, model, nil); err != nil {
			return err
		}
	}
	d.turn.running = true
	return d.turnHanded(next)
}

// sessionRunner is the one the session was started with, else the one of its name this server has.
func (d *driver) sessionRunner() agents.Runner {
	if d.runner != nil {
		return d.runner
	}
	return d.m.registry.Resolve(&d.runnerID)
}

// startDirs are the directories the agent gets besides its working directory, and the repos it
// works in without asking. A repo attached `read` is not a directory to work in: the agent asks
// before it touches one, and the policy answers.
func (d *driver) startDirs() (addDirs []string, granted map[string]bool) {
	granted = map[string]bool{}
	main := workspace.Primary(d.repos)
	for i := range d.repos {
		repo := &d.repos[i]
		if repo != main && repo.Mode == proto.RepoModeRead {
			continue
		}
		granted[repo.ID] = true
		if repo != main {
			addDirs = append(addDirs, repo.Path)
		}
	}
	return addDirs, granted
}

// startMode is the session's permission mode, but an agent that accepts edits does not ask about
// the directory it works in. When that is a repo attached `read`, it has to ask about every edit,
// so that the policy can refuse those.
func (d *driver) startMode() proto.PermissionMode {
	main := workspace.Primary(d.repos)
	if d.permissionMode == proto.PermissionModeAcceptEdits && main != nil && main.Mode == proto.RepoModeRead {
		return proto.PermissionModeAsk
	}
	return d.permissionMode
}

// startAgentID is the id the lead starts as: its own, the one its dispatch message was addressed
// to, or the one kept for it.
func (d *driver) startAgentID() string {
	if d.lead == nil && d.setup.Dispatch != nil {
		return d.setup.Dispatch.LeadAgentID
	}
	return d.leadAgentID()
}

// leadAgentID is the id of the lead agent, also before it starts.
func (d *driver) leadAgentID() string {
	if d.lead != nil {
		return d.lead.id
	}
	return d.workflow.reserveLead(d.m.ids.Next)
}

// issueToken gives the agent a token of its own for every start; the previous one is revoked here.
// It gives the address of Calin's tools for it, when there is one.
func (d *driver) issueToken(agentID string) *string {
	d.revokeToken()
	base := d.m.endpoint.get()
	if base == "" {
		return nil
	}
	token := d.m.tokens.Issue(core.AgentRef{SessionID: d.id, AgentID: agentID})
	d.agent.token = &token
	if d.rootSessionID == d.id && d.setup.Role != nil && *d.setup.Role == settings.Planner {
		d.m.withDriver(d.id, func(h *driverHandle) { h.plannerID = &agentID })
	}
	return new(base + "/" + token.Value().Reveal())
}

func (d *driver) revokeToken() {
	if d.agent.token != nil {
		d.agent.token.Revoke()
		d.agent.token = nil
	}
}

// startPrompt is the system prompt of an agent that starts in cwd on runner.
func (d *driver) startPrompt(cwd, artifacts string, tools bool, runner agents.Runner) string {
	prompt := promptParts{
		sessionID: d.id,
		repos:     d.repos,
		cwd:       cwd,
		artifacts: artifacts,
		tools:     tools,
		runner:    runner.ID(),
		model:     d.startModel(),
		effort:    d.setup.Effort,
	}
	if prompt.model == nil {
		prompt.model = runner.Model()
	}
	if d.setup.Dispatch != nil {
		prompt.child = &briefing.ChildOf{ParentTitle: d.parentTitle(), CanDispatch: d.mayHaveChildren()}
	}
	if d.setup.Role != nil && d.setup.Instructions != nil {
		prompt.role = &rolePart{name: *d.setup.Role, instructions: *d.setup.Instructions}
	}
	return d.m.systemPrompt(d.ctx, &prompt)
}

// recordLead puts the lead that just started on record at its first start; later it runs again.
func (d *driver) recordLead(agentID string, model, nativeSessionID *string) error {
	if d.lead != nil {
		_, err := d.setAgentStatus(proto.AgentStatusRunning)
		return err
	}
	spawned := proto.Agent{
		ID:              agentID,
		SessionID:       d.id,
		Kind:            proto.AgentKindProcess,
		Effort:          d.setup.Effort,
		TeamRole:        d.setup.Role,
		Role:            leadRole,
		Runner:          d.runnerID,
		Model:           model,
		NativeSessionID: nativeSessionID,
		Status:          proto.AgentStatusRunning,
	}
	if err := d.record(&proto.EventAgentSpawned{Agent: spawned}); err != nil {
		return err
	}
	d.lead = &lead{id: agentID, status: proto.AgentStatusRunning, nativeSessionID: nativeSessionID, model: model}
	return nil
}

// nativeSession records the runner's conversation id and model when either is news.
func (d *driver) nativeSession(id string, model *string) error {
	if d.previousLead != nil {
		return d.freshConversation(id, model)
	}
	if d.lead == nil {
		return nil
	}
	sameID := d.lead.nativeSessionID != nil && *d.lead.nativeSessionID == id
	if sameID && (model == nil || samePtr(model, d.lead.model)) {
		return nil
	}
	if err := d.expireCompaction(); err != nil {
		return err
	}
	_, err := d.append(d.byLead(&proto.EventAgentSession{NativeSessionID: id, Model: model}, d.turn.cause))
	return err
}

// dropAgent forgets the agent that is gone: its handle, its token, and what was only ever true of
// that process.
func (d *driver) dropAgent() error {
	if err := d.endCompaction(); err != nil {
		return err
	}
	if d.previousLead != nil {
		d.lead, d.previousLead = d.previousLead, nil
		d.workflow.forgetReservedLead()
	}
	d.closeAgent()
	d.inbox.agentGone()
	d.m.trackers.forget(d.id)
	// Its next start is told about every repo in its system prompt.
	d.inbox.notes = nil
	return nil
}

// closeAgent ends the agent's process, if it still runs, and releases what only it used.
func (d *driver) closeAgent() {
	d.m.withDriver(d.id, func(h *driverHandle) {
		if h == d.self {
			h.plannerID = nil
			clear(h.suggestions)
		}
	})
	if d.agent.handle != nil {
		d.agent.handle.Close()
		d.agent.handle = nil
	}
	d.dropAnswers(func(*openRequest) bool { return true })
	d.revokeToken()
	d.disarmUnheeded()
	clear(d.agent.taskCalls)
	clear(d.agent.mergeCalls)
	d.agent.granted = map[string]bool{}
}

func (d *driver) agentExited() error {
	if d.previousLead != nil {
		return d.fail("The replacement exited before reporting a conversation.")
	}
	if model, moves, err := d.overloadBoundary(); err != nil {
		return err
	} else if moves {
		return d.exitedOverloaded(model)
	}
	followed := d.turnTracker()
	defer followed.release()
	waits := d.waitsToBegin()
	if d.turn.running {
		// Its exit ends the turn. One the user ended is over whether the agent read its input or not.
		if d.turn.interrupted {
			d.inbox.remove(d.inbox.turn()...)
		}
		d.inbox.turnOver()
	}
	if err := d.dropAgent(); err != nil {
		return err
	}
	if d.turn.running {
		d.captureLead(d.turn.interrupted)
	}
	d.forgetTurn()
	if err := d.expirePermissions(); err != nil {
		return err
	}
	// Whatever it left running inside its process went with it.
	if err := d.closeAgents(&followed, proto.AgentStatusStopped, proto.AgentStatusDone); err != nil {
		return err
	}
	// That turn starts the agent again, and what else waits follows it.
	if waits {
		return nil
	}
	// A workflow node that is not the lead's holds what waits for it.
	if d.workflow.holdsLead() {
		return nil
	}
	if next := d.inbox.first(inputWaiting); next != nil {
		// Messages are still waiting: the next turn starts the agent again.
		return d.beginTurn(next)
	}
	return d.rest()
}

func (d *driver) exitedOverloaded(model string) error {
	if err := d.expirePermissions(); err != nil {
		return err
	}
	if err := d.closeSubagents(proto.AgentStatusStopped); err != nil {
		return err
	}
	if d.agent.handle != nil {
		d.agent.handle.Close()
		d.agent.handle = nil
	}
	return d.continueOn(model)
}

// heldTracker is the tracker of the turn in progress, locked; empty between turns.
type heldTracker struct{ tracker *tracker }

func (h *heldTracker) release() {
	if h.tracker != nil {
		h.tracker.mu.Unlock()
		h.tracker = nil
	}
}

// turnTracker takes the tracker of the turn before the agent is dropped: a turn that ends without
// its end (the agent exits, fails or is stopped) still has what it changed looked for, once the
// agent's status says how it ended.
func (d *driver) turnTracker() heldTracker {
	if !d.turn.running {
		return heldTracker{}
	}
	return heldTracker{d.m.trackers.current(d.id)}
}

// closeAgents closes the subagents and the lead, then reports the changes of the turn that was
// followed, caused by how the lead ended.
func (d *driver) closeAgents(followed *heldTracker, subagents, lead proto.AgentStatus) error {
	defer followed.release()
	if err := d.closeSubagents(subagents); err != nil {
		return err
	}
	ended, err := d.setAgentStatus(lead)
	if err != nil || followed.tracker == nil {
		return err
	}
	return d.reportUnreported(followed.tracker, ended)
}

// stopAgent asks the agent to stop and keeps what it says before it notices. Closing its handle
// ends an agent that ignores the request.
func (d *driver) stopAgent() error {
	handle := d.agent.handle
	if handle == nil {
		return nil
	}
	d.agent.handle = nil
	defer handle.Close()
	if handle.Send(agents.Stop{}) != nil {
		return nil
	}
	grace, cancel := context.WithTimeout(d.ctx, stopGrace)
	defer cancel()
	for {
		output, found := within(grace, handle.Outputs)
		if !found {
			return nil
		}
		if goesOn, err := d.onOutputWhileStopping(output); err != nil || !goesOn {
			return err
		}
	}
}

// within is the next result, unless the channel closed or the grace ran out.
func within[T any](grace context.Context, results <-chan T) (T, bool) {
	select {
	case result, open := <-results:
		return result, open
	case <-grace.Done():
		var none T
		return none, false
	}
}

// onOutputWhileStopping keeps what a stopping agent says; false once it exited.
func (d *driver) onOutputWhileStopping(output agents.Output) (bool, error) {
	switch output := output.(type) {
	case agents.PermissionAsk:
		// Asked while stopping: nobody will answer it.
		open, err := d.recordRequest(output.Request, output.Subagent)
		if err != nil {
			return false, err
		}
		return true, d.expire(open)
	case agents.Retry:
		if output == agents.RetryFinished {
			d.overload.pending = nil
		}
		return true, nil
	case agents.TurnEnded:
		return true, nil
	case agents.Exited:
		return false, nil
	case agents.CompactionAvailable, agents.Event, agents.InputTaken, agents.LimitReached,
		agents.Limits, agents.NativeSession, agents.PermissionVoid, agents.SubagentEnded,
		agents.SubagentEvent, agents.SubagentStart:
	}
	// Recorded as it is mid-turn.
	return true, d.onOutput(output)
}

func (d *driver) disarmUnheeded() {
	if d.turn.unheeded != nil {
		d.turn.unheeded.Stop()
		d.turn.unheeded = nil
	}
}

func (d *driver) armUnheeded() {
	if d.turn.unheeded == nil {
		d.turn.unheeded = time.NewTimer(d.m.config.InterruptGrace)
	}
}

// promptParts is what the system prompt of an agent is made of.
type promptParts struct {
	sessionID      string
	repos          []proto.SessionRepo
	cwd, artifacts string
	tools          bool
	child          *briefing.ChildOf
	role           *rolePart
	runner         string
	model          *string
	effort         *proto.Effort
}

type rolePart struct{ name, instructions string }

const plannerPrompt = "\nOnly you can use `decide_compaction` for yourself or a descendant. Treat suggestions as optional. Compact only at a safe checkpoint when losing detail is acceptable. You can defer, decline or ignore them.\n"

func (m *Manager) systemPrompt(ctx context.Context, p *promptParts) string {
	text := briefing.SystemPrompt(p.repos, p.cwd, p.tools, p.child) + briefing.Artifacts(p.artifacts) + briefing.Containers(p.sessionID)
	if p.tools && (p.child == nil || p.child.CanDispatch) {
		text += m.teamRoster(ctx, p.runner, p.model, p.effort)
	}
	if p.tools && p.child == nil && p.role != nil && p.role.name == settings.Planner {
		text += plannerPrompt
	}
	if p.role != nil {
		text += briefing.Role(p.role.name, p.role.instructions)
	}
	return text
}

// teamRoster is what an agent on that runner, model and effort may choose its children from.
func (m *Manager) teamRoster(ctx context.Context, runner string, model *string, effort *proto.Effort) string {
	inEffect := m.settings.Get()
	return briefing.TeamRoster(briefing.Team{
		Roles:       settings.Roles(inEffect),
		Runners:     m.runners(ctx, inEffect),
		Limits:      m.limits.Newest(),
		Runner:      runner,
		Model:       model,
		Effort:      effort,
		MaxChildren: settings.MaxChildren(inEffect),
		NowMS:       m.config.Clock.NowMS(),
	})
}

func (m *Manager) runners(ctx context.Context, inEffect proto.Settings) []proto.RunnerInfo {
	list := m.registry.Catalog(ctx)
	settings.WithDefaults(list, inEffect)
	return list
}

// SetToolEndpoint is told once the server has bound its port: where agents reach Calin's tools.
func (m *Manager) SetToolEndpoint(base string) { m.endpoint.set(base) }
