package manager

import (
	"context"
	"maps"
	"slices"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/core/workspace"
	"calin/internal/proto"
)

const noTurnToAsk = "No turn is running, so the user could not be asked. Say in your reply what you need and end your turn."

// ResolvePermission answers a permission request of the session's agent for the user.
func (m *Manager) ResolvePermission(ctx context.Context, sessionID, requestID string, decision proto.PermissionDecision, message *string) error {
	if _, err := m.Get(ctx, sessionID); err != nil {
		return err
	}
	message = core.ClonePtr(message)
	return m.tell(ctx, sessionID, func(d *driver) error { return d.answerPermission(requestID, decision, message) })
}

func (d *driver) permissionRequested(ask agents.PermissionAsk) error {
	if d.turn.running && ask.Subagent == nil {
		d.overload.recordProgress()
	}
	// The verdict comes before the record: the request says whether it asks the user, so a client
	// never draws a question that the next event takes back.
	verdict, places := d.verdictOn(&ask)
	request := ask.Request
	request.AsksUser = new(verdict.Decision == workspace.Ask && d.turn.running)
	open, err := d.recordRequest(request, ask.Subagent)
	if err != nil {
		return err
	}
	for _, place := range places {
		if place >= 0 {
			open.repos = append(open.repos, int(place))
		}
	}
	switch verdict.Decision {
	case workspace.Allow:
		return d.decided(open, proto.PermissionDecisionAllow, proto.DecisionSourcePolicy, nil)
	case workspace.Deny:
		return d.decided(open, proto.PermissionDecisionDeny, proto.DecisionSourcePolicy, &verdict.Reason)
	case workspace.Ask:
	}
	// Asked between turns, in a turn the agent began by itself or by a subagent left in the
	// background: the user is asked only during a turn of Calin's, so the agent is told no.
	if !d.turn.running {
		return d.decided(open, proto.PermissionDecisionDeny, proto.DecisionSourceExpired, new(noTurnToAsk))
	}
	d.requests = append(d.requests, open)
	return d.waitForUser(store.WaitingForPermission)
}

// verdictOn is the policy's word on a request, and the places the request reaches into. What the
// user allowed for the session is not asked again; what the policy refuses stays refused.
func (d *driver) verdictOn(ask *agents.PermissionAsk) (workspace.Verdict, []workspace.Place) {
	home := d.m.store.Home()
	verdict := workspace.AttachmentsVerdict(ask.Access, home.AttachmentsDir(d.id))
	target := workspace.PlaceAccess(ask.Access, d.repos, home.ArtifactsDir(d.id))
	if verdict.Decision == 0 {
		verdict = workspace.Decide(d.permissionMode, target, d.repos)
	}
	if verdict.Decision == workspace.Ask && d.allowedTools[ask.Request.ToolName] && target.CoveredBySessionAllow() {
		verdict = workspace.Verdict{Decision: workspace.Allow}
	}
	if verdict.Decision != workspace.Deny && ask.Access.Kind == agents.Files && ask.Access.Write {
		for _, path := range ask.Access.Paths {
			if err := d.m.refusePath(d.ctx, path); err != nil {
				return workspace.Verdict{Decision: workspace.Deny, Reason: err.Error()}, target.Places
			}
		}
	}
	return verdict, target.Places
}

// decided records the answer by gave to a request and hands it to the agent.
func (d *driver) decided(open *openRequest, decision proto.PermissionDecision, by proto.DecisionSource, message *string) error {
	resolved := &proto.EventPermissionResolved{RequestID: open.requestID, Decision: decision, By: by, Message: message}
	if _, err := d.append(byAgent(open.agentID, resolved, &open.eventID)); err != nil {
		return err
	}
	d.forwardDecision(open, decision, message)
	return nil
}

