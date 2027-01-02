package manager

import (
	"fmt"
	"iter"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

// A storm is a random sequence of what the user, the clock, the server and a scripted agent do to one
// session, then a calm in which everybody finishes what is open. Whatever the sequence: no message is
// done twice, none is lost unless the log shows its turn was ended, no request stays unanswered while
// its asker lives, and the session comes to rest.

const (
	// stormSeeds is how many of the first seeds the normal suite runs, before stormFound.
	stormSeeds = 80
	// A storm of some 30 steps has about 100 events of 300 bytes, and takes some 50 ms. One past these
	// has run away.
	stormEvents = 2000
	stormLog    = 4 << 20
	stormTime   = 20 * time.Second
	stormHeap   = 512 << 20
	// stormEnv makes TestStorms run that long (`10m`), from seed stormSeeds on.
	stormEnv = "CALIN_TEST_STORMS"
)

// stormFound are seeds that broke a rule before the inbox had every input (654d63d8).
var stormFound = []uint64{
	332, 1888, 1798, 2069, // a limit before the agent said it read the prompt, then an exit or a fallback
	1584,      // a message read while the spent agent stops for a fallback
	1337, 462, // a message sent while the session stops
	474, 797, 272, // an exit while a turn waits for a slot
	2322,            // an interrupt while a subagent asks
	327, 1149, 2014, // a restart while the session waits on a limit
	733,        // a cut turn of a message, after one the agent began by itself
	1633, 2281, // the held turn taken back while it waits for a slot
	15010, // a message taken back from a cut turn that holds another
	26514, // both messages that wait for a slot taken back
	39683, // a restart after a message that let others go first
	52080, // a message read during the wait, then a new one
}

type stormStep struct {
	what string
	dice uint64
}

// stormSteps are what may happen, each as often as it is listed.
var stormSteps = strings.Fields(`send send send send read read read end end end limit limit limit limit-unread
	limit-unread call call call exit exit exit-error exit-error interrupt stop stop resume resume resume sleep
	answer answer ask ask subagent echo other other other other restart withdraw withdraw model
	subagent subagent ask ask answer answer interrupt interrupt`)

// stormUser are those of the user and the clock.
var stormUser = []string{"send", "interrupt", "resume", "answer", "sleep", "withdraw", "model"}

// stormWork are those of an agent that has read something to work on.
var stormWork = []string{"end", "limit", "call", "ask", "subagent"}

func stormOf(seed uint64) []stormStep {
	dice := rand.New(rand.NewPCG(seed, 1))
	steps := []stormStep{{"world", dice.Uint64()}}
	for range 4 + dice.IntN(24) {
		steps = append(steps, stormStep{stormSteps[dice.IntN(len(stormSteps))], dice.Uint64()})
	}
	return steps
}

func TestStorms(t *testing.T) {
	// One at a time: each is a whole server with its store.
	ran := 0
	for seed := range stormsToRun() {
		ran++
		if broken, _ := weather(t, seed, stormOf(seed)); broken != "" {
			steps, trace := shrunk(t, seed, broken)
			t.Errorf("storm %d: %s, in %d steps\n\t%s", seed, broken, steps, strings.Join(trace, "\n\t"))
		}
		if t.Failed() {
			break
		}
	}
	t.Logf("%d storms", ran)
}

func stormsToRun() iter.Seq[uint64] {
	return func(yield func(uint64) bool) {
		lasts, err := time.ParseDuration(os.Getenv(stormEnv))
		if err != nil {
			for seed := range uint64(stormSeeds) {
				if !yield(seed) {
					return
				}
			}
			slices.Values(stormFound)(yield)
			return
		}
		began := time.Now()
		for seed := uint64(stormSeeds); time.Since(began) < lasts && yield(seed); seed++ {
		}
	}
}

// watchStorm ends the tests when a storm runs away: what loops inside the server never comes back to
// the storm, which could then not stop it. It gives what ends the watch.
func watchStorm(seed uint64, dir string) (end func()) {
	over, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		look := time.NewTicker(50 * time.Millisecond)
		defer look.Stop()
		for began := time.Now(); ; {
			select {
			case <-over:
				return
			case <-look.C:
			}
			if size := logSize(dir); size > stormLog {
				panic(fmt.Sprintf("storm %d: endless: its logs hold %d bytes", seed, size))
			}
			if time.Since(began) > stormTime {
				panic(fmt.Sprintf("storm %d: endless: it ran for %s", seed, stormTime))
			}
			var memory runtime.MemStats
			if runtime.ReadMemStats(&memory); memory.HeapAlloc > stormHeap {
				panic(fmt.Sprintf("storm %d: endless: the heap holds %d bytes", seed, memory.HeapAlloc))
			}
		}
	}()
	return func() { close(over); <-ended }
}

