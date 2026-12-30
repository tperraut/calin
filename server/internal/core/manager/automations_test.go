package manager

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/core/automations"
	"calin/internal/proto"
)

const (
	// autoT0 is Monday 2026-11-30, 07:59:30 at UTC+1, the zone of these tests.
	autoT0   = int64(1_796_021_970_000)
	minuteMS = int64(60_000)
	pollMS   = 5 * minuteMS
)

// triggerGH answers `gh` from files beside it: `issues.json` (or `issues-<label>.json` when a label
// is asked for), `issue-<n>.json`, `pulls.json`, `pull-<n>.json`. With `fail` there, listing fails.
// Every call is logged.
const triggerGH = `#!/bin/sh
root=$(dirname "$0")
printf '%s\n' "$*" >> "$root/log"
case "$1 $2" in
"auth status") exit 0 ;;
"issue list"|"pr list")
  if [ -f "$root/fail" ]; then echo "HTTP 502: Bad Gateway" >&2; exit 1; fi
  file="$root/pulls.json"
  if [ "$1" = issue ]; then
    file="$root/issues.json"
    for arg in "$@"; do case "$arg" in --label=*) file="$root/issues-${arg#--label=}.json" ;; esac; done
  fi
  cat "$file" 2>/dev/null || echo '[]'
  ;;
"issue view")
  if [ -f "$root/hang" ]; then : > "$root/hangs"; exec sleep 60; fi
  cat "$root/issue-$3.json" 2>/dev/null || { echo "GraphQL: Could not resolve to an issue or pull request with the number of $3." >&2; exit 1; }
  ;;
"pr view")
  cat "$root/pull-$3.json" 2>/dev/null || { echo "GraphQL: Could not resolve to a PullRequest with the number of $3." >&2; exit 1; }
  ;;
*) echo "unexpected: $*" >&2; exit 2 ;;
esac
`

type triggerGitHub struct {
	t   *testing.T
	dir string
}

func newTriggerGitHub(t *testing.T) *triggerGitHub {
	t.Helper()
	gh := &triggerGitHub{t, t.TempDir()}
	check(t, os.WriteFile(gh.bin(), []byte(triggerGH), 0o755))
	return gh
}

func (g *triggerGitHub) bin() string { return filepath.Join(g.dir, "gh") }

func (g *triggerGitHub) write(name string, value any) {
	g.t.Helper()
	data, err := json.Marshal(value)
	check(g.t, err)
	writeFile(g.t, g.dir, name+".draft", string(data))
	check(g.t, os.Rename(filepath.Join(g.dir, name+".draft"), filepath.Join(g.dir, name)))
}

type openIssue struct {
	number uint32
	labels []string
}

// issues are the open ones, newest last.
func (g *triggerGitHub) issues(open ...openIssue) {
	g.t.Helper()
	all, byLabel := []any{}, map[string][]any{}
	for _, one := range open {
		labels := []any{}
		for _, name := range one.labels {
			labels = append(labels, map[string]any{"name": name})
		}
		issue := map[string]any{
			"number":    one.number,
			"title":     fmt.Sprintf("Issue %d", one.number),
			"state":     "OPEN",
			"labels":    labels,
			"author":    map[string]any{"login": "octocat"},
			"updatedAt": "2026-11-20T08:30:00Z",
			"url":       fmt.Sprintf("https://github.com/acme/api/issues/%d", one.number),
			"body":      fmt.Sprintf("Body of %d", one.number),
		}
		g.write(fmt.Sprintf("issue-%d.json", one.number), issue)
		all = append(all, issue)
		for _, name := range one.labels {
			byLabel[name] = append(byLabel[name], issue)
		}
	}
	g.write("issues.json", all)
	for name, issues := range byLabel {
		g.write("issues-"+name+".json", issues)
	}
}

func (g *triggerGitHub) pulls(open ...uint32) {
	g.t.Helper()
	all := []any{}
	for _, number := range open {
		pull := map[string]any{
			"number":    number,
			"title":     fmt.Sprintf("Pull %d", number),
			"body":      nil,
			"url":       fmt.Sprintf("https://github.com/acme/api/pull/%d", number),
			"author":    map[string]any{"login": "dependabot[bot]"},
			"updatedAt": "2026-11-20T08:30:00Z",
		}
		g.write(fmt.Sprintf("pull-%d.json", number), pull)
		all = append(all, pull)
	}
	g.write("pulls.json", all)
}

func (g *triggerGitHub) fail(on bool) {
	g.t.Helper()
	if on {
		writeFile(g.t, g.dir, "fail", "")
		return
	}
	check(g.t, os.Remove(filepath.Join(g.dir, "fail")))
}

// lists are the calls that listed something.
func (g *triggerGitHub) lists() []string {
	log, _ := os.ReadFile(filepath.Join(g.dir, "log"))
	return slices.DeleteFunc(strings.Split(string(log), "\n"), func(line string) bool { return !strings.Contains(line, " list ") })
}

// automated is a machine whose clock is the test's, and whose scheduler only looks when the test
// calls tickAt, unless it is watched: then it runs as in a server.
type automated struct {
	*fixture
	clock *core.ManualClock
	gh    *triggerGitHub
	api   proto.Repo
	with  options
}

func newAutomated(t *testing.T) *automated {
	t.Helper()
	return newAutomatedWith(t, options{}, func(*Config) {})
}

func newAutomatedWith(t *testing.T, with options, change func(*Config)) *automated {
	t.Helper()
	a := &automated{clock: core.NewManualClock(autoT0), gh: newTriggerGitHub(t), with: with}
	a.with.config = func(c *Config) {
		c.GHBin, c.Clock, c.Automations = a.gh.bin(), a.clock, false
		c.TimeZone = time.FixedZone("", 60*60)
		c.TriggerPoll = time.Duration(pollMS) * time.Millisecond
		change(c)
	}
	a.fixture = start(t, t.TempDir(), a.with)
	a.api = a.register(t.TempDir(), "api")
	runGit(t, a.api.Path, "remote", "add", "origin", "https://github.com/acme/api.git")
	return a
}

func watched(c *Config) { c.Automations = true }

// again is the same data directory, as a server started again finds it.
func (a *automated) again() {
	a.t.Helper()
	a.fixture = a.restart(a.with)
}

func (a *automated) tickAt(at int64) {
	a.t.Helper()
	a.clock.Set(at)
	check(a.t, finish(a.t, async(func() error { a.m.automationsTick(a.ctx); return nil })))
}

func (a *automated) save(request proto.AutomationRequest) proto.Automation {
	a.t.Helper()
	saved, err := a.m.CreateAutomation(a.ctx, request)
	check(a.t, err)
	return saved
}

