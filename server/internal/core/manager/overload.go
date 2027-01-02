package manager

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"calin/internal/agents"
	"calin/internal/core/settings"
	"calin/internal/core/store"
	"calin/internal/proto"
)

const (
	overloadCooldown = 10 * time.Minute
	continueTurn     = "Continue the interrupted turn on this thread. Check the current state before acting and do not repeat completed work."
)

// overloads are the models that were overloaded lately, by runner, and until when (Unix
// milliseconds) nothing new is dispatched on them.
type overloads struct {
	mu    sync.Mutex
	until map[store.RunnerModel]int64
}

func (o *overloads) exclude(runner string, models []string, until int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.until == nil {
		o.until = map[store.RunnerModel]int64{}
	}
	for _, model := range models {
		o.until[store.RunnerModel{Runner: runner, Model: model}] = until
	}
}

func (o *overloads) excluded(runner string, now int64) map[string]bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	models := map[string]bool{}
	for key, until := range o.until {
		switch {
		case until <= now:
			delete(o.until, key)
		case key.Runner == runner:
			models[key.Model] = true
		}
	}
	return models
}

// overloadState is what the current turn knows of its model being overloaded.
type overloadState struct {
	// previous is the model of the last overload, when nothing came of the turn since.
	previous     *string
	madeProgress bool
	tried        map[string]bool
	// pending is how the turn goes on once it ended.
	pending *recovery
}

type recovery int

const (
	recoverInterrupted recovery = iota
	recoverFailed
)

func (o *overloadState) recordProgress() {
	o.previous = nil
	o.madeProgress = true
}

func (o *overloadState) try(models ...string) {
	if o.tried == nil {
		o.tried = map[string]bool{}
	}
	for _, model := range models {
		o.tried[model] = true
	}
}

// isProgress is true for what an agent says once its model answers.
func isProgress(body proto.EventBody) bool {
	switch body := body.(type) {
	case *proto.EventItemDelta:
		switch delta := body.Delta.(type) {
		case *proto.DeltaText:
			return !isBlank(delta.Text)
		case *proto.DeltaReasoning:
			return !isBlank(delta.Text)
		case *proto.DeltaOutput:
			return !isBlank(delta.Text)
		}
		return false
	case *proto.EventItemStarted:
		return saysSomething(body.Item.Content)
	case *proto.EventItemCompleted:
		return saysSomething(body.Item.Content)
	case *proto.EventPlanUpdated:
		return len(body.Entries) > 0
	case *proto.EventAdvisorChanged, *proto.EventAgentSession, *proto.EventAgentSpawned,
		*proto.EventAgentStatus, *proto.EventAttachmentsDeleted, *proto.EventAutoResumeArmed,
		*proto.EventAutoResumeChanged, *proto.EventBranchDeleted, *proto.EventBuildFoldersFreed,
		*proto.EventCompaction, *proto.EventContextUsage, *proto.EventEffortChanged,
		*proto.EventError, *proto.EventFileChanged, *proto.EventIdleReturn, *proto.EventIgnored,
		*proto.EventInputHanded, *proto.EventInputQueued, *proto.EventInputWithdrawn,
		*proto.EventLimits, *proto.EventMessageReceived, *proto.EventMessageSent,
		*proto.EventModelChanged, *proto.EventPermissionRequested, *proto.EventPermissionResolved,
		*proto.EventQuestionAnswered,
		*proto.EventQuestionAsked, *proto.EventRepoAttached, *proto.EventRepoCommandsProposed,
		*proto.EventSessionArchived, *proto.EventSessionPinned, *proto.EventSessionRenamed,
		*proto.EventSessionStatus, *proto.EventStepsSet, *proto.EventTodoChanged,
		*proto.EventToolOutputMeasured, *proto.EventUsage, *proto.EventUserMessage,
		*proto.EventWorkLinked, *proto.EventWorkUnlinked, *proto.EventWorkflowFinished,
		*proto.EventWorkflowNode, *proto.EventWorkflowStarted, *proto.EventWorktreeRemoved,
		*proto.EventWorktreeRestored:
	}
	return false
}