func logSize(dir string) (size int64) {
	logs, _ := filepath.Glob(filepath.Join(dir, "sessions", "*", "events.ndjson"))
	for _, log := range logs {
		if info, err := os.Stat(log); err == nil {
			size += info.Size()
		}
	}
	return size
}

// shrunk leaves out every step the same rule breaks without.
func shrunk(t *testing.T, seed uint64, broken string) (int, []string) {
	steps := stormOf(seed)
	rule, _, _ := strings.Cut(broken, ":")
	_, trace := weather(t, seed, steps)
	for at := len(steps) - 1; at > 0; at-- {
		fewer := slices.Delete(slices.Clone(steps), at, at+1)
		if again, shorter := weather(t, seed, fewer); strings.HasPrefix(again, rule+":") {
			steps, trace = fewer, shorter
		}
	}
	return len(steps) - 1, trace
}

// weather runs the steps on fake time. broken is the rule they broke, if any.
func weather(t *testing.T, seed uint64, steps []stormStep) (broken string, trace []string) {
	dir := t.TempDir()
	defer func() { check(t, os.RemoveAll(dir)) }()
	defer watchStorm(seed, dir)()
	synctest.Test(t, func(t *testing.T) {
		inParallel.Store(t, true)
		defer inParallel.Delete(t)
		s := &storm{t: t, dir: dir, talks: map[string]map[int]bool{}, done: map[int]int{}, ended: map[int]bool{}}
		for _, step := range steps {
			if s.broken == "" {
				s.step(step)
			}
		}
		if s.broken == "" {
			s.calm()
		}
		if s.broken != "" {
			s.trace = append(s.trace, labels(s.f.log(s.id))...)
		}
		broken, trace = s.broken, s.trace
	})
	return broken, trace
}

type storm struct {
	t      *testing.T
	dir    string
	f      *fixture
	id     string
	other  string
	auto   bool
	dice   *rand.Rand
	broken string
	trace  []string
	actors []*actor
	asks   []*stormAsk
	// commands are the user's that have not been answered yet.
	commands []<-chan error
	// talks are the conversations by the runner's id: the jobs of the last turn that are not done.
	talks map[string]map[int]bool
	jobs  int
	done  map[int]int
	// ended are the jobs of a turn the user interrupted.
	ended map[int]bool
	// stopped is the last job sent before the user's last stop.
	stopped atomic.Int64
}

type stormAsk struct {
	id       string
	by       *actor
	subagent string
	answered bool
	// void is true once the asker is gone.
	void bool
}

// actor plays an agent as its runner does (`internal/agents/driver.go`): it says when it read a text
// if it takes input mid-turn, and that a turn ended only for one that answers a text.
type actor struct {
	*puppetAgent
	live bool
	talk map[int]bool
	// stdin are the texts it was written and has not read.
	stdin   []string
	working bool
	doing   map[int]bool
	// echoes are the texts it read without having said so yet.
	echoes      int
	call        string
	subagent    string
	interrupted bool
	// refusing is true while its plan has run out.
	refusing bool
	over     bool
}

