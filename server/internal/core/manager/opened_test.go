package manager

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

const myPulls = "api graphql -f query=query MyPulls"
const createPR = "gh pr create --head feature-x --fill 2>&1 | tail -1"
const address = `[{"url":"https://github.com/acme/api/pull/9"}]`

func myNode(n int, branch string, at int64, fork bool) string {
	stamp := time.UnixMilli(at).UTC().Format(time.RFC3339)
	return fmt.Sprintf(`{"number":%d,"title":"Pull request %d","state":"OPEN","isDraft":true,"author":{"login":"octocat"},"createdAt":%q,"updatedAt":%q,"url":"https://github.com/acme/api/pull/%d","headRefName":%q,"isCrossRepository":%t}`, n, n, stamp, stamp, n, branch, fork)
}

func (gh workGH) minePulls(nodes ...string) {
	gh.set("my-pulls.json", `{"data":{"viewer":{"pullRequests":{"nodes":[`+strings.Join(nodes, ",")+`]}}}}`)
}

func (gh workGH) tree(poll time.Duration) *tree {
	gh.minePulls()
	return start(gh.t, gh.t.TempDir(), options{config: func(c *Config) { gh.config(c); c.PullRequestPoll = poll }}).gitHubTree()
}

func (p *played) begin(script string) {
	head := p.f.head(p.id)
	p.event(p.f.t, &proto.EventItemStarted{Item: shellItem("call", script, "", proto.ItemStatusRunning)})
	p.f.untilLabel(p.id, head, "item_started")
}

func (p *played) complete(script, out string) {
	head := p.f.head(p.id)
	p.event(p.f.t, &proto.EventItemCompleted{Item: shellItem("call", script, out, proto.ItemStatusCompleted)})
	p.f.untilLabel(p.id, head, "item_completed")
}

func (f *fixture) wantOpened(id string, numbers ...uint32) {
	f.t.Helper()
	f.m.checkOpened(f.ctx)
	var got []uint32
	for _, l := range f.get(id).Links {
		equal(f.t, l.Kind, proto.WorkKindPullRequest)
		equal(f.t, l.Origin, proto.LinkOriginOpened)
		got = append(got, l.Number)
	}
	equal(f.t, got, numbers)
}

func TestOpenerAndTiming(t *testing.T) {
	for _, at := range []int64{7999, 8000, 15000, 22000, 22001} {
		equal(t, ranAt(at, 10000, new(int64(20000))), at >= 8000 && at <= 22000)
	}
	equal(t, ranAt(99000, 10000, nil), true)
	equal(t, opener(nil) == nil, true)
	for rank := 0; rank <= 3; rank++ {
		a := claim{id: "a", strength: rank}
		equal(t, opener([]claim{a}).id, "a")
		equal(t, opener([]claim{a, {id: "b", strength: rank}}) == nil, true)
		if rank > 0 {
			equal(t, opener([]claim{{id: "b", strength: rank - 1}, a}).id, "a")
		}
	}
	now := int64(10 * reachMS)
	equal(t, worthRetrying(nil, now) == nil, true)
	equal(t, worthRetrying([]int64{now - reachMS - 1}, now) == nil, true)
	equal(t, *worthRetrying([]int64{now - 1, now - reachMS, now - 2*reachMS}, now), now-reachMS)
	for name, kind := range map[string]proto.ToolKind{"mcp__github__create_pull_request": proto.ToolKindOther, "mcp__github__list_pull_requests": proto.ToolKindOther, "WebFetch": proto.ToolKindFetch, "Agent": proto.ToolKindTask} {
		equal(t, openingOf(&proto.Item{Content: &proto.ContentTool{Name: name, ToolKind: kind, Input: []byte("{}")}}).MayOpen(), name == "mcp__github__create_pull_request")
	}
}

func TestOwedChecks(t *testing.T) {
	var checks openedChecks
	equal(t, checks.take() == nil, true)
	for _, n := range []int64{20, 10, 30} {
		checks.owe(n)
	}
	equal(t, *checks.take(), int64(10))
	checks.retry(10, time.Minute)
	equal(t, checks.due(), false)
	checks.owe(40)
	equal(t, *checks.take(), int64(40))
	checks.answered()
	equal(t, checks.failures, 1)
	checks.retryAt = time.Now()
	checks.owe(50)
	equal(t, *checks.take(), int64(10))
	checks.answered()
	equal(t, checks.failures, 0)
	equal(t, checks.due(), false)
}

