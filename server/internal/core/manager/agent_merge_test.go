package manager

import (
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

func TestAgentMergeWaitsOutTheRateLimit(t *testing.T) {
	gh := newWorkGH(t)
	f := gh.opened()
	f.m.budget.failed("API rate limit exceeded")
	f.m.readTaskPulls(f.ctx, f.root.id)
	equal(t, len(gh.calls("pr list")), 1)
	f.m.budget.expire()
	f.ageWork(6 * time.Minute)
	f.m.watchWork(f.ctx)
	equal(t, f.cards(f.root.id)[0].State, proto.PullRequestStateMerged)
}