func (s *storm) breaks(rule, format string, args ...any) {
	if s.broken == "" {
		s.broken = rule + ": " + fmt.Sprintf(format, args...)
	}
}

func (s *storm) note(format string, args ...any) {
	s.trace = append(s.trace, fmt.Sprintf(format, args...))
}

var stormJob = regexp.MustCompile(`job-(\d+);`)

// jobsIn are the jobs a text asks for: after a handoff, those of its last part.
func jobsIn(text string) []int {
	if _, now, found := strings.Cut(text, "\n\nNow:\n\n"); found {
		text = now
	}
	var jobs []int
	for _, found := range stormJob.FindAllStringSubmatch(text, -1) {
		job, _ := strconv.Atoi(found[1])
		jobs = append(jobs, job)
	}
	return jobs
}

func (s *storm) job() string {
	s.jobs++
	return fmt.Sprintf("do job-%d;", s.jobs)
}

func (s *storm) world() {
	s.f = start(s.t, s.dir, options{})
	s.auto = s.dice.IntN(4) > 0
	if s.dice.IntN(5) > 1 {
		s.f.limitTo(1)
	}
	runner, second := livePuppet, "puppet"
	if s.dice.IntN(4) == 0 {
		runner, second = second, runner
	}
	if s.dice.IntN(3) == 0 {
		s.f.fallBackOn(pairOf(second, ""), pairOf(runner, ""))
	}
	wanted := requestIn(proto.PermissionModeAsk, s.job(), runner)
	wanted.AutoResume = &s.auto
	s.id = s.f.create(wanted).Session.ID
	s.settle()
	if s.dice.IntN(2) == 0 {
		// It waits for the slot, and takes it as soon as the session waits for anything.
		s.otherSession()
	}
}

func (s *storm) step(step stormStep) {
	s.dice = rand.New(rand.NewPCG(step.dice, 2))
	s.note("> %s", step.what)
	if slices.Contains(stormUser, step.what) {
		s.readRefused()
	}
	lead := s.lead()
	switch step.what {
	case "world":
		s.world()
	case "send":
		s.send()
	case "interrupt":
		s.command(func() error { return s.f.m.Interrupt(s.f.ctx, s.id) })
	case "stop":
		s.stop()
	case "resume":
		s.command(func() error { return s.f.m.Resume(s.f.ctx, s.id) })
	case "answer":
		s.answer()
	case "withdraw":
		s.withdraw()
	case "model":
		model := []*string{nil, new("small"), new("large")}[s.dice.IntN(3)]
		s.command(func() error { return s.f.m.SetModel(s.f.ctx, s.id, model) })
	case "sleep":
		s.pastReset()
	case "other":
		s.otherSession()
	case "restart":
		s.restart()
	default:
		if lead != nil {
			s.act(lead, step.what)
		}
	}
	s.settle()
	s.endStopped()
}

func (s *storm) act(a *actor, what string) {
	if !a.working && slices.Contains(stormWork, what) {
		s.reads(a)
	}
	switch what {
	case "read":
		s.reads(a)
	case "end":
		if a.working && !s.leadAsks(a) {
			s.ends(a)
		}
	case "limit":
		if a.working {
			s.refuses(a)
		}
	case "limit-unread":
		s.refusesUnread(a)
	case "call":
		s.calls(a)
	case "exit":
		s.exits(a, agents.Exited{})
	case "exit-error":
		s.exits(a, exitedWith("lost"))
	case "echo":
		// Said again when nothing it could be about is unread.
		if a.live && len(a.stdin) == 0 && a.echoes == 0 {
			a.emit(s.t, agents.InputTaken{})
		}
	case "ask":
		s.requests(a)
	case "subagent":
		s.subagents(a)
	}
}

// lead is the agent of the session, if one runs.
func (s *storm) lead() *actor {
	for _, a := range s.actors {
		if a.params.SessionID == s.id {
			return a
		}
	}
	return nil
}