func (a *automated) change(id string, request proto.AutomationRequest) proto.Automation {
	a.t.Helper()
	changed, err := a.m.UpdateAutomation(a.ctx, id, request)
	check(a.t, err)
	return changed
}

func (a *automated) automation(id string) proto.Automation {
	a.t.Helper()
	found, err := a.m.Automation(a.ctx, id)
	check(a.t, err)
	return found
}

func (a *automated) runs(id string) []proto.AutomationRun {
	a.t.Helper()
	runs, err := a.m.AutomationRuns(a.ctx, id)
	check(a.t, err)
	return runs
}

// runNow fires the automation by hand, on an item when number is not 0.
func (a *automated) runNow(id string, number uint32) (proto.AutomationRun, error) {
	var request proto.RunAutomationRequest
	if number != 0 {
		request.Number = &number
	}
	return a.m.RunAutomation(a.ctx, id, request)
}

// playNow fires the automation by hand and takes its session's agent.
func (a *automated) playNow(id string) *played {
	a.t.Helper()
	_, err := a.runNow(id, 0)
	check(a.t, err)
	return a.play()
}

func (a *automated) onIssues(label *string) proto.AutomationTrigger {
	return &proto.TriggerIssue{RepoID: a.api.ID, Label: label}
}

func (a *automated) onPulls() proto.AutomationTrigger {
	return &proto.TriggerPullRequest{RepoID: a.api.ID}
}

func schedule(cron string) proto.AutomationTrigger { return &proto.TriggerSchedule{Cron: cron} }

func automation(trigger proto.AutomationTrigger, prompt string, enabled bool) proto.AutomationRequest {
	return proto.AutomationRequest{
		Name:    "Triage",
		Enabled: enabled,
		Trigger: trigger,
		Session: proto.AutomationSession{
			Prompt:         prompt,
			Repos:          []proto.AttachRepoRequest{},
			Runner:         new("puppet"),
			PermissionMode: proto.PermissionModeAutonomous,
		},
	}
}

// causes are why each run fired and what came of it, newest first.
func causes(runs []proto.AutomationRun) []string {
	all := []string{}
	for _, run := range runs {
		all = append(all, run.Cause+": "+string(run.Outcome))
	}
	return all
}

func (a *automated) wantRuns(id string, want ...string) []proto.AutomationRun {
	a.t.Helper()
	runs := a.runs(id)
	equal(a.t, causes(runs), append([]string{}, want...))
	return runs
}

func TestAnAutomationThatDoesNotValidateIsRefusedWithEveryProblem(t *testing.T) {
	a := newAutomated(t)
	valid := func() proto.AutomationRequest { return automation(schedule("0 8 * * *"), "Triage on {{date}}", false) }
	for problem, spoil := range map[string]func(*proto.AutomationRequest){
		"the name must not be blank":                                                 func(r *proto.AutomationRequest) { r.Name = "  " },
		"the name must be at most 80 characters":                                     func(r *proto.AutomationRequest) { r.Name = strings.Repeat("x", 81) },
		"the schedule is not valid: the minute field: 61 is out of range 0-59":       func(r *proto.AutomationRequest) { r.Trigger = schedule("61 * * * *") },
		"the schedule is not valid: the expression is empty":                         func(r *proto.AutomationRequest) { r.Trigger = schedule("") },
		"the prompt must not be blank":                                               func(r *proto.AutomationRequest) { r.Session.Prompt = " \n " },
		"the prompt uses `{{title}}`, which this trigger does not offer":             func(r *proto.AutomationRequest) { r.Session.Prompt = "Fix {{title}}" },
		"`{{` is never closed":                                                       func(r *proto.AutomationRequest) { r.Session.Prompt = "Fix {{date" },
		"the permission mode must be autonomous or accept_edits: nobody is there to": func(r *proto.AutomationRequest) { r.Session.PermissionMode = proto.PermissionModeAsk },
		"unknown workflow nope":                                                      func(r *proto.AutomationRequest) { r.Session.Workflow = new("nope") },
		"the session's repo nope is unknown":                                         func(r *proto.AutomationRequest) { r.Session.Repos = []proto.AttachRepoRequest{{RepoID: "nope"}} },
		"the session lists repo " + a.api.ID + " twice": func(r *proto.AutomationRequest) {
			r.Session.Repos = []proto.AttachRepoRequest{attach(a.api), attach(a.api)}
		},
		"unknown runner nope": func(r *proto.AutomationRequest) { r.Session.Runner = new("nope") },
		"the trigger's repo gone is unknown": func(r *proto.AutomationRequest) {
			r.Trigger, r.Session.Prompt = &proto.TriggerIssue{RepoID: "gone"}, "x"
		},
		"the trigger's repo nope is unknown": func(r *proto.AutomationRequest) {
			r.Trigger, r.Session.Prompt = &proto.TriggerPullRequest{RepoID: "nope"}, "x"
		},
		"the label must not be blank; leave it out to take every issue": func(r *proto.AutomationRequest) {
			r.Trigger, r.Session.Prompt = a.onIssues(new(" ")), "Fix #{{number}}"
		},
		"the prompt uses `{{nope}}`": func(r *proto.AutomationRequest) {
			r.Trigger, r.Session.Prompt = a.onIssues(nil), "Fix {{nope}}"
		},
	} {
		wrong := valid()
		spoil(&wrong)
		_, err := a.m.CreateAutomation(a.ctx, wrong)
		refused(t, err, core.Invalid, "")
		if !strings.HasPrefix(err.Error(), problem) || strings.Contains(err.Error(), "; the") {
			t.Fatalf("got %q, not only %q", err, problem)
		}
	}

	// Every problem at once.
	wrong := valid()
	wrong.Name, wrong.Trigger, wrong.Session.PermissionMode = "", schedule("* *"), proto.PermissionModeAsk
	_, err := a.m.CreateAutomation(a.ctx, wrong)
	refused(t, err, core.Invalid, "")
	equal(t, strings.Count(err.Error(), "; "), 2)
	// Nothing was saved, and the same holds for an update.
	equal(t, a.m.ListAutomations(a.ctx), []proto.Automation{})
	saved := a.save(valid())
	wrong = valid()
	wrong.Session.Prompt = ""
	_, err = a.m.UpdateAutomation(a.ctx, saved.ID, wrong)
	refused(t, err, core.Invalid, "the prompt must not be blank")
	equal(t, a.automation(saved.ID), saved)

	// What is valid is kept tidy.
	tidy := valid()
	tidy.Name = "  " + strings.Repeat("é", 80) + "  "
	tidy.Trigger = schedule(" 0  8 * *   1-5 ")
	tidy.Session.Prompt = "On {{ date }}"
	tidy.Session.Runner, tidy.Session.Model, tidy.Session.Workflow = new(" "), new(" opus "), new("")
	kept := a.save(tidy)
	equal(t, kept.Name, strings.Repeat("é", 80))
	equal(t, kept.Trigger, schedule("0 8 * * 1-5"))
	equal(t, kept.TriggerText, "Every weekday at 08:00")
	equal(t, []*string{kept.Session.Runner, kept.Session.Model, kept.Session.Workflow}, []*string{nil, new("opus"), nil})
	issues := a.save(automation(a.onIssues(new(" agent ")), "{{number}} {{title}} {{body}} {{url}} {{author}} {{date}}", false))
	equal(t, issues.TriggerText, "New issue labelled `agent` in api")
}