func TestOpenedByScript(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.tree(time.Hour)
	p := f.root
	script := "./install media-fetch"
	p.emit(t, agents.SubagentStart{Key: "k1", Role: "toolsmith", Description: "adds the tool"}, bySubagent("k1", &proto.EventItemStarted{Item: shellItem("call", script, "", proto.ItemStatusRunning)}))
	f.untilLabel(p.id, 0, "item_started")
	gh.minePulls(myNode(35, "tp-tool", nowMS(), false))
	p.emit(t, bySubagent("k1", &proto.EventItemCompleted{Item: shellItem("call", script, "branch=tp-tool\npr=https://github.com/acme/api/pull/35\n", proto.ItemStatusCompleted)}))
	events := f.untilLabel(p.id, 0, "work_linked")
	linked, done := events[len(events)-1], events[len(events)-2]
	equal(t, linked.ParentID, &done.ID)
	equal(t, linked.AgentID, done.AgentID)
	equal(t, *linked.AgentID == p.ref.AgentID, false)
	link := f.get(p.id).Links[0]
	equal(t, link.Title, "Pull request 35")
	equal(t, *link.Branch, "tp-tool")
	p.endTurn()
	f.wantOpened(p.id, 35)
	equal(t, len(gh.calls(myPulls)), 2)
	equal(t, len(bodiesOf[*proto.EventWorkLinked](f.log(p.id))), 1)
}

func TestOpenedCalls(t *testing.T) {
	for _, tc := range []struct {
		name, script, out string
		offset            int64
		fork              bool
		want              []uint32
	}{
		{"lost", createPR, "hint", 0, false, []uint32{9}},
		{"other time", "./status.sh", "https://github.com/acme/api/pull/1 " + address + " https://github.com/acme/api/pull/3 https://github.com/elsewhere/repo/pull/4", -60000, false, nil},
		{"running", "make check", "ok", 0, false, nil},
		{"background", "make check && gh pr create --head feature-x --fill", "Command running in background", 5000, false, []uint32{9}},
		{"push", "git push -u origin feature-x", " * [new branch] feature-x -> feature-x", 5000, false, nil},
		{"api", "gh api repos/acme/other/pulls -f title=T -f head=feature-x -f base=main", `{"html_url":"https://github.com/acme/other/pull/42"}`, 5000, false, nil},
		{"wrong repo", "gh pr create -R acme/other --head feature-x --fill | tail -1", "hint", 5000, false, nil},
		{"right repo", "gh pr create -R acme/api --head feature-x --fill | tail -1", "hint", 5000, false, []uint32{9}},
		{"already made", "git push origin feature-x && gh pr create --head feature-x --fill", "https://github.com/acme/api/pull/8", 5000, false, []uint32{8}},
		{"fork", createPR, "hint", 5000, true, nil},
		{"fork owner", "gh pr create --head octocat:feature-x --fill | tail -1", "hint", 5000, true, []uint32{9}},
		{"dry-run", "gh pr create --dry-run --head feature-x --base main --fill", "Would have created a Pull Request with:", 5000, false, nil},
		{"wider", `url="$(gh pr view --json url -q .url || gh pr create --fill)"; echo "$url"`, "https://github.com/acme/api/pull/9", -3600000, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gh := newWorkGH(t)
			f := gh.tree(time.Hour)
			p := f.root
			p.begin(tc.script)
			gh.minePulls(myNode(9, "feature-x", nowMS()+tc.offset, tc.fork))
			p.complete(tc.script, tc.out)
			p.endTurn()
			f.wantOpened(p.id, tc.want...)
			if tc.fork && len(tc.want) > 0 {
				equal(t, f.get(p.id).Links[0].Branch, (*string)(nil))
			}
			equal(t, len(gh.calls(myPulls)) > 0, true)
		})
	}
}

func TestOpenedTool(t *testing.T) {
	for _, kind := range []proto.ToolKind{proto.ToolKindOther, proto.ToolKindTask} {
		t.Run(string(kind), func(t *testing.T) {
			gh := newWorkGH(t)
			f := gh.tree(time.Hour)
			p := f.root
			item := func(status proto.ItemStatus, output *string) proto.Item {
				return proto.Item{ID: "call", Status: status, Content: &proto.ContentTool{Name: "mcp__github__create_pull_request", ToolKind: kind, Input: []byte(`{"head":"feature-x"}`), Output: output}}
			}
			p.event(t, &proto.EventItemStarted{Item: item(proto.ItemStatusRunning, nil)})
			f.untilLabel(p.id, 0, "item_started")
			gh.minePulls(myNode(9, "feature-x", nowMS(), false))
			p.event(t, &proto.EventItemCompleted{Item: item(proto.ItemStatusFailed, new(address))})
			if kind == proto.ToolKindOther {
				f.untilLabel(p.id, 0, "work_linked")
				f.wantOpened(p.id, 9)
			} else {
				p.endTurn()
				f.wantOpened(p.id)
			}
			equal(t, len(gh.calls(myPulls)), 1)
		})
	}
}

