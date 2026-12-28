package manager

import (
	"encoding/json/v2"
	"slices"
	"strings"

	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/proto"
)

type claim struct {
	id       string
	strength int
	call     *callRef
}

func opener(claims []claim) *claim {
	var best *claim
	tie := false
	for i, c := range claims {
		if best == nil || c.strength > best.strength {
			best = &claims[i]
			tie = false
		} else if c.strength == best.strength {
			tie = true
		}
	}
	if tie {
		return nil
	}
	return best
}

type callRef struct {
	eventID string
	agentID *string
}

type openingStart struct {
	at   int64
	by   callRef
	item proto.Item
}

type openingCall struct {
	at        int64
	ended     *int64
	failed    bool
	by        callRef
	started   string
	opening   git.Opening
	branches  []string
	addresses []git.PullRequestRef
}

type callReader struct {
	wanted    []sought
	running   map[string]openingStart
	calls     []openingCall
	accounted map[string]int
}

func ranAt(at, start int64, end *int64) bool {
	return at >= start-toleranceMS && (end == nil || at <= *end+toleranceMS)
}

func (c openingCall) near(at int64) bool {
	return ranAt(at, c.at, c.ended) || at-reachMS <= c.at && c.at <= at+toleranceMS
}

func (r *callReader) read(event *proto.Event) {
	by := callRef{event.ID, event.AgentID}
	switch body := event.Body.(type) {
	case *proto.EventItemStarted:
		if isCall(&body.Item) {
			r.running[body.Item.ID] = openingStart{event.TS, by, body.Item}
		}
	case *proto.EventItemCompleted:
		if !isCall(&body.Item) {
			return
		}
		start, ok := r.running[body.Item.ID]
		if !ok {
			start.at = event.TS
		}
		delete(r.running, body.Item.ID)
		r.add(openingStart{start.at, by, body.Item}, start.by.eventID, &event.TS)
	case *proto.EventWorkLinked:
		if body.Link.Kind == proto.WorkKindPullRequest && body.Link.Origin == proto.LinkOriginOpened && event.ParentID != nil {
			r.accounted[*event.ParentID]++
		}
	case *proto.EventAgentStatus:
		if body.Status == proto.AgentStatusIdle || store.AgentEnded(body.Status) {
			for id, call := range r.running {
				if samePtr(call.by.agentID, event.AgentID) {
					r.add(call, "", &event.TS)
					delete(r.running, id)
				}
			}
		}
	case *proto.EventAdvisorChanged, *proto.EventAgentSession, *proto.EventAgentSpawned,
		*proto.EventAttachmentsDeleted, *proto.EventAutoResumeArmed, *proto.EventAutoResumeChanged,
		*proto.EventBranchDeleted, *proto.EventBuildFoldersFreed, *proto.EventCompaction,
		*proto.EventContextUsage, *proto.EventEffortChanged, *proto.EventError, *proto.EventFileChanged,
		*proto.EventIdleReturn, *proto.EventIgnored, *proto.EventInputHanded, *proto.EventInputQueued,
		*proto.EventInputWithdrawn, *proto.EventItemDelta, *proto.EventLimits,
		*proto.EventMessageReceived, *proto.EventMessageSent, *proto.EventModelChanged,
		*proto.EventPermissionRequested, *proto.EventPermissionResolved, *proto.EventPlanUpdated,
		*proto.EventPullRequestOpened, *proto.EventPullRequestUpdated, *proto.EventQuestionAnswered,
		*proto.EventQuestionAsked, *proto.EventRepoAttached, *proto.EventRepoCommandsProposed,
		*proto.EventSessionArchived, *proto.EventSessionPinned, *proto.EventSessionRenamed,
		*proto.EventSessionStatus, *proto.EventStepsSet, *proto.EventTodoChanged,
		*proto.EventToolOutputMeasured, *proto.EventUsage, *proto.EventUserMessage,
		*proto.EventWorkUnlinked, *proto.EventWorkflowFinished, *proto.EventWorkflowNode,
		*proto.EventWorkflowStarted, *proto.EventWorktreeRemoved, *proto.EventWorktreeRestored:
	}
}