func saysSomething(content proto.ItemContent) bool {
	switch content := content.(type) {
	case *proto.ContentTool:
		return true
	case *proto.ContentText:
		return !isBlank(content.Text)
	case *proto.ContentReasoning:
		return !isBlank(content.Text)
	}
	return false
}

func isBlank(text string) bool { return strings.TrimSpace(text) == "" }

func runnerLabel(id string) string {
	if id == "" || id[0] < 'a' || id[0] > 'z' {
		return id
	}
	return string(id[0]-'a'+'A') + id[1:]
}

func noneFree(runner string) string {
	return fmt.Sprintf("No other %s model is available.", runnerLabel(runner))
}

func (m *Manager) runnerInfo(ctx context.Context, runner string) *proto.RunnerInfo {
	catalog := m.registry.Catalog(ctx)
	at := slices.IndexFunc(catalog, func(info proto.RunnerInfo) bool { return info.ID == runner })
	if at < 0 {
		return nil
	}
	return &catalog[at]
}

// alternative is the first model of a runner that is neither overloaded nor tried: those of the
// fallback order first, then the default one, then the others.
func (m *Manager) alternative(info *proto.RunnerInfo, tried map[string]bool) *string {
	if info.SignedIn != nil && !*info.SignedIn {
		return nil
	}
	excluded := m.overloads.excluded(info.ID, m.config.Clock.NowMS())
	byDefault := slices.IndexFunc(info.Models, func(model proto.ModelInfo) bool { return model.Default })
	var candidates []int
	for _, pair := range m.settings.Get().Fallback.Order {
		if pair.Runner != info.ID {
			continue
		}
		at := byDefault
		if pair.Model != nil {
			at = slices.IndexFunc(info.Models, func(model proto.ModelInfo) bool { return model.ID == *pair.Model })
		}
		candidates = append(candidates, at)
	}
	candidates = append(candidates, byDefault)
	for i := range info.Models {
		candidates = append(candidates, i)
	}
	for _, at := range candidates {
		if at < 0 {
			continue
		}
		model := info.Models[at].ID
		if !excluded[model] && !tried[model] && settings.CheckModel(model) == nil {
			return &model
		}
	}
	return nil
}

// dispatchModel is the model a child starts on: the one asked for, or another one while that is
// overloaded.
func (d *driver) dispatchModel(runner agents.Runner, model *string) (*string, error) {
	excluded := d.m.overloads.excluded(runner.ID(), d.m.config.Clock.NowMS())
	named := model
	if named == nil {
		named = runner.Model()
	}
	if len(excluded) == 0 || (named != nil && !excluded[*named]) {
		return model, nil
	}
	info := d.m.runnerInfo(d.ctx, runner.ID())
	if info == nil {
		return nil, conflict("%s", noneFree(runner.ID()))
	}
	if named == nil {
		if at := slices.IndexFunc(info.Models, func(m proto.ModelInfo) bool { return m.Default }); at >= 0 {
			named = &info.Models[at].ID
		}
	}
	from := "default"
	if named != nil {
		if !excluded[*named] {
			return model, nil
		}
		from = *named
	}
	next := d.m.alternative(info, excluded)
	if next == nil {
		return nil, conflict("%s", noneFree(runner.ID()))
	}
	return next, d.say(fmt.Sprintf("Skipping %s model `%s` after overload. Dispatching on `%s`.", runnerLabel(runner.ID()), from, *next))
}

// retry follows what the agent's CLI says of a request that did not go through.
func (d *driver) retry(retry agents.Retry) error {
	if !d.turn.running || d.turn.interrupted || d.compaction.running() {
		return nil
	}
	switch retry {
	case agents.RetryOther:
		d.overload.previous = nil
		return d.say(fmt.Sprintf("%s is retrying the request.", runnerLabel(d.runnerID)))
	case agents.RetryFinished:
		d.overload.previous = nil
		d.overload.pending = nil
		return nil
	case agents.Overloaded, agents.OverloadFailed:
	}
	return d.overloaded(retry == agents.Overloaded)
}