// The user's side.

func (s *storm) command(run func() error) { s.commands = append(s.commands, async(run)) }

func (s *storm) send() {
	text := s.job()
	s.command(func() error { return s.f.message(s.id, text) })
}

// stop ends what was sent before it, for good.
func (s *storm) stop() {
	before := s.jobs
	s.command(func() error {
		err := s.f.m.Stop(s.f.ctx, s.id)
		if err == nil {
			s.stopped.Store(int64(before))
		}
		return err
	})
}

// withdraw takes a message back, if it still can be.
func (s *storm) withdraw() {
	job := 1 + s.dice.IntN(s.jobs)
	for _, event := range s.f.log(s.id) {
		if said, ok := event.Body.(*proto.EventUserMessage); ok && slices.Contains(jobsIn(said.Text), job) {
			if _, err := s.f.m.WithdrawMessage(s.f.ctx, s.id, event.ID); err == nil {
				s.takesBack(job)
			}
		}
	}
}

func (s *storm) answer() {
	open, err := s.f.m.store.OpenPermissions(s.f.ctx, &s.id)
	check(s.t, err)
	if len(open) == 0 {
		return
	}
	decision := proto.PermissionDecisionAllow
	if s.dice.IntN(3) == 0 {
		decision = proto.PermissionDecisionDeny
	}
	s.command(func() error {
		return s.f.m.ResolvePermission(s.f.ctx, s.id, open[0].RequestID, decision, nil)
	})
}

// readRefused has a refused agent read what it was written, and be refused again: it does so at once,
// before the user or the clock can do anything.
func (s *storm) readRefused() {
	for _, a := range slices.Clone(s.actors) {
		for a.refusing && a.alive() && len(a.stdin)+a.echoes > 0 {
			s.reads(a)
			s.settle()
		}
	}
}

// pastReset is long enough for any limit to reset.
func (s *storm) pastReset() {
	time.Sleep(3 * time.Hour)
	s.settle()
	for _, a := range s.actors {
		a.refusing = false
	}
}

// otherSession starts the session that wants the slot too, or has its agent end its turn.
func (s *storm) otherSession() {
	for _, a := range s.actors {
		if a.params.SessionID == s.other {
			if a.working {
				s.ends(a)
			}
			return
		}
	}
	if s.other == "" || atRest(s.f.get(s.other).Session.Status) {
		s.other = s.f.session("something else", "puppet")
	}
}

func (s *storm) restart() {
	s.f = s.f.restart(options{})
	for _, a := range s.actors {
		s.leaves(a)
	}
	s.actors = nil
}

// The agent's side.

func (a *actor) alive() bool { return !a.over && !a.gone.Load() }

func (s *storm) starts(agent *puppetAgent) {
	detail := s.f.get(agent.params.SessionID)
	a := &actor{puppetAgent: agent, doing: map[int]bool{}}
	for _, one := range detail.Agents {
		if one.ID == agent.params.AgentID {
			a.live = one.Runner == livePuppet
		}
	}
	native := orEmpty(agent.params.Resume)
	if native == "" {
		native = fmt.Sprintf("talk-%d", len(s.talks))
		s.talks[native] = map[int]bool{}
	}
	a.talk = s.talks[native]
	s.actors = append(s.actors, a)
	a.emit(s.t, agents.NativeSession{ID: native})
	s.told(a, agents.UserMessage(agent.params.Prompt))
}

func (s *storm) told(a *actor, input agents.Input) {
	if a.params.SessionID == s.id {
		s.note("  told %T%+.60q", input, fmt.Sprint(input))
	}
	switch input := input.(type) {
	case agents.UserMessage:
		a.refusing = false
		a.stdin = append(a.stdin, string(input))
		if !a.live {
			s.reads(a)
		}
	case agents.Decision:
		for _, ask := range s.asks {
			if ask.by == a && ask.id == input.RequestID {
				ask.answered = true
			}
		}
	case agents.Interrupt:
		s.interrupted(a)
	case agents.Stop:
		s.stops(a)
	case agents.Compact:
		s.breaks("compacts", "the agent was asked to compact")
	}
}