func TestAutomationsAreListedByNameChangedAndDeletedWithoutTheirSessions(t *testing.T) {
	a := newAutomated(t)
	named := func(name, cron, prompt string, enabled bool) proto.AutomationRequest {
		request := automation(schedule(cron), prompt, enabled)
		request.Name = name
		return request
	}
	second := a.save(named("b second", "0 8 * * *", "Second", false))
	first := a.save(named("A first", "0 9 * * *", "First", false))
	equal(t, []any{second.Enabled, second.CreatedAt, second.NextRunAt}, []any{false, autoT0, (*int64)(nil)})
	var names []string
	for _, one := range a.m.ListAutomations(a.ctx) {
		names = append(names, one.Name)
	}
	equal(t, names, []string{"A first", "b second"})

	// A manual run, then a change: the run stays.
	run, err := a.runNow(first.ID, 0)
	check(t, err)
	changed := a.change(first.ID, named("A first", "30 9 * * *", "Changed", true))
	equal(t, changed.CreatedAt, first.CreatedAt)
	equal(t, changed.TriggerText, "Every day at 09:30")
	// 07:59:30 at UTC+1: 09:30 today.
	equal(t, changed.NextRunAt, new(autoT0+90*minuteMS+30_000))
	equal(t, changed.LastRun.ID, run.ID)

	check(t, a.m.DeleteAutomation(first.ID))
	for _, gone := range []func() error{
		func() error { _, err := a.m.Automation(a.ctx, first.ID); return err },
		func() error { return a.m.DeleteAutomation(first.ID) },
		func() error { _, err := a.m.AutomationRuns(a.ctx, first.ID); return err },
		func() error { _, err := a.runNow(first.ID, 0); return err },
		func() error {
			_, err := a.m.UpdateAutomation(a.ctx, first.ID, automation(schedule("* * * * *"), "x", false))
			return err
		},
	} {
		refused(t, gone(), core.Missing, "unknown automation "+first.ID)
	}
	// Its session is untouched.
	equal(t, a.get(*run.SessionID).Session.AutomationID, &first.ID)
	equal(t, len(a.m.ListAutomations(a.ctx)), 1)
}

func TestAScheduleKeepsItsEffortAcrossRestartAndAppliesItToTheSession(t *testing.T) {
	a := newAutomated(t)
	wanted := automation(schedule("0 8 * * *"), "Triage", true)
	wanted.Session.Effort = new(proto.EffortHigh)
	task := a.save(wanted)
	a.again()
	a.tickAt(autoT0)
	a.tickAt(autoT0 + 40_000)
	runs := a.wantRuns(task.ID, "schedule: started")
	equal(t, a.get(*runs[0].SessionID).Session.Effort, new(proto.EffortHigh))
}

func TestAScheduleFiresOncePerMatchingMinuteAndNeverForTimeMissedWhileDown(t *testing.T) {
	a := newAutomated(t)
	daily := a.save(automation(schedule("0 8 * * *"), "Triage on {{date}}", true))
	equal(t, daily.NextRunAt, new(autoT0+30_000))
	a.tickAt(autoT0)
	a.wantRuns(daily.ID)
	// 08:00:10: the minute matched since the last look.
	a.tickAt(autoT0 + 40_000)
	runs := a.wantRuns(daily.ID, "schedule: started")
	session := a.get(*runs[0].SessionID).Session
	equal(t, session.AutomationID, &daily.ID)
	equal(t, []string{session.Title, session.Prompt}, []string{"Triage", "Triage on 2026-11-30"})
	equal(t, session.Effort, (*proto.Effort)(nil))
	equal(t, session.PermissionMode, proto.PermissionModeAutonomous)
	working := a.play()
	equal(t, working.id, session.ID)
	// Later in the same minute, and again later: nothing more.
	a.tickAt(autoT0 + 80_000)
	a.tickAt(autoT0 + 2*minuteMS)
	a.wantRuns(daily.ID, "schedule: started")
	equal(t, a.automation(daily.ID).NextRunAt, new(autoT0+30_000+dayMS))

	// The next day, with the session still at work: skipped, and said why.
	a.tickAt(autoT0 + dayMS + 40_000)
	runs = a.wantRuns(daily.ID, "schedule: skipped", "schedule: started")
	equal(t, runs[0].Detail, new("its previous session "+session.ID+" is still running"))
	equal(t, runs[0].SessionID, (*string)(nil))
	equal(t, runs[1].SessionStatus, new(proto.SessionStatusRunning))
	equal(t, a.automation(daily.ID).LastRun, &runs[0])
	working.endLastTurn()
	a.tickAt(autoT0 + 2*dayMS + 40_000)
	a.wantRuns(daily.ID, "schedule: started", "schedule: skipped", "schedule: started")

	// Down for three days: nothing is made up when the server is back.
	a.shutdown()
	a.clock.Set(autoT0 + 5*dayMS + 2*minuteMS)
	a.again()
	a.tickAt(autoT0 + 5*dayMS + 3*minuteMS)
	equal(t, len(a.runs(daily.ID)), 3)
	a.tickAt(autoT0 + 6*dayMS + 40_000)
	equal(t, len(a.runs(daily.ID)), 4)
}

func TestAScheduleDoesNotPileUpAndStartsAfterItWasSwitchedOn(t *testing.T) {
	a := newAutomated(t)
	every := a.save(automation(schedule("* * * * *"), "Tick", false))
	// Off: nothing fires.
	a.tickAt(autoT0 + 5*minuteMS)
	a.wantRuns(every.ID)
	a.clock.Set(autoT0 + 10*minuteMS + 5_000)
	equal(t, a.change(every.ID, automation(schedule("* * * * *"), "Tick", true)).Enabled, true)
	// The minutes before it was switched on do not count, even unseen.
	a.tickAt(autoT0 + 10*minuteMS + 20_000)
	a.wantRuns(every.ID)
	// Ten minutes in one look: one session.
	a.tickAt(autoT0 + 21*minuteMS)
	a.wantRuns(every.ID, "schedule: started")
	a.play().endLastTurn()
	a.tickAt(autoT0 + 22*minuteMS)
	a.wantRuns(every.ID, "schedule: started", "schedule: started")
}