func (d *driver) overloaded(retrying bool) error {
	label := runnerLabel(d.runnerID)
	running := d.agent.model
	if d.lead != nil && d.lead.model != nil {
		running = d.lead.model
	}
	if running == nil {
		return d.say(label + " reported overload without identifying the model.")
	}
	model := *running
	if retrying {
		if err := d.say(fmt.Sprintf("%s model `%s` is overloaded. %s is retrying.", label, model, label)); err != nil {
			return err
		}
		again := d.overload.previous != nil && *d.overload.previous == model
		d.overload.previous = &model
		if !again {
			return nil
		}
	}
	if !d.overload.tried[model] {
		if err := d.excludeModel(model, label); err != nil {
			return err
		}
	} else if retrying || d.overload.pending != nil {
		return nil
	}
	return d.prepareRecovery(retrying)
}

func (d *driver) excludeModel(model, label string) error {
	models := []string{model}
	if d.agent.model != nil {
		models = append(models, *d.agent.model)
	}
	d.overload.try(models...)
	d.m.overloads.exclude(d.runnerID, models, d.m.config.Clock.NowMS()+overloadCooldown.Milliseconds())
	return d.say(fmt.Sprintf("Skipping `%s` for new %s dispatches for 10 minutes after overload.", model, label))
}

func (d *driver) prepareRecovery(retrying bool) error {
	if !d.canRecover() || (retrying && d.modelChangePending()) {
		return nil
	}
	if d.lead == nil || d.lead.nativeSessionID == nil {
		return d.say(runnerLabel(d.runnerID) + " has no conversation to resume safely.")
	}
	if !retrying {
		d.overload.pending = new(recoverFailed)
		return nil
	}
	if next, err := d.replacement(); err != nil || next == nil {
		return err
	}
	d.overload.pending = new(recoverInterrupted)
	return d.requestInterrupt()
}

func (d *driver) canRecover() bool {
	return !d.turn.interrupted && !d.waitsOnUser() && d.child.report == nil && d.turn.limitHit == nil
}

// replacement is another model of the lead's runner; nil, and said so, when none is free.
func (d *driver) replacement() (*string, error) {
	if info := d.m.runnerInfo(d.ctx, d.runnerID); info != nil {
		if next := d.m.alternative(info, d.overload.tried); next != nil {
			return next, nil
		}
	}
	return nil, d.say(noneFree(d.runnerID))
}

// overloadBoundary is asked when a turn ends: moves is true when it goes on after an overload, on
// that model, or on the selected one for an empty name.
func (d *driver) overloadBoundary() (model string, moves bool, err error) {
	d.overload.previous = nil
	pending := d.overload.pending
	d.overload.pending = nil
	if pending != nil && d.canRecover() {
		if d.modelChangePending() {
			return "", true, nil
		}
		next, err := d.replacement()
		switch {
		case err != nil:
			return "", false, err
		case next != nil:
			return *next, true, nil
		case *pending == recoverInterrupted:
			return "", true, nil
		}
	}
	d.overload = overloadState{}
	return "", false, nil
}

// continueOn goes on with the turn that ended after an overload.
func (d *driver) continueOn(model string) error {
	cut := d.inbox.turn()
	d.turn.running = false
	d.clearTurnActivity()
	if err := d.endLeadTurn(); err != nil {
		return err
	}
	if d.agent.handle == nil {
		if err := d.dropAgent(); err != nil {
			return err
		}
	}
	if model != "" {
		if err := d.setModel(&model); err != nil {
			return err
		}
	}
	on := "default"
	if d.setup.Model != nil {
		on = *d.setup.Model
	}
	if err := d.say(fmt.Sprintf("Continuing on %s model `%s` after overload.", runnerLabel(d.runnerID), on)); err != nil {
		return err
	}
	next := d.inbox.hold(cut)
	if next == nil {
		next = d.inbox.add(&input{text: continueTurn, cause: orEmpty(d.turn.cause)})
	} else if d.overload.madeProgress {
		next.again = continueTurn
	}
	return d.beginTurn(next)
}
