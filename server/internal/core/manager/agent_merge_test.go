package manager

import (
	"context"
	"testing"
	"time"

	"calin/internal/agents"
	"calin/internal/proto"
)

func (gh workGH) opened() *tree {
	f := start(gh.t, gh.t.TempDir(), options{config: func(c *Config) { gh.config(c); c.PullRequestPoll = 0 }}).gitHubTree()
	f.linkOpened(f.root.id, 5)
	gh.set("prs.json", "["+ghPull(5, "OPEN")+"]")
	f.m.watchWork(f.ctx)
	equal(gh.t, f.cards(f.root.id)[0].State, proto.PullRequestStateOpen)
	gh.set("prs.json", "["+ghPull(5, "MERGED")+"]")
	return f
}

func (f *tree) untilMerged() {
	f.t.Helper()
	eventually(f.t, "merged on the panel", func() bool { return f.cards(f.root.id)[0].State == proto.PullRequestStateMerged })
}

func mergeItem(status proto.ItemStatus) proto.Item {
	item := shellItem("call", "gh pr merge 5 --rebase --delete-branch", "", status)
	item.Content.(*proto.ContentTool).Output = nil
	return item
}

func TestAgentMergeShowsAtOnce(t *testing.T) {
	for _, status := range []proto.ItemStatus{proto.ItemStatusCompleted, proto.ItemStatusFailed} {
		t.Run(string(status), func(t *testing.T) {
			gh := newWorkGH(t)
			f := gh.opened()
			feed := f.upserts()
			f.root.event(t, &proto.EventItemCompleted{Item: mergeItem(status)})
			f.untilMerged()
			eventually(t, "the feed says so", func() bool { return nextUpdate(t, feed).WorkChanged != nil })
			equal(t, len(gh.calls("pr list")), 2)
		})
	}
}

func TestChildMergesThePullRequestOfItsTask(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.opened()
	child := f.dispatch("Ship")
	child.event(t, &proto.EventItemCompleted{Item: mergeItem(proto.ItemStatusCompleted)})
	f.untilMerged()
}

func TestSubagentMerges(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.opened()
	f.root.emit(t, agents.SubagentStart{Key: "k1", Role: "shipper", Description: "merges"}, bySubagent("k1", &proto.EventItemCompleted{Item: mergeItem(proto.ItemStatusCompleted)}))
	f.untilMerged()
}

func TestBackgroundMergeIsReadWhenItEnds(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.opened()
	gh.set("prs.json", "["+ghPull(5, "OPEN")+"]")
	key := "call"
	f.root.emit(t, agents.SubagentStart{Key: key, Role: agents.CommandRole, Description: "gh pr merge 5", ItemID: &key},
		agents.Event{Body: &proto.EventItemCompleted{Item: mergeItem(proto.ItemStatusCompleted)}})
	eventually(t, "the read when the call returned", func() bool { return len(gh.calls("pr list")) == 2 })
	f.root.endTurn()
	gh.set("prs.json", "["+ghPull(5, "MERGED")+"]")
	f.root.emit(t, agents.SubagentEnded{Key: key, OK: true})
	f.untilMerged()
	equal(t, len(gh.calls("pr list")), 3)
}

func TestDeclinedMergeIsNone(t *testing.T) {
	f := newWorkGH(t).opened()
	for status, may := range map[proto.ItemStatus]bool{proto.ItemStatusDeclined: false, proto.ItemStatusFailed: true, proto.ItemStatusCompleted: true} {
		item := mergeItem(status)
		equal(t, f.m.mayMerge(&item), may)
	}
}

func TestAgentMergeWaitsOutTheRateLimit(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.opened()
	f.m.budget.failed("API rate limit exceeded")
	f.m.githubStatus.mu.Lock()
	f.m.githubStatus.readAt = time.Time{}
	f.m.githubStatus.mu.Unlock()
	before := len(gh.calls(""))
	f.m.readTaskPulls(f.ctx, f.root.id)
	equal(t, len(gh.calls("")), before)
	f.m.budget.expire()
	f.m.readTaskPulls(f.ctx, f.root.id)
	equal(t, f.cards(f.root.id)[0].State, proto.PullRequestStateMerged)
}

func TestAgentMergeWaitsForASlot(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.opened()
	for range cap(f.m.githubSlots) {
		f.m.githubSlots <- struct{}{}
	}
	ctx, cancel := context.WithCancel(f.ctx)
	cancel()
	f.m.readTaskPulls(ctx, f.root.id)
	reading := async(func() error { f.m.readTaskPulls(f.ctx, f.root.id); return nil })
	time.Sleep(50 * time.Millisecond)
	equal(t, len(gh.calls("pr list")), 1)
	for range cap(f.m.githubSlots) {
		<-f.m.githubSlots
	}
	check(t, finish(t, reading))
	equal(t, f.cards(f.root.id)[0].State, proto.PullRequestStateMerged)
}
