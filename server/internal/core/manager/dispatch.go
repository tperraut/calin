package manager

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/settings"
	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/proto"
)

// ChildSpec is what a child session runs on where its parent's choice is not to stand.
type ChildSpec struct {
	Runner, Model *string
	Effort        *proto.Effort
	Role          *string
}

// Dispatched is a child session that was started, and where it starts in each repo it was given.
type Dispatched struct {
	Session proto.Session
	Repos   []DispatchedRepo
}

type DispatchedRepo struct {
	Name string
	// Commit is where the child's branch starts.
	Commit string
	// Dirty is true when the parent has work there that is not in that commit.
	Dirty bool
}

// childOrder is a dispatch whose words were checked.
type childOrder struct {
	title, brief string
	// repos names those the child is given; nil for every `write` repo of the parent.
	repos                     []string
	choice                    choice
	role, instructions, agent *string
	// cause is the parent's event the dispatch follows from; nil for the agent's tool call.
	cause *string
}

func isOneLine(title string) bool { return title != "" && !strings.ContainsAny(title, "\n\r") }

// AgentDispatch starts a child session for the agent: a new session with the parent's permission
// mode, on the parent's runner, model and effort where spec names no other, whose prompt is brief
// and whose branch in each given repo starts at the parent's current commit there (the "Child
// sessions" semantics in `calin-proto/src/api.rs`). repos names a subset of the parent's `write`
// repos; all of them when nil.
//
// Invalid for a blank title or brief and for a repo that is not attached `write`; Missing for a
// repo the parent does not have; Conflict when the agent's session is a child whose role may not
// dispatch, when it is as deep below the root as sessions go, when as many of its children as may
// are still running, and when it is over.
func (m *Manager) AgentDispatch(ctx context.Context, agent core.AgentRef, title, brief string, repos []string, spec ChildSpec) (*Dispatched, error) {
	order := childOrder{
		title:  strings.TrimSpace(title),
		brief:  strings.TrimSpace(brief),
		repos:  slices.Clone(repos),
		choice: choice{runner: spec.Runner, model: spec.Model, effort: core.ClonePtr(spec.Effort)},
	}
	if name := settings.Filled(spec.Role); name != nil {
		role, err := findRole(settings.Roles(m.Settings()), *name)
		if err != nil {
			return nil, err
		}
		order.choice.apply(role)
		order.role, order.agent, order.instructions = &role.Name, role.Agent, settings.Filled(&role.Instructions)
	}
	if !isOneLine(order.title) {
		return nil, invalid("the title must be one line that is not blank")
	}
	if order.brief == "" {
		return nil, invalid("the brief must not be blank")
	}
	order.choice.runner, order.choice.model = settings.Filled(order.choice.runner), settings.Filled(order.choice.model)
	if order.choice.model != nil {
		if err := settings.CheckModel(*order.choice.model); err != nil {
			return nil, err
		}
	}
	return ask(ctx, m, agent.SessionID, func(d *driver) (*Dispatched, error) { return d.dispatch(agent.AgentID, &order) })
}

func (d *driver) dispatch(agentID string, order *childOrder) (*Dispatched, error) {
	if err := d.mayDispatch(); err != nil {
		return nil, err
	}
	given, err := d.childRepos(order.repos)
	if err != nil {
		return nil, err
	}
	startPoints, dispatched, err := d.startPoints(given)
	if err != nil {
		return nil, err
	}
	setup := store.SessionSetup{
		TaskPreferences: d.setup.TaskPreferences,
		Role:            order.role,
		Instructions:    order.instructions,
		Dispatch: &store.Dispatch{
			ParentSessionID: d.id,
			RootSessionID:   d.rootSessionID,
			AgentID:         agentID,
			LeadAgentID:     d.m.ids.Next(),
			MessageID:       d.m.ids.Next(),
			StartPoints:     startPoints,
		},
	}
	for _, repo := range given {
		setup.Repos = append(setup.Repos, proto.AttachRepoRequest{RepoID: repo.RepoID, Mode: new(proto.RepoModeWrite)})
	}
	// Holds the repos in place until the child that is given them has them.
	release, err := d.m.repos.Reserve(repoIDs(setup.Repos))
	if err != nil {
		return nil, err
	}
	repos := reservation(release)
	started := false
	defer func() {
		if !started {
			repos.release()
		}
	}()
	runner, err := d.childChoice(order, &setup)
	if err != nil {
		return nil, err
	}
	child, sent, err := d.createChild(order, runner, setup)
	if err != nil {
		return nil, err
	}
	// The child's driver is new and waits on nobody: it answers as soon as the brief is in its log.
	started = true
	detail, err := d.m.start(d.ctx, child, launchOrder{runner: runner, repos: repos, brief: sent})
	if err != nil {
		return nil, err
	}
	return &Dispatched{Session: detail.Session, Repos: dispatched}, nil
}