func (r *callReader) add(start openingStart, started string, end *int64) {
	c := openingCall{at: start.at, ended: end, failed: start.item.Status == proto.ItemStatusFailed, by: start.by, started: started}
	if !slices.ContainsFunc(r.wanted, func(s sought) bool { return c.near(s.pull.CreatedAt) }) {
		return
	}
	c.opening = openingOf(&start.item)
	if tool, ok := start.item.Content.(*proto.ContentTool); ok && c.opening.Speaks() {
		out := orEmpty(tool.Output)
		c.branches = git.BranchesPrinted(out)
		c.addresses = git.PullRequestsIn(out)
	}
	r.calls = append(r.calls, c)
}

func (c openingCall) prints(p git.MyPullRequest) bool {
	return slices.Contains(c.addresses, git.PullRequestRef{Repository: p.Repository, Number: p.Number})
}

func (c openingCall) made(wanted []sought, accounted int) []bool {
	left := len(c.opening.Creations) - accounted
	made := make([]bool, len(wanted))
	if left <= 0 {
		return made
	}
	count := 0
	for i, s := range wanted {
		p := s.pull
		if !c.near(p.CreatedAt) || len(c.addresses) > 0 && !c.prints(p) {
			continue
		}
		for _, creation := range c.opening.Creations {
			if (ranAt(p.CreatedAt, c.at, c.ended) || creation.Head != nil && !c.failed) && creation.Fits(p) {
				made[i] = true
				count++
				break
			}
		}
	}
	if count > left {
		for i, s := range wanted {
			if made[i] && !ranAt(s.pull.CreatedAt, c.at, c.ended) {
				made[i] = false
				count--
			}
		}
	}
	if count > left {
		clear(made)
	}
	return made
}

type evidence struct {
	named    bool
	strength int
	rank     int
	at       int64
	call     *callRef
}

func (e *evidence) add(c *openingCall, p git.MyPullRequest, made bool) {
	ran := ranAt(p.CreatedAt, c.at, c.ended)
	possible := made || c.opening.Unknown
	named := made && slices.ContainsFunc(c.opening.Creations, func(v git.PullRequestCreation) bool { return v.Head != nil && v.Fits(p) }) ||
		!p.FromFork && (slices.Contains(c.opening.Branches, p.Branch) || slices.Contains(c.branches, p.Branch)) ||
		ran && possible && c.prints(p)
	e.named = e.named || named
	if !possible || !ran && !named {
		return
	}
	rank := 0
	if made {
		rank += 4
		e.strength |= 2
	}
	if ran {
		rank += 2
		e.strength |= 1
	}
	if named {
		rank++
	}
	if e.call == nil || rank > e.rank || rank == e.rank && c.at > e.at {
		e.call = &c.by
		e.rank = rank
		e.at = c.at
	}
}

func (r *callReader) finish() []evidence {
	for _, c := range r.running {
		r.add(c, "", nil)
	}
	found := make([]evidence, len(r.wanted))
	for i := range r.calls {
		c := &r.calls[i]
		made := c.made(r.wanted, r.accounted[c.by.eventID]+r.accounted[c.started])
		for j, s := range r.wanted {
			if c.near(s.pull.CreatedAt) {
				found[j].add(c, s.pull, made[j])
			}
		}
	}
	return found
}

func toolText(tool *proto.ContentTool, key string) *string {
	var input map[string]any
	if json.Unmarshal(tool.Input, &input) == nil {
		if s, ok := input[key].(string); ok {
			return &s
		}
	}
	return nil
}

func openingOf(item *proto.Item) git.Opening {
	tool, ok := item.Content.(*proto.ContentTool)
	if !ok || tool.ToolKind != proto.ToolKindExecute && tool.ToolKind != proto.ToolKindOther {
		return git.Opening{}
	}
	if tool.ToolKind == proto.ToolKindExecute {
		if script := toolText(tool, "command"); script != nil {
			return git.OpeningOf(*script)
		}
	}
	name := tool.Name
	if i := strings.LastIndex(name, "__"); i >= 0 {
		name = name[i+2:]
	}
	for _, verb := range []string{"get", "list", "read", "search", "view", "fetch"} {
		if strings.HasPrefix(name, verb) {
			return git.Opening{}
		}
	}
	o := git.Opening{Unknown: true}
	if head := toolText(tool, "head"); head != nil {
		o.Branches = []string{*head}
	}
	return o
}