func TestOpenedListing(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.tree(time.Hour)
	var nodes, urls []string
	for n := 1; n <= 40; n++ {
		nodes = append(nodes, myNode(n, "old", nowMS()-600000, false))
		urls = append(urls, fmt.Sprintf("https://github.com/acme/api/pull/%d", n))
	}
	gh.minePulls(nodes...)
	for range 2 {
		f.root.shell("gh pr list --json url -q '.[].url'", strings.Join(urls, "\n"))
	}
	f.root.endTurn()
	f.wantOpened(f.root.id)
	equal(t, len(gh.calls(myPulls)), 1)
}

func TestOpenedContenders(t *testing.T) {
	for _, lead := range []string{"make check", "./publish.sh --head feature-x", "gh pr list --json url", "./report.sh"} {
		t.Run(lead, func(t *testing.T) {
			gh := newWorkGH(t)
			f := gh.tree(time.Hour)
			child := f.dispatch("Write docs")
			tie := strings.HasPrefix(lead, "./publish")
			script := createPR
			if tie {
				script = lead
			}
			f.root.begin(lead)
			child.begin(script)
			gh.minePulls(myNode(9, "feature-x", nowMS(), false))
			out := address
			if tie || lead == "make check" {
				out = "on feature-x-2: ok"
				child.complete(script, "done")
			}
			f.root.complete(lead, out)
			f.root.endTurn()
			f.wantOpened(f.root.id)
			if tie {
				f.wantOpened(child.id)
				return
			}
			if out == address {
				child.complete(script, "hint")
				child.endTurn()
			}
			f.wantOpened(child.id, 9)
		})
	}
}

func TestOpenedBranch(t *testing.T) {
	for _, name := range []string{"words", "moved", "own", "fork", "other"} {
		t.Run(name, func(t *testing.T) {
			gh := newWorkGH(t)
			f := gh.tree(time.Hour)
			p := f.root
			repo := f.get(p.id).Repos[0]
			branch := *repo.Branch
			script := "./publish.sh"
			if name == "other" {
				branch = *f.get(f.dispatch("child").id).Repos[0].Branch
				script = "make check"
			}
			if name == "words" {
				script = "cargo test"
			}
			p.begin(script)
			if name == "moved" {
				branch = "feature-x"
				runGit(t, repo.Path, "switch", "-c", branch)
			}
			if name == "words" {
				gh.minePulls(myNode(9, "test", nowMS(), false), myNode(10, "ok", nowMS(), false))
			} else {
				gh.minePulls(myNode(9, branch, nowMS(), name == "fork"))
			}
			p.complete(script, "test result: ok")
			p.endTurn()
			if name == "own" || name == "moved" {
				f.wantOpened(p.id, 9)
			} else {
				f.wantOpened(p.id)
			}
		})
	}
}

func TestOpenedOnlyOnce(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.tree(time.Hour)
	p := f.root
	p.begin(createPR)
	first := myNode(8, "feature-x", nowMS(), false)
	gh.minePulls(first)
	p.complete(createPR, "hint")
	p.endTurn()
	f.wantOpened(p.id, 8)
	gh.minePulls(myNode(9, "feature-x", nowMS()+5000, false), first)
	f.m.opened.owe(nowMS())
	f.wantOpened(p.id, 8)
}

func TestOpenedInterrupted(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			gh := newWorkGH(t)
			f := gh.tree(time.Hour)
			p := f.root
			p.begin(createPR)
			gh.minePulls(myNode(9, "feature-x", nowMS(), false))
			if stop {
				done := async(func() error { return f.m.Stop(f.ctx, p.id) })
				p.obeyStop(t)
				check(t, finish(t, done))
			} else {
				check(t, f.m.Interrupt(f.ctx, p.id))
				p.wantInput(t, agents.Interrupt{})
				p.endTurn()
			}
			f.untilLabel(p.id, 0, "work_linked")
			f.wantOpened(p.id, 9)
		})
	}
}

func (f *fixture) retryOpened() {
	f.m.checkOpened(f.ctx)
	o := &f.m.opened
	o.mu.Lock()
	o.retryAt = time.Time{}
	o.mu.Unlock()
	f.m.wakeOpened()
	f.m.checkOpened(f.ctx)
}

func TestOpenedRetries(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprint(restart), func(t *testing.T) {
			gh := newWorkGH(t)
			f := gh.tree(time.Hour)
			p := f.root
			p.begin(createPR)
			gh.minePulls(myNode(9, "feature-x", nowMS(), false))
			gh.set("limit", "HTTP 502: Bad Gateway")
			p.complete(createPR, "done")
			p.endTurn()
			if restart {
				f.shutdown()
				gh.clear("limit")
				f.fixture = f.restart(options{config: gh.config})
				f.m.wakeOpened()
			} else {
				f.retryOpened()
				equal(t, len(gh.calls(myPulls)), 2)
				equal(t, len(f.get(p.id).Links), 0)
				gh.clear("limit")
				f.retryOpened()
			}
			f.untilLabel(p.id, 0, "work_linked")
			f.wantOpened(p.id, 9)
		})
	}
}