// recordRequest appends `permission_requested`, caused by the tool item it is about when the runner
// named one. subagent is the runner's key of the subagent that asks, when one does.
func (d *driver) recordRequest(request proto.PermissionRequest, subagent *string) (*openRequest, error) {
	parent := d.turn.cause
	if request.ItemID != nil {
		if item, running := d.turn.items[*request.ItemID]; running {
			parent = &item.eventID
		}
	}
	asker := d.asker(subagent)
	event, err := d.append(byAgent(asker, &proto.EventPermissionRequested{Request: request}, parent))
	if err != nil {
		return nil, err
	}
	return &openRequest{requestID: request.ID, eventID: event.ID, agentID: asker, tool: request.ToolName}, nil
}

func (d *driver) answerPermission(requestID string, decision proto.PermissionDecision, message *string) error {
	open := d.takeRequest(requestID)
	waits := open != nil
	if !waits {
		var err error
		if open, err = d.unheldRequest(requestID); err != nil {
			return err
		}
	}
	var asked *string
	if open.eventID != "" {
		asked = &open.eventID
	}
	resolved := &proto.EventPermissionResolved{RequestID: requestID, Decision: decision, By: proto.DecisionSourceUser, Message: message}
	if _, err := d.append(byAgent(open.agentID, resolved, asked)); err != nil {
		return err
	}
	if !waits {
		return d.resumeIfWaiting()
	}
	if decision == proto.PermissionDecisionAllowSession {
		if err := d.allowForSession(open.tool); err != nil {
			return err
		}
	}
	// The last answer the session waited for lets it run again, which takes a slot. Without one the
	// decision waits with the session: handing it over is what lets the agent go on.
	resumes := d.status == proto.SessionStatusWaiting && !d.waitsOnUser()
	if resumes && !d.takeSlot() {
		open.answer = &permissionAnswer{decision, message}
		d.requests = append(d.requests, open)
		return d.park(resumeTurn{})
	}
	d.forwardDecision(open, decision, message)
	return d.resumeIfWaiting()
}

// allowForSession allows tool for the rest of the session, and the requests of it that wait now, by
// policy.
func (d *driver) allowForSession(tool string) error {
	same := d.takeRequests(func(open *openRequest) bool { return open.tool == tool })
	for _, open := range same {
		if err := d.decided(open, proto.PermissionDecisionAllow, proto.DecisionSourcePolicy, nil); err != nil {
			return err
		}
	}
	d.allowedTools[tool] = true
	return nil
}

// takeRequest takes the oldest open request with that id: a runner may use one twice.
func (d *driver) takeRequest(requestID string) *openRequest {
	at := slices.IndexFunc(d.requests, func(one *openRequest) bool { return one.isOpen() && one.requestID == requestID })
	if at < 0 {
		return nil
	}
	taken := d.requests[at]
	d.requests = slices.Delete(d.requests, at, at+1)
	return taken
}

// isOpen is true while the request waits for the user.
func (r *openRequest) isOpen() bool { return r.answer == nil }

// takeRequests takes those that match off the requests that wait for the user.
func (d *driver) takeRequests(match func(*openRequest) bool) []*openRequest {
	var taken, others []*openRequest
	for _, one := range d.requests {
		if one.isOpen() && match(one) {
			taken = append(taken, one)
		} else {
			others = append(others, one)
		}
	}
	d.requests = others
	return taken
}

// dropAnswers forgets the answers that wait for a slot and that nobody waits for any more.
func (d *driver) dropAnswers(match func(*openRequest) bool) {
	d.requests = slices.DeleteFunc(d.requests, func(one *openRequest) bool { return !one.isOpen() && match(one) })
}

// forwardAnswers hands the agent the answers that waited for a slot, once the session waits for none:
// it took one, or what it asked for it no longer needs one for.
func (d *driver) forwardAnswers() {
	if d.status == proto.SessionStatusQueued {
		return
	}
	answered := slices.DeleteFunc(slices.Clone(d.requests), (*openRequest).isOpen)
	d.dropAnswers(func(*openRequest) bool { return true })
	for _, one := range answered {
		d.forwardDecision(one, one.answer.decision, one.answer.message)
	}
}

