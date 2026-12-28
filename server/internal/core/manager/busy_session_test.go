package manager

import (
	"strings"
	"testing"
	"time"

	"calin/internal/git"
	"calin/internal/proto"
)

func TestGitHubAnswersWhileASessionIsBusy(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for name, act := range map[string]func(f *fixture, api proto.Repo, id string) error{
		"list": func(f *fixture, _ proto.Repo, _ string) error {
			_, err := f.m.WorkPullRequests(f.ctx, nil, git.OpenPullRequests, true)
			return err
		},
		"merge": func(f *fixture, api proto.Repo, _ string) error {
			return f.m.Merge(f.ctx, api.ID, 5, proto.MergeRequest{Method: proto.MergeMethodRebase, Confirm: 5, HeadSHA: &sha})
		},
		"link": func(f *fixture, api proto.Repo, id string) error {
			_, err := f.m.Link(f.ctx, id, itemRef(api, proto.WorkKindPullRequest, 5))
			return err
		},
		"unlink": func(f *fixture, api proto.Repo, id string) error {
			for _, n := range []uint32{5, 6} {
				_, err := f.m.recordLink(f.ctx, proto.WorkLink{SessionID: id, RepoID: api.ID, Kind: proto.WorkKindPullRequest, Number: n, Origin: proto.LinkOriginUser}, nil, nil)
				check(f.t, err)
			}
			return f.m.Unlink(f.ctx, id, itemRef(api, proto.WorkKindPullRequest, 6))
		},
	} {
		t.Run(name, func(t *testing.T) {
			gh := newWorkGH(t)
			f := gh.page("api")
			api := f.m.ListRepos()[0]
			id := f.createIn("work", attach(api))
			f.settleTurn(f.agent())
			pull := strings.Replace(ghPull(5, "OPEN"), "branch-5", *f.get(id).Repos[0].Branch, 1)
			gh.set("prs.json", "["+pull+"]")
			gh.set("pr-5.json", strings.Replace(pull, "{", `{"headRefOid":"`+sha+`",`, 1))
			gh.set("merged.json", strings.Replace(pull, "OPEN", "MERGED", 1))
			release := make(chan struct{})
			defer close(release)
			check(t, f.m.notify(id, "a setup that runs for minutes", func(*driver) error { <-release; return nil }))
			done := async(func() error { return act(f, api, id) })
			select {
			case err := <-done:
				check(t, err)
			case <-time.After(3 * time.Second):
				t.Fatal("GitHub answered, but the call waits for the session")
			}
			equal(t, len(f.get(id).Links), 1)
		})
	}
}