func TestOpenedUnreadable(t *testing.T) {
	for _, name := range []string{"truncated", "missing", "none"} {
		t.Run(name, func(t *testing.T) {
			gh := newWorkGH(t)
			f := gh.tree(time.Hour)
			child := f.dispatch("child")
			script := "./publish.sh --head feature-x"
			f.root.begin(script)
			child.begin(createPR)
			child.complete(createPR, "hint")
			path := f.m.store.Home().LogPath(child.id)
			check(t, os.Rename(path, path+".hidden"))
			if name == "truncated" {
				data, err := os.ReadFile(path + ".hidden")
				check(t, err)
				first, _, _ := strings.Cut(string(data), "\n")
				check(t, os.WriteFile(path, []byte(first+"\n"), 0644))
			}
			if name != "none" {
				gh.minePulls(myNode(9, "feature-x", nowMS(), false))
			}
			f.root.complete(script, "done")
			f.root.endTurn()
			f.wantOpened(f.root.id)
			if name == "none" {
				equal(t, len(gh.calls(myPulls)), 1)
				equal(t, f.m.opened.pending(), false)
			} else {
				f.retryOpened()
				f.retryOpened()
				equal(t, len(gh.calls(myPulls)), 3)
				equal(t, len(f.get(f.root.id).Links), 0)
			}
			check(t, os.Rename(path+".hidden", path))
			if name != "none" {
				f.retryOpened()
				f.untilLabel(child.id, 0, "work_linked")
				f.wantOpened(child.id, 9)
				f.wantOpened(f.root.id)
			}
		})
	}
}

func TestOpenedDryRun(t *testing.T) {
	gh := newWorkGH(t)
	f := start(t, t.TempDir(), options{config: gh.config, dryRun: true})
	r := request("demo: gh https://github.com/acme/api/pull/35", "")
	r.Repos = []proto.AttachRepoRequest{attach(f.registerGitHub(t.TempDir(), "api"))}
	id := f.create(r).Session.ID
	events := f.until(id, 0, proto.SessionStatusReview)
	equal(t, len(bodiesOf[*proto.EventItemCompleted](events)) > 0, true)
	f.m.checkOpened(f.ctx)
	equal(t, len(gh.calls("")), 0)
}

func TestOpenedPaused(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.tree(time.Hour)
	f.m.budget.failed("API rate limit exceeded")
	gh.minePulls(myNode(9, "feature-x", nowMS(), false))
	f.root.shell(createPR, "hint")
	f.root.endTurn()
	f.wantOpened(f.root.id)
	_, _, err := f.m.GitHubAttachment(f.ctx, attachmentUUID)
	refused(t, err, core.Missing, "")
	equal(t, len(gh.calls("")), 0)
	f.m.budget.expire()
	f.wantOpened(f.root.id, 9)
}

func TestOpenedSlot(t *testing.T) {
	for _, low := range []bool{false, true} {
		t.Run(fmt.Sprint(low), func(t *testing.T) {
			gh := newWorkGH(t)
			f := gh.tree(time.Hour)
			for range cap(f.m.githubSlots) {
				f.m.githubSlots <- struct{}{}
			}
			f.m.turnEnded(nowMS())
			eventually(t, "waiting on github", func() bool { return !f.m.opened.due() })
			if low {
				f.m.budget.watch(rateWindow(1, time.Hour))
			} else {
				f.m.budget.failed("API rate limit exceeded")
			}
			for range cap(f.m.githubSlots) {
				<-f.m.githubSlots
			}
			f.m.checkOpened(f.ctx)
			equal(t, len(gh.calls(myPulls)), 0)
			f.m.budget.expire()
			f.m.checkOpened(f.ctx)
			equal(t, len(gh.calls(myPulls)), 1)
		})
	}
}

func (o *openedChecks) pending() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.since != nil || o.retrySince != nil
}

type panicOnDone struct{ context.Context }

func (panicOnDone) Done() <-chan struct{} { panic("failed pull request read") }

func TestOpenedReadPanic(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.tree(time.Hour)
	f.m.opened.owe(nowMS())
	done := make(chan struct{})
	if !f.m.background.start(func(ctx context.Context) {
		defer close(done)
		f.m.checkOpened(panicOnDone{ctx})
	}) {
		t.Fatal("manager shut down")
	}
	<-done
	equal(t, f.m.opened.pending(), true)
	f.retryOpened()
	equal(t, f.m.opened.pending(), false)
	equal(t, len(gh.calls(myPulls)), 1)
}