func TestAnIssueTriggerMarksWhatExistsThenFiresOncePerNewIssue(t *testing.T) {
	a := newAutomated(t)
	agent := []string{"agent"}
	a.gh.issues(openIssue{1, nil}, openIssue{2, agent})
	trigger := a.save(automation(a.onIssues(nil), "Fix #{{number}}: {{title}} ({{url}}, by {{author}})\n{{body}}", true))
	equal(t, trigger.TriggerText, "New issue in api")
	// The first poll only marks what is there.
	a.tickAt(autoT0)
	a.wantRuns(trigger.ID)
	equal(t, a.automation(trigger.ID).LastPollAt, new(autoT0))
	equal(t, len(a.gh.lists()), 1)

	a.gh.issues(openIssue{1, nil}, openIssue{2, agent}, openIssue{3, nil})
	// Not five minutes yet: GitHub is not asked.
	a.tickAt(autoT0 + pollMS - 1)
	equal(t, len(a.gh.lists()), 1)
	a.tickAt(autoT0 + pollMS)
	runs := a.wantRuns(trigger.ID, "issue #3: started")
	session := a.get(*runs[0].SessionID).Session
	equal(t, session.Title, "Triage #3")
	equal(t, session.Prompt, "Fix #3: Issue 3 (https://github.com/acme/api/issues/3, by octocat)\nBody of 3")
	// Started from the issue: its pull request will close it.
	equal(t, []any{session.Issue.RepoID, session.Issue.Number}, []any{a.api.ID, uint32(3)})
	three := a.play()

	// Two more while #3's session works: #4 is skipped and stays unseen, #5 waits behind it.
	a.gh.issues(openIssue{1, nil}, openIssue{2, agent}, openIssue{3, nil}, openIssue{4, nil}, openIssue{5, nil})
	a.tickAt(autoT0 + 2*pollMS)
	a.wantRuns(trigger.ID, "issue #4: skipped", "issue #3: started")
	three.endLastTurn()

	// What was seen is remembered across a restart.
	a.again()
	a.tickAt(autoT0 + 3*pollMS)
	a.wantRuns(trigger.ID, "issue #5: skipped", "issue #4: started", "issue #4: skipped", "issue #3: started")
	a.play().endLastTurn()
	a.tickAt(autoT0 + 4*pollMS)
	a.tickAt(autoT0 + 5*pollMS)
	runs = a.runs(trigger.ID)
	equal(t, causes(runs)[0], "issue #5: started")
	started := slices.DeleteFunc(causes(runs), func(cause string) bool { return !strings.HasSuffix(cause, "started") })
	equal(t, len(started), 3)
}

func TestALabelFiltersIssuesAndAFailingPollIsRecordedAndTriedAgain(t *testing.T) {
	a := newAutomated(t)
	a.gh.issues(openIssue{1, []string{"agent"}}, openIssue{2, nil})
	labelled := a.save(automation(a.onIssues(new("agent")), "Fix #{{number}}", true))
	a.tickAt(autoT0)
	equal(t, strings.Contains(a.gh.lists()[0], "--label=agent"), true)

	a.gh.fail(true)
	a.tickAt(autoT0 + pollMS)
	failed := a.automation(labelled.ID)
	equal(t, failed.LastPollAt, new(autoT0+pollMS))
	equal(t, strings.Contains(*failed.LastPollProblem, "HTTP 502"), true)
	equal(t, failed.Enabled, true)

	a.gh.fail(false)
	a.gh.issues(openIssue{1, []string{"agent"}}, openIssue{2, nil}, openIssue{3, nil}, openIssue{4, []string{"agent", "bug"}})
	a.tickAt(autoT0 + 2*pollMS)
	equal(t, a.automation(labelled.ID).LastPollProblem, (*string)(nil))
	// Only the labelled one, though #3 is newer than what was seen too.
	a.wantRuns(labelled.ID, "issue #4: started")
}

func TestAFailingFirstPollMarksNothingAndTheNextOneDoes(t *testing.T) {
	a := newAutomated(t)
	a.gh.fail(true)
	a.gh.issues(openIssue{1, nil})
	trigger := a.save(automation(a.onIssues(nil), "Fix #{{number}}", true))
	a.tickAt(autoT0)
	equal(t, a.automation(trigger.ID).LastPollProblem != nil, true)
	a.gh.fail(false)
	a.tickAt(autoT0 + pollMS)
	// The baseline came with the poll that worked: #1 existed, it does not fire.
	a.wantRuns(trigger.ID)
	a.gh.issues(openIssue{1, nil}, openIssue{2, nil})
	a.tickAt(autoT0 + 2*pollMS)
	a.wantRuns(trigger.ID, "issue #2: started")
}

func TestAPullRequestTriggerFiresForNewPullRequestsOneAtATime(t *testing.T) {
	a := newAutomated(t)
	a.gh.pulls(10)
	reviews := a.save(automation(a.onPulls(), "Review {{url}} by {{author}}", true))
	equal(t, reviews.TriggerText, "New pull request in api")
	a.tickAt(autoT0)
	a.gh.pulls(10, 11, 12)
	a.tickAt(autoT0 + pollMS)
	runs := a.wantRuns(reviews.ID, "pull request #12: skipped", "pull request #11: started")
	session := a.get(*runs[1].SessionID).Session
	equal(t, session.Prompt, "Review https://github.com/acme/api/pull/11 by dependabot[bot]")
	equal(t, session.Issue, (*proto.IssueRef)(nil))
	// The trigger's repo is the session's primary one.
	eleven := a.play()
	primary := a.get(eleven.id).Repos[0]
	equal(t, []any{primary.RepoID, primary.Primary}, []any{a.api.ID, true})
	eleven.endLastTurn()
	a.tickAt(autoT0 + 2*pollMS)
	equal(t, causes(a.runs(reviews.ID))[0], "pull request #12: started")
}

