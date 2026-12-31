package manager

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"calin/internal/containers"
	"calin/internal/core"
	"calin/internal/proto"
)

// shelf is a container engine without a machine.
type shelf struct {
	held []containers.Container
	// stuck are the ids it fails to remove.
	stuck []string
	// meanwhile happens while it removes one.
	meanwhile func()
}

func (s *shelf) List(context.Context) []containers.Container { return slices.Clone(s.held) }

func (s *shelf) at(engine, id string) int {
	return slices.IndexFunc(s.held, func(c containers.Container) bool { return c.ID == id && c.Engine == engine })
}

func (s *shelf) Get(_ context.Context, engine, id string) (containers.Container, error) {
	at := s.at(engine, id)
	if at < 0 {
		return containers.Container{}, errors.New("podman: no such container")
	}
	return s.held[at], nil
}

func (s *shelf) Remove(_ context.Context, engine, id string) error {
	if slices.Contains(s.stuck, id) {
		return errors.New("podman: it has dependent containers")
	}
	if s.meanwhile != nil {
		s.meanwhile()
	}
	s.held = slices.Delete(s.held, s.at(engine, id), s.at(engine, id)+1)
	return nil
}

func (s *shelf) put(name, session string) containers.Container {
	c := containers.Container{ID: strings.Repeat(name, 64)[:64], Engine: "podman", Name: name, Image: "postgres:17", Session: session, Running: true}
	s.held = append(s.held, c)
	return c
}

func (s *shelf) ids() []string {
	ids := []string{}
	for _, c := range s.held {
		ids = append(ids, c.ID)
	}
	return ids
}

// containerTasks is a task with a child, and another task, each with a container.
type containerTasks struct {
	*fixture
	*shelf
	root, child, other          string
	rootsOwn, childs, elsewhere containers.Container
}

func startWithContainers(t *testing.T) *containerTasks {
	t.Helper()
	held := &shelf{}
	f := start(t, t.TempDir(), options{config: func(c *Config) { c.Containers = held }})
	tree := f.tree(proto.PermissionModeAutonomous)
	child := tree.dispatch("Write docs")
	for _, one := range []*played{tree.root, child} {
		contains(t, *one.params.SystemPrompt, "`--label calin.session="+one.id+"`")
	}
	child.endLastTurn()
	f.untilLabel(tree.root.id, 0, "message_received:report")
	tree.root.endTurn()
	tree.root.message()
	tree.root.endLastTurn()
	other, agent := f.puppet("other")
	f.settleTurn(agent)
	return &containerTasks{fixture: f, shelf: held, root: tree.root.id, child: child.id, other: other,
		rootsOwn: held.put("a", tree.root.id), childs: held.put("b", child.id), elsewhere: held.put("c", other)}
}

func (c *containerTasks) listed(task *string) []string {
	c.t.Helper()
	plan, err := c.m.CleanupPlan(c.ctx, task)
	check(c.t, err)
	ids := []string{}
	for _, one := range plan.Containers {
		ids = append(ids, one.ID)
	}
	return ids
}

func (c *containerTasks) remove(scope proto.CleanupScope, asked ...proto.CleanupContainerTarget) []string {
	c.t.Helper()
	result, err := c.m.CleanUp(c.ctx, proto.CleanupRequest{Scope: scope, Containers: asked})
	check(c.t, err)
	equal(c.t, len(result.Items), 0)
	said := []string{}
	for at, one := range result.Containers {
		equal(c.t, one.ID, asked[at].ID)
		said = append(said, orEmpty(one.Refused))
	}
	return said
}

func targetOf(c containers.Container) proto.CleanupContainerTarget {
	return proto.CleanupContainerTarget{ID: c.ID, Engine: c.Engine, SessionID: c.Session}
}

func (c *containerTasks) ofTask(id string) proto.CleanupScope {
	return &proto.CleanupScopeTask{SessionID: id}
}

func TestATaskListsItsContainersAndThoseOfItsChildren(t *testing.T) {
	c := startWithContainers(t)
	c.put("d", "")
	c.put("e", unknownID)
	equal(t, c.listed(&c.root), []string{c.rootsOwn.ID, c.childs.ID})
	equal(t, c.listed(&c.child), []string{c.rootsOwn.ID, c.childs.ID})
	equal(t, c.listed(&c.other), []string{c.elsewhere.ID})
	equal(t, c.listed(nil), []string{})
	check(t, c.archive(c.root, true))
	equal(t, c.listed(nil), []string{c.rootsOwn.ID, c.childs.ID})
	c.held[1].AutoRemove = true
	plan, err := c.m.CleanupPlan(c.ctx, nil)
	check(t, err)
	equal(t, plan.Containers[1], proto.CleanupContainer{ID: c.childs.ID, Engine: "podman", Name: "b", Image: "postgres:17", Running: true, AutoRemove: true, SessionID: c.child, SessionTitle: "Write docs"})
	_, err = c.m.CleanupPlan(c.ctx, new(unknownID))
	refused(t, err, core.NotFound, "")
}