func (s *storm) interrupted(a *actor) {
	if !a.working {
		s.reads(a)
	}
	a.interrupted = true
	s.voids(func(ask *stormAsk) bool { return ask.by == a && ask.subagent == "" })
	if a.working && s.dice.IntN(3) > 0 {
		s.ends(a)
	}
}

// stops ends the agent Calin stops: it may read a text first, or not answer at all. Another message of
// the user's may arrive meanwhile.
func (s *storm) stops(a *actor) {
	if a.params.SessionID == s.id && s.dice.IntN(3) == 0 {
		s.send()
		synctest.Wait()
	}
	for a.live && len(a.stdin)+a.echoes > 0 && s.dice.IntN(2) == 0 {
		s.reads(a)
	}
	if s.dice.IntN(4) == 0 {
		time.Sleep(2 * stopGrace)
	} else {
		a.emit(s.t, agents.Exited{})
	}
	s.leaves(a)
}

func (s *storm) leaves(a *actor) {
	if a.interrupted {
		s.cut(a)
	}
	a.over = true
	s.voids(func(ask *stormAsk) bool { return ask.by == a })
}

func (s *storm) voids(gone func(*stormAsk) bool) {
	for _, ask := range s.asks {
		ask.void = ask.void || gone(ask)
	}
}

func (s *storm) reads(a *actor) {
	if a.echoes > 0 {
		a.echoes--
		a.emit(s.t, agents.InputTaken{})
		return
	}
	if len(a.stdin) == 0 {
		return
	}
	s.takes(a)
	if a.live {
		a.emit(s.t, agents.InputTaken{})
	}
	a.working = true
	if a.refusing {
		s.refuses(a)
	}
}

// takes has the agent take the oldest text in.
func (s *storm) takes(a *actor) {
	text := a.stdin[0]
	a.stdin = a.stdin[1:]
	if strings.Contains(text, goOn) {
		maps.Copy(a.doing, a.talk)
	} else if !a.working {
		clear(a.talk)
	}
	for _, job := range jobsIn(text) {
		a.doing[job], a.talk[job] = true, true
	}
}

// ends ends the turn: what the agent read in it is done, or cut by the user's interrupt.
func (s *storm) ends(a *actor) {
	s.returns(a)
	s.finishes(a)
	a.emit(s.t, agents.TurnEnded{})
}

func (s *storm) finishes(a *actor) {
	if a.interrupted {
		s.cut(a)
	}
	for _, job := range slices.Sorted(maps.Keys(a.doing)) {
		delete(a.talk, job)
		if s.ended[job] {
			s.breaks("ended", "job-%d was done after the user ended it", job)
		}
		if s.done[job]++; s.done[job] > 1 {
			s.breaks("twice", "job-%d was done %d times", job, s.done[job])
		}
	}
	s.turnOver(a)
}

// endStopped ends the jobs that were not done when the user stopped the session.
func (s *storm) endStopped() {
	for job := range int(s.stopped.Swap(0)) + 1 {
		if s.done[job] > 0 {
			continue
		}
		s.takesBack(job)
	}
}

// takesBack ends a job for good: no agent is to go on with it.
func (s *storm) takesBack(job int) {
	s.ended[job] = true
	for _, talk := range s.talks {
		delete(talk, job)
	}
}

func (s *storm) cut(a *actor) {
	for job := range a.doing {
		s.ended[job] = true
		delete(a.talk, job)
	}
	clear(a.doing)
}

func (s *storm) turnOver(a *actor) {
	clear(a.doing)
	a.working, a.interrupted = false, false
	s.voids(func(ask *stormAsk) bool { return ask.by == a && ask.subagent == "" })
}