// childChoice settles what the child runs on, and puts it in setup. The parent's model and effort
// mean nothing to another runner.
func (d *driver) childChoice(order *childOrder, setup *store.SessionSetup) (agents.Runner, error) {
	runner, err := d.childRunner(order.choice.runner)
	if err != nil {
		return nil, err
	}
	if order.role != nil {
		if setup.Agent, err = d.m.roleAgent(*order.role, order.agent, runner.ID()); err != nil {
			return nil, err
		}
	}
	model, effort := order.choice.model, order.choice.effort
	if order.choice.runner == nil || *order.choice.runner == d.runnerID {
		if model == nil {
			model = d.setup.Model
		}
		if effort == nil {
			effort = d.setup.Effort
		}
	}
	setup.Effort = effort
	setup.Model, err = d.dispatchModel(runner, model)
	return runner, err
}

// createChild creates the child session and records its brief as sent.
func (d *driver) createChild(order *childOrder, runner agents.Runner, setup store.SessionSetup) (string, *brief, error) {
	// The root's setting as it is now, which the user may have changed.
	root, err := d.m.store.Session(d.ctx, d.rootSessionID)
	if err != nil {
		return "", nil, err
	}
	child, err := d.m.store.CreateSession(d.ctx, &store.NewSession{
		Title:          order.title,
		Prompt:         order.brief,
		Runner:         runner.ID(), // In dry run, the mock.
		PermissionMode: d.permissionMode,
		AutoResume:     root.Session.AutoResume,
		SessionSetup:   setup,
	})
	if err != nil {
		return "", nil, err
	}
	message := proto.AgentMessage{
		ID:            setup.Dispatch.MessageID,
		Kind:          proto.MessageKindDispatch,
		FromSessionID: d.id,
		FromAgentID:   &setup.Dispatch.AgentID,
		ToSessionID:   child.ID,
		ToAgentID:     &setup.Dispatch.LeadAgentID,
		Body:          order.brief,
		TS:            nowMS(),
	}
	cause := order.cause
	if cause == nil {
		cause = d.toolCause("dispatch")
	}
	sent, err := d.append(byAgent(message.FromAgentID, &proto.EventMessageSent{Message: message}, cause))
	if err != nil {
		return "", nil, err
	}
	return child.ID, &brief{message, sent.ID}, nil
}

// mayHaveChildren is true for a root session, and for a child whose role may dispatch.
func (d *driver) mayHaveChildren() bool {
	if d.setup.Dispatch == nil {
		return true
	}
	return d.setup.Role != nil && slices.ContainsFunc(settings.Roles(d.m.settings.Get()), func(role proto.Role) bool {
		return role.Name == *d.setup.Role && role.CanDispatch != nil && *role.CanDispatch
	})
}