// What polled decides, with the items a poll would have found.
func TestAPollMarksWhatExistsThenFiresOldestFirstUntilOneIsSkipped(t *testing.T) {
	a := newAutomated(t)
	reviews := a.save(automation(a.onPulls(), "Review {{title}} of {{date}} by {{author}}{{body}}", true))
	at := autoT0
	poll := func(problem error, numbers ...uint32) {
		t.Helper()
		at += pollMS
		a.clock.Set(at)
		var items []githubItem
		for _, number := range numbers {
			items = append(items, githubItem{number: number, title: fmt.Sprintf("Pull %d", number)})
		}
		a.m.polled(a.ctx, a.m.automations.Get(reviews.ID), at, items, problem)
	}
	poll(core.Errorf(core.Git, "HTTP 502"))
	equal(t, a.automation(reviews.ID).LastPollProblem, new("HTTP 502"))
	equal(t, a.automation(reviews.ID).LastPollAt, &at)
	// The baseline comes with the first poll that works.
	poll(nil, 10, 9)
	equal(t, a.automation(reviews.ID).LastPollProblem, (*string)(nil))
	a.wantRuns(reviews.ID)
	poll(nil, 13, 12, 11, 10, 9)
	runs := a.wantRuns(reviews.ID, "pull request #12: skipped", "pull request #11: started")
	eleven := a.play()
	detail := a.get(eleven.id)
	equal(t, detail.Session.ID, *runs[1].SessionID)
	equal(t, []string{detail.Session.Title, detail.Session.Prompt}, []string{"Triage #11", "Review Pull 11 of 2026-11-30 by "})
	equal(t, []any{detail.Repos[0].RepoID, detail.Repos[0].Primary}, []any{a.api.ID, true})
	eleven.endLastTurn()
	// The skipped one is still new, across a restart too; what fired is not.
	a.again()
	poll(nil, 12, 11, 10, 9)
	a.wantRuns(reviews.ID, "pull request #12: started", "pull request #12: skipped", "pull request #11: started")
	a.play().endLastTurn()
	poll(nil, 12, 11, 10, 9)
	equal(t, len(a.runs(reviews.ID)), 3)

	// Another trigger, or the same one switched on again, marks what is there anew.
	off := automation(a.onPulls(), "Review", false)
	on := automation(a.onPulls(), "Review", true)
	a.change(reviews.ID, off)
	equal(t, a.change(reviews.ID, on).LastPollAt, (*int64)(nil))
	poll(nil, 13)
	equal(t, len(a.runs(reviews.ID)), 3)
	a.change(reviews.ID, automation(a.onIssues(nil), "Fix", true))
	equal(t, a.m.automations.Get(reviews.ID).Seen, []uint32(nil))
	equal(t, a.m.automations.Get(reviews.ID).NeedsBaseline, true)
}

// look looks at the clock's minute past autoT0, and gives the newest run once the session it started
// has settled.
func (a *automated) look(id string, minute int64) proto.AutomationRun {
	a.t.Helper()
	at := autoT0 + minute*minuteMS
	a.tickAt(at)
	run := a.runs(id)[0]
	if run.SessionID != nil && run.At == at {
		a.events(*run.SessionID, 0, func(event *proto.Event) bool {
			body, ok := event.Body.(*proto.EventSessionStatus)
			return ok && body.Status.IsSettled()
		})
	}
	return run
}

func TestThreeFailedRunsInARowSwitchAnAutomationOffTwoAndASuccessDoNot(t *testing.T) {
	a := newAutomated(t)
	on := func(runner string) proto.AutomationRequest {
		request := automation(schedule("* * * * *"), "Tick", true)
		request.Session.Runner = &runner
		return request
	}
	flaky := a.save(on("broken"))
	// Two failures, then a session that works, then two failures again.
	a.look(flaky.ID, 1)
	a.look(flaky.ID, 2)
	a.change(flaky.ID, on("puppet"))
	a.tickAt(autoT0 + 3*minuteMS)
	a.play().endLastTurn()
	a.change(flaky.ID, on("broken"))
	a.look(flaky.ID, 4)
	a.look(flaky.ID, 5)
	// Two in a row: still on, and the look fires a third.
	equal(t, a.look(flaky.ID, 6).Outcome, proto.AutomationOutcomeStarted)
	still := a.automation(flaky.ID)
	equal(t, []any{still.Enabled, still.DisabledReason}, []any{true, (*string)(nil)})
	var ended []proto.SessionStatus
	for _, run := range a.runs(flaky.ID) {
		ended = append(ended, *run.SessionStatus)
	}
	const failed, review = proto.SessionStatusFailed, proto.SessionStatusReview
	equal(t, ended, []proto.SessionStatus{failed, failed, failed, review, failed, failed})
	// Three in a row: off, with the reason, and nothing fires any more.
	last := a.runs(flaky.ID)[0]
	a.tickAt(autoT0 + 7*minuteMS)
	off := a.automation(flaky.ID)
	equal(t, off.Enabled, false)
	equal(t, off.DisabledReason, new("Switched off after 3 runs in a row failed; the last one: session "+*last.SessionID+" failed"))
	equal(t, len(a.runs(flaky.ID)), 6)
	a.tickAt(autoT0 + 8*minuteMS)
	equal(t, len(a.runs(flaky.ID)), 6)

	// Switched on again: the reason goes, and old failures no longer count.
	a.clock.Set(autoT0 + 9*minuteMS)
	again := a.change(flaky.ID, on("broken"))
	equal(t, []any{again.Enabled, again.DisabledReason}, []any{true, (*string)(nil)})
	a.look(flaky.ID, 10)
	a.tickAt(autoT0 + 11*minuteMS)
	equal(t, a.automation(flaky.ID).Enabled, true)
	equal(t, len(a.runs(flaky.ID)), 8)
}

func TestAFailedStartIsAFailedRun(t *testing.T) {
	a := newAutomated(t)
	// A repo that went away makes the session impossible to create.
	gone := a.register(t.TempDir(), "gone")
	wanted := automation(schedule("* * * * *"), "Tick", true)
	wanted.Session.Repos = []proto.AttachRepoRequest{attach(gone)}
	saved := a.save(wanted)
	check(t, a.m.RemoveRepo(a.ctx, gone.ID))
	for range 3 {
		run, err := a.runNow(saved.ID, 0)
		check(t, err)
		equal(t, run.Outcome, proto.AutomationOutcomeFailed)
		equal(t, run.SessionID, (*string)(nil))
		equal(t, strings.Contains(*run.Detail, "unknown repo"), true)
	}
	// The third one in a row switches it off at once.
	off := a.automation(saved.ID)
	equal(t, off.Enabled, false)
	equal(t, off.DisabledReason, new("Switched off after 3 runs in a row failed; the last one: "+*off.LastRun.Detail))
}

func TestAManualRunWorksSwitchedOffAndNamesItsItem(t *testing.T) {
	a := newAutomated(t)
	daily := a.save(automation(schedule("0 8 * * *"), "Now {{date}}", false))
	run, err := a.runNow(daily.ID, 0)
	check(t, err)
	equal(t, []any{run.Cause, run.Outcome, run.At}, []any{"manual", proto.AutomationOutcomeStarted, autoT0})
	equal(t, run.SessionStatus != nil, true)
	working := a.play()
	// Still at work: a conflict, and nothing recorded.
	_, err = a.runNow(daily.ID, 0)
	refused(t, err, core.Conflict, "the automation cannot run now: its previous session "+working.id+" is still running")
	equal(t, len(a.runs(daily.ID)), 1)
	_, err = a.runNow(daily.ID, 3)
	refused(t, err, core.Invalid, "a schedule runs on no issue or pull request: leave out the number")
	working.endLastTurn()
	trigger := a.save(automation(a.onIssues(nil), "Fix #{{number}}", false))
	_, err = a.runNow(trigger.ID, 0)
	refused(t, err, core.Invalid, "the number of the issue or pull request to run on is required")
}