func TestOnlyTheConfirmedContainersOfAnArchivedTaskAreRemoved(t *testing.T) {
	c := startWithContainers(t)
	scope := c.ofTask(c.root)
	equal(t, c.remove(scope, targetOf(c.childs)), []string{"its task is not archived"})
	equal(t, len(c.held), 3)
	check(t, c.archive(c.root, true))
	check(t, c.archive(c.other, true))
	equal(t, c.remove(scope, targetOf(c.elsewhere)), []string{"not part of this clean-up"})
	equal(t, c.remove(scope), []string{})
	equal(t, len(c.held), 3)
	equal(t, c.remove(scope, targetOf(c.childs)), []string{""})
	equal(t, c.ids(), []string{c.rootsOwn.ID, c.elsewhere.ID})
	equal(t, c.remove(scope, targetOf(c.childs)), []string{"podman: no such container"})
	equal(t, c.remove(&proto.CleanupScopeUnused{}, targetOf(c.elsewhere)), []string{""})
	equal(t, c.ids(), []string{c.rootsOwn.ID})
}

func TestAContainerWhoseLabelChangedStays(t *testing.T) {
	c := startWithContainers(t)
	check(t, c.archive(c.root, true))
	for _, now := range []string{"", c.child, c.other, unknownID} {
		c.held[0].Session = now
		equal(t, c.remove(c.ofTask(c.root), targetOf(c.rootsOwn)), []string{"its label no longer names this task"})
	}
	unknown := targetOf(c.rootsOwn)
	unknown.SessionID = unknownID
	equal(t, c.remove(c.ofTask(c.root), unknown), []string{"not part of this clean-up"})
	equal(t, len(c.held), 3)
}

func TestAContainerThatCannotBeRemovedStopsNoOther(t *testing.T) {
	c := startWithContainers(t)
	check(t, c.archive(c.root, true))
	c.stuck = []string{c.rootsOwn.ID}
	equal(t, c.remove(c.ofTask(c.root), targetOf(c.rootsOwn), targetOf(c.childs)), []string{"podman: it has dependent containers", ""})
	equal(t, c.ids(), []string{c.rootsOwn.ID, c.elsewhere.ID})
	check(t, c.archive(c.root, false))
	equal(t, c.remove(c.ofTask(c.root), targetOf(c.rootsOwn)), []string{"its task is not archived"})
}

func TestTheContainersOfAnImportedTaskAreLeftAlone(t *testing.T) {
	c := startWithContainers(t)
	check(t, c.archive(c.root, true))
	c.shutdown()
	for _, id := range []string{c.root, c.child} {
		writeFile(t, c.m.store.Home().SessionDir(id), "imported.json", "{}")
	}
	c.fixture = c.restart(options{config: func(config *Config) { config.Containers = c.shelf }})
	equal(t, c.listed(nil), []string{})
	equal(t, c.listed(&c.root), []string{})
	equal(t, c.remove(&proto.CleanupScopeUnused{}, targetOf(c.rootsOwn)), []string{"not part of this clean-up"})
	equal(t, len(c.held), 3)
}

func TestATaskUnarchivedWhileContainersGoKeepsItsWorktree(t *testing.T) {
	c := startWithContainers(t)
	check(t, c.archive(c.root, true))
	check(t, c.archive(c.other, true))
	scope := &proto.CleanupScopeUnused{}
	plan, err := c.m.CleanupPlan(c.ctx, nil)
	check(t, err)
	var items []proto.CleanupTarget
	for _, one := range cleanupTargets(plan) {
		if one.SessionID == c.root {
			items = append(items, one)
		}
	}
	equal(t, len(items), 1)
	c.meanwhile = func() { check(t, c.archive(c.root, false)) }
	result, err := c.m.CleanUp(c.ctx, proto.CleanupRequest{Scope: scope, Items: items, DiscardUnsaved: true, Containers: []proto.CleanupContainerTarget{targetOf(c.elsewhere)}})
	check(t, err)
	equal(t, orEmpty(result.Containers[0].Refused), "")
	contains(t, orEmpty(result.Items[0].Refused), "archived")
}

func TestNoTurnStartsWhileTheContainerOfItsSessionGoes(t *testing.T) {
	c := startWithContainers(t)
	check(t, c.archive(c.root, true))
	c.meanwhile = func() {
		soon, cancel := context.WithTimeout(c.ctx, 100*time.Millisecond)
		defer cancel()
		equal(t, errors.Is(c.m.tell(soon, c.child, func(*driver) error { return nil }), context.DeadlineExceeded), true)
	}
	equal(t, c.remove(c.ofTask(c.root), targetOf(c.childs)), []string{""})
}

func TestTheContainerOfASessionAtWorkStays(t *testing.T) {
	c := startWithContainers(t)
	c.send(c.child, "go on")
	c.untilLabel(c.child, 0, "session_status:running")
	c.archiveUnchecked(c.root)
	equal(t, c.remove(c.ofTask(c.root), targetOf(c.childs)), []string{"its session is running"})
}