// mayDispatch refuses a dispatch the "Child sessions" semantics do not allow: from a child whose
// role may not dispatch, from a session that is over, from one too deep in the tree, or past the
// running children's limit.
func (d *driver) mayDispatch() error {
	if !d.mayHaveChildren() {
		return conflict("this session is a child session whose role may not dispatch. Do the work yourself, or say in your report what else should be dispatched.")
	}
	inEffect := d.m.settings.Get()
	if isClosed(d.status) {
		return closedError(d.status)
	}
	sessions, err := d.m.store.Sessions(d.ctx)
	if err != nil {
		return err
	}
	parents := map[string]string{}
	running := 0
	for _, session := range sessions {
		if session.ParentSessionID == nil {
			continue
		}
		parents[session.ID] = *session.ParentSessionID
		if *session.ParentSessionID == d.id && !session.Status.IsSettled() {
			running++
		}
	}
	// The hops up to the root; bounded, so that a broken link cannot loop.
	depth, maxDepth := 0, settings.MaxDepth(inEffect)
	for id := parents[d.id]; id != "" && depth < maxDepth; id = parents[id] {
		depth++
	}
	if depth >= maxDepth {
		return conflict("this session is %d levels below the task, which is as deep as sessions go: it cannot dispatch. Do the work yourself, or say in your report what else should be dispatched.", depth)
	}
	if running >= settings.MaxChildren(inEffect) {
		return conflict("%d child sessions of this session are still running, which is the limit. End your turn: their reports arrive as messages. Dispatch again once one of them has reported.", running)
	}
	return nil
}

// childRunner is the runner a child runs on: the one named, else the session's own.
func (d *driver) childRunner(named *string) (agents.Runner, error) {
	if named == nil {
		if runner := d.sessionRunner(); runner != nil {
			return runner, nil
		}
		return nil, conflict("runner %s is not available", d.runnerID)
	}
	if runner := d.m.registry.Resolve(named); runner != nil {
		return runner, nil
	}
	return nil, invalid("unknown runner %s; this server has %s", *named, strings.Join(d.m.registry.IDs(), ", "))
}

// childRepos are the repos a child is given: the named ones, which must be `write` repos of this
// session, or every `write` repo of it.
func (d *driver) childRepos(names []string) ([]proto.SessionRepo, error) {
	var given []proto.SessionRepo
	if names == nil {
		for _, repo := range d.repos {
			if repo.Mode == proto.RepoModeWrite {
				given = append(given, repo)
			}
		}
		return given, nil
	}
	for _, name := range names {
		name = strings.TrimSpace(name)
		at := slices.IndexFunc(d.repos, func(repo proto.SessionRepo) bool { return repo.Name == name })
		if at < 0 {
			return nil, missing("no repository named %s is attached to this session. Attached: %s. Attach it first with attach_repo if the child needs it.", name, listed(d.repos))
		}
		repo := d.repos[at]
		if repo.Mode != proto.RepoModeWrite {
			return nil, invalid("%s is attached to this session in %s mode. A child session can only be given repositories attached in write mode, because it works on a branch of its own.", name, repo.Mode)
		}
		if !slices.ContainsFunc(given, func(known proto.SessionRepo) bool { return known.ID == repo.ID }) {
			given = append(given, repo)
		}
	}
	return given, nil
}

// listed names the repos as `a, b and c`, for a sentence that says what there is.
func listed(repos []proto.SessionRepo) string {
	if len(repos) == 0 {
		return "none"
	}
	names := make([]string, len(repos))
	for i, repo := range repos {
		names[i] = repo.Name
	}
	last := len(names) - 1
	if last == 0 {
		return names[0]
	}
	return strings.Join(names[:last], ", ") + " and " + names[last]
}

// startPoints is where a child starts in each of repos: the commit each is at, by repo id, and what
// the dispatching agent is told of each. Nothing is committed on the agent's behalf: the child
// starts from the last commit, and the agent is told when that leaves work behind.
func (d *driver) startPoints(repos []proto.SessionRepo) (map[string]string, []DispatchedRepo, error) {
	commits := map[string]string{}
	dispatched := make([]DispatchedRepo, 0, len(repos))
	for _, repo := range repos {
		commit, err := git.HeadCommit(d.ctx, repo.Path)
		if err != nil {
			return nil, nil, core.GitFailure(err)
		}
		dirty, err := git.IsDirty(d.ctx, repo.Path)
		if err != nil {
			return nil, nil, core.GitFailure(err)
		}
		commits[repo.RepoID] = commit
		dispatched = append(dispatched, DispatchedRepo{Name: repo.Name, Commit: commit, Dirty: dirty})
	}
	return commits, dispatched, nil
}