func TestAManualRunOfAnIssueTriggerRunsOnTheIssueItNames(t *testing.T) {
	a := newAutomated(t)
	// Switched on with nothing to mark.
	trigger := a.save(automation(a.onIssues(nil), "Fix #{{number}}", true))
	a.tickAt(autoT0 + minuteMS)
	a.gh.issues(openIssue{7, nil})
	_, err := a.runNow(trigger.ID, 99)
	refused(t, err, core.Missing, "")
	run, err := a.runNow(trigger.ID, 7)
	check(t, err)
	equal(t, run.Cause, "manual")
	session := a.get(*run.SessionID).Session
	equal(t, session.Prompt, "Fix #7")
	equal(t, session.Issue.Number, uint32(7))
	a.play().endLastTurn()
	// #7 ran by hand: the next poll does not run it again.
	a.tickAt(autoT0 + minuteMS + pollMS)
	a.wantRuns(trigger.ID, "manual: started")
}

func TestAManualRunOfAPullRequestTriggerRunsOnThePullRequestItNames(t *testing.T) {
	a := newAutomated(t)
	a.gh.pulls(11)
	reviews := a.save(automation(a.onPulls(), "Review {{title}} at {{url}}", false))
	_, err := a.runNow(reviews.ID, 99)
	refused(t, err, core.Missing, "there is no pull request #99 on api")
	run, err := a.runNow(reviews.ID, 11)
	check(t, err)
	equal(t, []any{run.Cause, run.Outcome}, []any{"manual", proto.AutomationOutcomeStarted})
	session := a.get(*run.SessionID).Session
	equal(t, session.Prompt, "Review Pull 11 at https://github.com/acme/api/pull/11")
	equal(t, session.Title, reviews.Name+" #11")
	a.play().endLastTurn()
}

func TestInDryRunSchedulesFireAndTriggersDoNotPoll(t *testing.T) {
	a := newAutomatedWith(t, options{dryRun: true}, func(*Config) {})
	daily := a.save(automation(schedule("0 8 * * *"), "Morning", true))
	trigger := a.save(automation(a.onIssues(nil), "Fix #{{number}}", true))
	a.tickAt(autoT0 + minuteMS)
	a.tickAt(autoT0 + dayMS)
	a.wantRuns(daily.ID, "schedule: started")
	a.wantRuns(trigger.ID)
	equal(t, a.gh.lists(), []string{})
	equal(t, a.automation(trigger.ID).LastPollAt, (*int64)(nil))
}

func TestInDryRunAManualRunTakesASampleItem(t *testing.T) {
	a := newAutomatedWith(t, options{dryRun: true}, func(*Config) {})
	trigger := a.save(automation(a.onIssues(nil), "Fix #{{number}}", true))
	run, err := a.runNow(trigger.ID, 4)
	check(t, err)
	wantPrefix(t, a.get(*run.SessionID).Session.Issue.Title, "Sample issue: ")
	// And a sample pull request, which only exists as #5.
	reviews := a.save(automation(a.onPulls(), "Review {{title}}", true))
	_, err = a.runNow(reviews.ID, 99)
	refused(t, err, core.Missing, "api has no pull request #99")
	run, err = a.runNow(reviews.ID, 5)
	check(t, err)
	equal(t, a.get(*run.SessionID).Session.Prompt, "Review Sample pull request: bump the dependencies")
}

func TestAOnceAutomationSwitchesOffAfterAStartedScheduledRunOnly(t *testing.T) {
	a := newAutomated(t)
	every := func(once bool) proto.AutomationRequest {
		request := automation(schedule("* * * * *"), "Tick", true)
		request.Once = once
		return request
	}
	one := a.save(every(true))
	equal(t, one.Once, true)
	a.tickAt(autoT0 + minuteMS)
	a.wantRuns(one.ID, "schedule: started")
	off := a.automation(one.ID)
	equal(t, []any{off.Enabled, off.DisabledReason}, []any{false, (*string)(nil)})
	a.play().endLastTurn()
	a.tickAt(autoT0 + 2*minuteMS)
	equal(t, len(a.runs(one.ID)), 1)

	// Switched on again: armed for one more run.
	a.change(one.ID, every(true))
	a.tickAt(autoT0 + 4*minuteMS)
	equal(t, len(a.runs(one.ID)), 2)
	equal(t, a.automation(one.ID).Enabled, false)
	a.play().endLastTurn()

	// A manual run does not use it up.
	a.change(one.ID, every(true))
	manual := a.playNow(one.ID)
	equal(t, a.automation(one.ID).Enabled, true)
	manual.endLastTurn()
	check(t, a.m.DeleteAutomation(one.ID))

	// A skipped firing does not either: the previous session is at work.
	skipping := a.save(every(false))
	a.tickAt(autoT0 + 6*minuteMS)
	working := a.play()
	a.change(skipping.ID, every(true))
	a.tickAt(autoT0 + 7*minuteMS)
	a.wantRuns(skipping.ID, "schedule: skipped", "schedule: started")
	equal(t, a.automation(skipping.ID).Enabled, true)
	working.endLastTurn()
	check(t, a.m.DeleteAutomation(skipping.ID))

	// Nor a failed one.
	gone := a.register(t.TempDir(), "gone")
	broken := every(true)
	broken.Session.Repos = []proto.AttachRepoRequest{attach(gone)}
	failing := a.save(broken)
	check(t, a.m.RemoveRepo(a.ctx, gone.ID))
	a.tickAt(autoT0 + 8*minuteMS)
	a.wantRuns(failing.ID, "schedule: failed")
	equal(t, a.automation(failing.ID).Enabled, true)
}

func (a *automated) untilArchived(id string) {
	a.t.Helper()
	a.untilLabel(id, 0, "session_archived:true")
}