// unheldRequest is a request no agent waits on here. One the log still has open belongs to an agent
// that is gone: the answer is still recorded, so that its card closes.
func (d *driver) unheldRequest(requestID string) (*openRequest, error) {
	resolved, found, err := d.m.store.PermissionResolved(d.ctx, d.id, requestID)
	switch {
	case err != nil:
		return nil, err
	case !found:
		return nil, missing("unknown permission request %s", requestID)
	case resolved:
		return nil, conflict("this permission request was already answered")
	}
	all, err := d.m.store.OpenPermissions(d.ctx, &d.id)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(all, func(open store.OpenPermission) bool { return open.RequestID == requestID })
	if at < 0 {
		return &openRequest{agentID: d.leadID()}, nil
	}
	return &openRequest{eventID: all[at].EventID, agentID: all[at].AgentID}, nil
}

// forwardDecision hands a decision to the agent. An allow also opens the repos the request reached
// into, when the agent was not started with them: it then stops asking about every file there.
func (d *driver) forwardDecision(open *openRequest, decision proto.PermissionDecision, message *string) {
	if d.agent.handle == nil {
		return
	}
	// The agent CLI is told of one call: the session's rule is Calin's.
	if decision == proto.PermissionDecisionAllowSession {
		decision = proto.PermissionDecisionAllow
	}
	var grants []agents.DirGrant
	if decision == proto.PermissionDecisionAllow {
		grants = d.newGrants(open.repos)
	}
	if len(grants) > 0 {
		message = nil
	}
	// An agent that is gone says so on its output, which is handled there.
	_ = d.agent.handle.Send(agents.Decision{RequestID: open.requestID, Decision: decision, Message: message, Grants: grants})
}

func (d *driver) newGrants(repos []int) []agents.DirGrant {
	var grants []agents.DirGrant
	for _, at := range repos {
		repo := d.repos[at]
		if d.agent.granted[repo.ID] {
			continue
		}
		d.agent.granted[repo.ID] = true
		grants = append(grants, agents.DirGrant{Dir: repo.Path, Write: repo.Mode != proto.RepoModeRead})
	}
	return grants
}

// expirePermissions closes every request still waiting for the user.
func (d *driver) expirePermissions() error {
	for _, open := range d.takeRequests(func(*openRequest) bool { return true }) {
		if err := d.expire(open); err != nil {
			return err
		}
	}
	return nil
}

// endRequests closes what was asked for in a turn that ends. The runner voids what the lead asks; the
// subagents that go on after the turn are answered as if they asked now: between turns.
func (d *driver) endRequests() error {
	d.dropAnswers(func(request *openRequest) bool { return !d.isSubagents(request) })
	for _, request := range d.takeRequests(d.isSubagents) {
		if err := d.decided(request, proto.PermissionDecisionDeny, proto.DecisionSourceExpired, new(noTurnToAsk)); err != nil {
			return err
		}
	}
	return d.expirePermissions()
}

// isSubagents is true for a request of a subagent that is open.
func (d *driver) isSubagents(request *openRequest) bool {
	return request.agentID != nil && slices.Contains(slices.Collect(maps.Values(d.agent.subagents)), *request.agentID)
}

// permissionVoid closes a request that nobody waits for any more.
func (d *driver) permissionVoid(requestID string) error {
	open := d.takeRequest(requestID)
	if open == nil {
		return nil
	}
	if err := d.expire(open); err != nil {
		return err
	}
	return d.resumeIfWaiting()
}

func (d *driver) expire(open *openRequest) error {
	_, err := d.append(byAgent(open.agentID, expired(open.requestID), &open.eventID))
	return err
}

// expireQuestion closes the question nobody answered: the session ended first.
func (d *driver) expireQuestion() error {
	open := d.question
	if open == nil {
		return nil
	}
	d.question = nil
	_, err := d.append(byAgent(open.AgentID, unanswered(open.QuestionID), &open.EventID))
	return err
}