func (s *storm) hit() agents.LimitReached {
	hit := agents.LimitReached{Window: new("five_hour")}
	if s.dice.IntN(4) > 0 {
		hit.ResetsAt = new(time.Now().Add(time.Hour).UnixMilli())
	}
	return hit
}

// refuses ends the turn because the plan ran out: nothing of it is done.
func (s *storm) refuses(a *actor) {
	s.returns(a)
	if a.interrupted {
		s.cut(a)
	}
	a.refusing = true
	s.turnOver(a)
	a.emit(s.t, s.hit(), agents.TurnEnded{})
}

// refusesUnread is a limit that comes before the agent said it read a text: because it says so late,
// or because a turn it began by itself ran out first. Between turns only the limit is said.
func (s *storm) refusesUnread(a *actor) {
	switch {
	case a.working:
		return
	case len(a.stdin) == 0:
		a.emit(s.t, s.hit())
	default:
		if s.dice.IntN(2) == 0 {
			s.takes(a)
			clear(a.doing)
			a.echoes++
		}
		a.emit(s.t, s.hit(), agents.TurnEnded{})
	}
	a.refusing = true
}

func (s *storm) exits(a *actor, exit agents.Exited) {
	if exit.Error == nil {
		s.finishes(a)
	}
	s.leaves(a)
	a.emit(s.t, exit)
}

func (s *storm) calls(a *actor) {
	if a.call != "" {
		s.returns(a)
		return
	}
	if a.working {
		a.call = fmt.Sprintf("t%d", s.dice.Uint64())
		a.emit(s.t, callStarted(a.call))
	}
}

func (s *storm) returns(a *actor) {
	if a.call != "" {
		a.event(s.t, &proto.EventItemCompleted{Item: toolItem(a.call, proto.ToolKindExecute, proto.ItemStatusCompleted)})
		a.call = ""
	}
}

func (s *storm) leadAsks(a *actor) bool {
	return slices.ContainsFunc(s.asks, func(ask *stormAsk) bool {
		return ask.by == a && ask.subagent == "" && !ask.answered && !ask.void
	})
}

func (s *storm) requests(a *actor) {
	ask := &stormAsk{id: fmt.Sprintf("p%d", len(s.asks)), by: a}
	wanted := askFor(ask.id, "")
	if a.subagent != "" && (!a.working || s.dice.IntN(2) == 0) {
		ask.subagent = a.subagent
		wanted.Subagent = &ask.subagent
	} else if !a.working || s.leadAsks(a) {
		return
	}
	s.asks = append(s.asks, ask)
	a.emit(s.t, wanted)
}

func (s *storm) subagents(a *actor) {
	if a.subagent != "" {
		s.voids(func(ask *stormAsk) bool { return ask.by == a && ask.subagent == a.subagent })
		a.emit(s.t, agents.SubagentEnded{Key: a.subagent, OK: true})
		a.subagent = ""
		return
	}
	if a.working {
		a.subagent = fmt.Sprintf("s%d", s.dice.Uint64())
		a.emit(s.t, agents.SubagentStart{Key: a.subagent, Role: "general-purpose"})
	}
}

// settle lets every agent hear what it was told, until nobody is told anything more.
func (s *storm) settle() {
	for range 100 {
		synctest.Wait()
		if s.id != "" && s.f.get(s.id).Session.HeadSeq > stormEvents {
			s.breaks("endless", "the session has more than %d events", stormEvents)
			return
		}
		if s.hears() {
			continue
		}
		s.commands = slices.DeleteFunc(s.commands, func(done <-chan error) bool {
			select {
			case err := <-done:
				if err != nil && !core.IsKind(err, core.Conflict) {
					s.breaks("refused", "%v", err)
				}
				return true
			default:
				return false
			}
		})
		if len(s.commands) > 0 {
			s.breaks("hangs", "a command of the user's got no answer")
		}
		return
	}
	s.breaks("restless", "the agents are told things without end")
}