func TestAnAutoArchiveAutomationArchivesTheSessionsThatFinishTheirWork(t *testing.T) {
	a := newAutomatedWith(t, options{}, watched)
	a.m.SetToolEndpoint(toolsURL)
	named := func(name string, archives bool) proto.AutomationRequest {
		request := automation(schedule("0 9 * * *"), name, false)
		request.Name, request.AutoArchive = name, archives
		return request
	}
	archiving, plain := a.save(named("Tidy", true)), a.save(named("Plain", false))
	waits, fails := a.save(named("Waits", true)), a.save(named("Fails", true))
	equal(t, []bool{archiving.AutoArchive, plain.AutoArchive}, []bool{true, false})

	// Not archived: the flag is off, the session waits for the user, or it failed.
	off := a.playNow(plain.ID)
	off.endLastTurn()
	asking := a.playNow(waits.ID)
	_, err := a.m.AgentAskUser(a.ctx, asking.ref, "Which one?", nil)
	check(t, err)
	asking.emit(t, agents.TurnEnded{})
	crashing := a.playNow(fails.ID)
	crashing.vanish()
	a.until(crashing.id, 0, proto.SessionStatusFailed)

	// Archived once it is in review.
	tidy := a.playNow(archiving.ID)
	tidy.endLastTurn()
	a.untilArchived(tidy.id)
	for _, id := range []string{off.id, asking.id, crashing.id} {
		equal(t, a.get(id).Session.Archived, false)
	}
	a.wantStatus(asking.id, proto.SessionStatusWaiting)

	// The user unarchives it: it is not archived a second time.
	check(t, a.m.SetArchived(a.ctx, tidy.id, false))
	again := a.playNow(archiving.ID)
	again.endLastTurn()
	a.untilArchived(again.id)
	equal(t, a.get(tidy.id).Session.Archived, false)

	// Its setting is read when the session finishes: switched off, a session in review stays.
	last := a.playNow(archiving.ID)
	a.change(archiving.ID, named("Tidy", false))
	last.endLastTurn()
	a.playNow(plain.ID).endLastTurn()
	equal(t, a.get(last.id).Session.Archived, false)
}

func TestTheThirdSessionThatFailsSwitchesItsAutomationOffAtOnce(t *testing.T) {
	a := newAutomatedWith(t, options{}, watched)
	wanted := automation(schedule("0 9 * * *"), "Tick", true)
	wanted.Session.Runner = new("broken")
	flaky := a.save(wanted)
	for range 3 {
		run, err := a.runNow(flaky.ID, 0)
		check(t, err)
		a.until(*run.SessionID, 0, proto.SessionStatusFailed)
	}
	// No tick was due.
	eventually(t, "it is off", func() bool { return !a.automation(flaky.ID).Enabled })
}

func TestArchivingAFailedRunDoesNotHideItsFailure(t *testing.T) {
	a := newAutomatedWith(t, options{}, watched)
	wanted := automation(schedule("0 9 * * *"), "Tick", true)
	wanted.Session.Runner = new("broken")
	flaky := a.save(wanted)
	for n := range 3 {
		run, err := a.runNow(flaky.ID, 0)
		check(t, err)
		a.until(*run.SessionID, 0, proto.SessionStatusFailed)
		if n < 2 {
			check(t, a.m.SetArchived(a.ctx, *run.SessionID, true))
			check(t, a.m.SetArchived(a.ctx, *run.SessionID, n == 0))
		}
	}
	eventually(t, "it is off", func() bool { return !a.automation(flaky.ID).Enabled })
}

func TestASessionThatFailsBeforeItsRunIsKeptCounts(t *testing.T) {
	a := newAutomatedWith(t, options{}, watched)
	wanted := automation(schedule("0 9 * * *"), "Tick", true)
	wanted.Session.Runner = new("broken")
	flaky := a.save(wanted)
	release, err := a.m.scheduler.alone(a.ctx)
	check(t, err)
	stored := a.m.automations.Get(flaky.ID)
	var failed []string
	for range 3 {
		failing, err := a.m.startAutomated(a.ctx, stored, nil, autoT0)
		check(t, err)
		a.until(failing.Session.ID, 0, proto.SessionStatusFailed)
		failed = append(failed, failing.Session.ID)
	}
	for _, id := range failed {
		check(t, a.m.keepRun(flaky.ID, automations.StoredRun{
			ID: id, At: autoT0, Outcome: proto.AutomationOutcomeStarted, SessionID: &id,
		}, nil, false))
	}
	release()
	eventually(t, "it is off", func() bool { return !a.automation(flaky.ID).Enabled })
}

func TestTheCronPreviewSaysWhatAnExpressionMeansAndWhenItFires(t *testing.T) {
	a := newAutomated(t)
	// From Monday 07:59:30 at UTC+1.
	first := autoT0 + 30_000
	equal(t, a.m.CronPreview("0 8 * * 1-5"), proto.CronPreview{
		Text: new("Every weekday at 08:00"),
		Next: []int64{first, first + dayMS, first + 2*dayMS, first + 3*dayMS, first + 4*dayMS},
	})
	wrong := a.m.CronPreview("0 25 * * *")
	equal(t, wrong.Text, (*string)(nil))
	equal(t, wrong.Next, []int64{})
	equal(t, strings.Contains(*wrong.Problem, "the hour field"), true)
}

func TestTheSchedulerTaskFiresWhatIsDueOnItsOwn(t *testing.T) {
	a := newAutomatedWith(t, options{dryRun: true}, watched)
	// Due 30 seconds after the clock's now, which is real time to the task.
	created := a.save(automation(schedule("0 8 * * *"), "Morning", true))
	// The clock moves on to the minute; the task wakes when it planned to and finds it due. It is
	// asked to look again now, so this takes no 30 s.
	a.clock.Set(autoT0 + 31_000)
	a.m.scheduler.look()
	eventually(t, "it fired", func() bool { return len(a.runs(created.ID)) > 0 })
	a.wantRuns(created.ID, "schedule: started")
}

func TestTheSchedulerSleepsUntilTheNextOneIsDueAndNeverLongerThanAnHour(t *testing.T) {
	a := newAutomated(t)
	equal(t, a.m.untilNextDue(), time.Hour)
	far := a.save(automation(schedule("0 12 * * *"), "Noon", true))
	equal(t, a.m.untilNextDue(), time.Hour)
	a.save(automation(schedule("0 8 * * *"), "Off", false))
	equal(t, a.m.untilNextDue(), time.Hour)
	a.save(automation(schedule("0 8 * * *"), "Morning", true))
	equal(t, a.m.untilNextDue(), 30*time.Second)
	// One that never polled is due now, then every poll.
	reviews := a.save(automation(a.onPulls(), "Review", true))
	equal(t, a.m.untilNextDue(), time.Duration(0))
	a.m.polled(a.ctx, a.m.automations.Get(reviews.ID), autoT0, nil, nil)
	equal(t, a.m.untilNextDue(), 30*time.Second)
	a.clock.Set(autoT0 + 40_000)
	equal(t, a.m.untilNextDue(), 5*time.Minute-40*time.Second)
	// A clock that jumped ahead makes the poll due at once, and none waits for the past.
	a.clock.Set(autoT0 + dayMS)
	equal(t, a.m.untilNextDue(), time.Duration(0))
	check(t, a.m.DeleteAutomation(far.ID))
}