// AgentCancelChild cancels, at once, a child session the agent dispatched (`cancel_child`): the
// child stops and reports that it was stopped, as when the user stops it, then every session below
// it still at work stops without a report. The child goes first, so that one that came to rest
// meanwhile is refused with everything below it intact.
//
// Missing for an id that is no session of the agent's team; Conflict for the agent's own session,
// for any session the agent did not dispatch itself, and for a child that already came to rest or
// is over.
func (m *Manager) AgentCancelChild(ctx context.Context, agent core.AgentRef, childID string) error {
	sessions, err := m.store.Sessions(ctx)
	if err != nil {
		return err
	}
	child, err := ownChild(sessions, agent.SessionID, strings.TrimSpace(childID))
	if err != nil {
		return err
	}
	setup, err := m.store.Setup(ctx, child.ID)
	if err != nil {
		return err
	}
	if setup.Dispatch == nil || setup.Dispatch.AgentID != agent.AgentID {
		return conflict("%s (\"%s\") was dispatched by another agent of your session: only the agent that dispatched a session may cancel it", child.ID, child.Title)
	}
	if err := m.stopOne(ctx, child.ID, stopByParent); err != nil {
		return err
	}
	return m.stopDescendants(ctx, child.ID)
}

func sessionByID(sessions []proto.Session, id string) *proto.Session {
	at := slices.IndexFunc(sessions, func(session proto.Session) bool { return session.ID == id })
	if at < 0 {
		return nil
	}
	return &sessions[at]
}

// teammates are the other sessions of the caller's tree, newest first.
func teammates(sessions []proto.Session, rootID, callerID string) []proto.Session {
	var team []proto.Session
	for _, session := range sessions {
		if session.RootSessionID == rootID && session.ID != callerID {
			team = append(team, session)
		}
	}
	return team
}

func atWorkLine(session *proto.Session) string {
	return session.ID + " (\"" + session.Title + "\", " + string(session.Status) + ")"
}

func ownChild(sessions []proto.Session, callerID, id string) (*proto.Session, error) {
	if id == callerID {
		return nil, conflict("that is your own session: cancel_child cancels a child session you dispatched")
	}
	caller := sessionByID(sessions, callerID)
	var target *proto.Session
	if caller != nil {
		target = sessionByID(teammates(sessions, caller.RootSessionID, callerID), id)
	}
	if target == nil {
		return nil, missing("%s is not a child session you dispatched. %s", id, childrenAtWork(sessions, callerID))
	}
	if samePtr(target.ParentSessionID, &callerID) {
		return target, nil
	}
	why := "is the task's lead session: only the user can stop it"
	switch {
	case samePtr(caller.ParentSessionID, &id):
		why = "is the session that dispatched you: report to it, or send it a note"
	case target.ParentSessionID != nil:
		if parent := sessionByID(sessions, *target.ParentSessionID); parent != nil {
			why = "was dispatched by \"" + parent.Title + "\" (session " + parent.ID + "), not by you: only the agent that dispatched a session may cancel it. Ask that session with send_message"
		}
	}
	return nil, conflict("%s (\"%s\") %s", target.ID, target.Title, why)
}

func childrenAtWork(sessions []proto.Session, parentID string) string {
	var atWork []string
	for _, session := range slices.Backward(sessions) {
		if samePtr(session.ParentSessionID, &parentID) && !session.Status.IsSettled() {
			atWork = append(atWork, atWorkLine(&session))
		}
	}
	if len(atWork) == 0 {
		return "You have no child session at work."
	}
	return "Your child sessions at work: " + strings.Join(atWork, ", ") + "."
}

func isLongerThan(text string, characters int) bool { return utf8.RuneCountInString(text) > characters }