func (s *storm) hears() bool {
	select {
	case agent := <-s.f.starts:
		s.starts(agent)
		return true
	default:
	}
	s.actors = slices.DeleteFunc(s.actors, func(a *actor) bool {
		if a.alive() {
			return false
		}
		s.leaves(a)
		return true
	})
	for _, a := range s.actors {
		select {
		case <-a.io.Ready():
			s.told(a, a.io.Receive())
			return true
		default:
		}
	}
	return false
}

// calm has everybody finish what is open, then checks what became of it.
func (s *storm) calm() {
	s.note("> calm")
	for range 200 {
		s.settle()
		if s.broken != "" {
			return
		}
		if !s.calms() {
			s.judge()
			return
		}
	}
	s.breaks("restless", "the session never comes to rest")
}

// calms does one thing that is left to do, and is false when nothing is.
func (s *storm) calms() bool {
	open, err := s.f.m.store.OpenPermissions(s.f.ctx, &s.id)
	check(s.t, err)
	if len(open) > 0 {
		s.answer()
		return true
	}
	for _, a := range s.actors {
		switch {
		case s.leadAsks(a):
			// Nobody can answer it any more: judged below.
		case len(a.stdin)+a.echoes > 0:
			s.reads(a)
			return true
		case a.working:
			s.ends(a)
			return true
		}
	}
	return s.goesOnAfterLimit()
}

func (s *storm) goesOnAfterLimit() bool {
	detail := s.f.get(s.id)
	if !waitsOnLimit(&detail.Session) {
		return false
	}
	armed := s.f.m.autoResumes.get(s.id)
	s.pastReset()
	if detail = s.f.get(s.id); !waitsOnLimit(&detail.Session) {
		return true
	}
	if s.auto && armed != nil {
		s.breaks("waits", "automatic resume did not come")
		return true
	}
	s.command(func() error { return s.f.m.Resume(s.f.ctx, s.id) })
	s.settle()
	if detail = s.f.get(s.id); waitsOnLimit(&detail.Session) {
		s.breaks("waits", "the user's resume did nothing")
	}
	return true
}

func (s *storm) judge() {
	for _, ask := range s.asks {
		if !ask.void && !ask.answered {
			s.breaks("unanswered", "%s was never answered (subagent %q)", ask.id, ask.subagent)
		}
	}
	if status := s.f.get(s.id).Session.Status; !status.IsSettled() {
		s.breaks("waits", "the session is %s and nothing is left to happen", status)
	}
	log := s.f.log(s.id)
	for job := 1; job <= s.jobs; job++ {
		s.judgeJob(job, log)
	}
}

// judgeJob checks a message against the log: one the agent did is not said to wait, and one it did not
// do was ended by the user or with the session.
func (s *storm) judgeJob(job int, log []*proto.Event) {
	at := slices.IndexFunc(log, func(event *proto.Event) bool {
		said, ok := event.Body.(*proto.EventUserMessage)
		return ok && slices.Contains(jobsIn(said.Text), job)
	})
	if at < 0 {
		s.breaks("lost", "job-%d is not in the log", job)
		return
	}
	over := s.ended[job]
	message := userMessage{}
	for _, event := range log[at:] {
		if queued, again := event.Body.(*proto.EventInputQueued); again && queued.InputID == log[at].ID {
			message = userMessage{}
		}
		message.follow(event.Body, log[at].ID)
		over = over || isStatus(proto.SessionStatusFailed)(event) || isStatus(proto.SessionStatusCancelled)(event)
	}
	switch {
	case s.done[job] == 0 && !over:
		s.breaks("lost", "job-%d was never done", job)
	case s.done[job] > 0 && message.queued && !message.handed:
		s.breaks("waits", "job-%d is done and still said to wait", job)
	}
}