func TestAScheduleFollowsTheClocksOfItsZoneThroughTheirChanges(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	check(t, err)
	a := newAutomatedWith(t, options{}, func(c *Config) { c.TimeZone = paris })
	at := func(value string) int64 {
		t.Helper()
		instant, err := time.Parse(time.RFC3339, value)
		check(t, err)
		return instant.UnixMilli()
	}
	a.clock.Set(at("2027-03-27T12:00:00Z"))
	a.again()
	night := a.save(automation(schedule("30 2 * * *"), "Night of {{date}}", true))
	fires := func(value string, want int) {
		t.Helper()
		before := len(a.runs(night.ID))
		a.tickAt(at(value))
		equal(t, len(a.runs(night.ID)), want)
		if want > before {
			a.play().endLastTurn()
		}
	}
	// 02:30 does not exist on the night the clocks go forward: 03:00 comes right after 01:59.
	equal(t, night.NextRunAt, new(at("2027-03-29T00:30:00Z")))
	fires("2027-03-28T12:00:00Z", 0)
	fires("2027-03-29T00:30:00Z", 1)
	// And comes twice when they go back: it fires for the first only.
	a.clock.Set(at("2027-10-30T12:00:00Z"))
	a.again()
	fires("2027-10-31T00:29:59Z", 1)
	fires("2027-10-31T00:30:00Z", 2)
	fires("2027-10-31T01:30:00Z", 2)
	fires("2027-10-31T23:00:00Z", 2)
	equal(t, a.automation(night.ID).NextRunAt, new(at("2027-11-01T01:30:00Z")))
}

func TestAClockSetBackFiresNothingUntilTheNextMinuteThatMatches(t *testing.T) {
	a := newAutomated(t)
	daily := a.save(automation(schedule("0 8 * * *"), "Morning", true))
	a.tickAt(autoT0 + minuteMS)
	a.play().endLastTurn()
	a.wantRuns(daily.ID, "schedule: started")
	a.tickAt(autoT0 - 60*minuteMS)
	a.tickAt(autoT0)
	a.wantRuns(daily.ID, "schedule: started")
	a.tickAt(autoT0 + dayMS + minuteMS)
	a.wantRuns(daily.ID, "schedule: started", "schedule: started")
}

func TestAnImportedTaskDoesNotKeepItsAutomationBusyAndIsNotArchived(t *testing.T) {
	a := newAutomated(t)
	wanted := automation(schedule("* * * * *"), "Tick", true)
	wanted.AutoArchive = true
	every := a.save(wanted)
	a.tickAt(autoT0 + minuteMS)
	running := a.play()
	a.shutdown()
	writeFile(t, core.NewHome(a.dir).SessionDir(running.id), "imported.json", "{}")
	before := content(t, core.NewHome(a.dir).SessionDir(running.id))
	a.again()
	a.wantStatus(running.id, proto.SessionStatusRunning)
	a.tickAt(autoT0 + 2*minuteMS)
	a.wantRuns(every.ID, "schedule: started", "schedule: started")
	next := a.play()
	next.endLastTurn()

	a.m.archiveFinished(a.ctx, every.ID, running.id)
	equal(t, a.get(running.id).Session.Archived, false)
	sameContent(t, before, content(t, core.NewHome(a.dir).SessionDir(running.id)))
	a.m.archiveFinished(a.ctx, every.ID, next.id)
	equal(t, a.get(next.id).Session.Archived, true)
}

func TestTwoFiresAtOnceStartOneSession(t *testing.T) {
	a := newAutomated(t)
	daily := a.save(automation(schedule("0 8 * * *"), "Now", false))
	var fires []<-chan error
	for range 8 {
		fires = append(fires, async(func() error { _, err := a.runNow(daily.ID, 0); return err }))
	}
	started := 0
	for _, fired := range fires {
		if err := finish(t, fired); err == nil {
			started++
		} else {
			refused(t, err, core.Conflict, "")
		}
	}
	equal(t, started, 1)
	equal(t, len(a.runs(daily.ID)), 1)
}

func TestAStartTheEndOfTheServerCutsShortIsNoFailedRun(t *testing.T) {
	a := newAutomated(t)
	trigger := a.save(automation(a.onIssues(nil), "Fix #{{number}}", true))
	a.tickAt(autoT0)
	a.gh.issues(openIssue{1, nil})
	writeFile(t, a.gh.dir, "hang", "")
	a.clock.Set(autoT0 + pollMS)
	ticked := async(func() error { a.m.automationsTick(a.ctx); return nil })
	eventually(t, "GitHub is asked for the issue", func() bool { return exists(filepath.Join(a.gh.dir, "hangs")) })
	a.m.background.cancel()
	check(t, finish(t, ticked))
	a.wantRuns(trigger.ID)
	equal(t, a.m.automations.Get(trigger.ID).Seen, []uint32(nil))
}

func TestAnAutomationDoesNotFireOnceTheServerEnds(t *testing.T) {
	a := newAutomated(t)
	daily := a.save(automation(schedule("0 8 * * *"), "Now", true))
	a.m.background.cancel()
	_, err := a.runNow(daily.ID, 0)
	equal(t, errors.Is(err, context.Canceled), true)
	a.wantRuns(daily.ID)
}

func TestAOnceAutomationEditedWhileItFiresFiredForGood(t *testing.T) {
	a := newAutomated(t)
	wanted := automation(schedule("* * * * *"), "Tidy up", true)
	wanted.Once = true
	id := a.save(wanted).ID
	a.m.drivers.mu.Lock()
	tick := async(func() error {
		a.clock.Set(autoT0 + minuteMS)
		a.m.automationsTick(a.ctx)
		return nil
	})
	func() {
		defer a.m.drivers.mu.Unlock()
		eventually(t, "its session", func() bool {
			sessions, err := a.m.store.Sessions(a.ctx)
			return err == nil && len(sessions) == 1
		})
		wanted.Once = false
		a.change(id, wanted)
	}()
	check(t, finish(t, tick))
	equal(t, a.automation(id).Enabled, false)
}

func TestAutomationsAreListedInOrder(t *testing.T) {
	a := newAutomated(t)
	for _, name := range []string{"İzmit", "beta", "İzmir", "Izzo", "Alpha"} {
		wanted := automation(schedule("* * * * *"), "Tidy up", true)
		wanted.Name = name
		a.save(wanted)
	}
	var names []string
	for _, one := range a.m.ListAutomations(a.ctx) {
		names = append(names, one.Name)
	}
	equal(t, names, []string{"Alpha", "beta", "Izzo", "İzmir", "İzmit"})
}
