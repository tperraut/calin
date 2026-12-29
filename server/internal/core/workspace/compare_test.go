package workspace

import (
	"os"
	"slices"
	"testing"
	"time"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
)

func TestWorktreeAndCommittedComparisons(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, role := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+role+"_NAME", "Calin Test")
		t.Setenv("GIT_"+role+"_EMAIL", "test@calin.invalid")
	}
	ctx, dir := t.Context(), t.TempDir()
	if err := git.InitRepository(ctx, dir); err != nil {
		t.Fatal(err)
	}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(dir+"/example", []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("first\n")
	base, err := git.CommitAll(ctx, dir, "base", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}

	s := Session{
		Detail: &proto.SessionDetail{Repos: []proto.SessionRepo{{ID: "r", RepoID: "repo", Name: "app", Path: dir, Mode: proto.RepoModeWrite, Branch: new("main"), BaseRef: &base}}},
		ClonePath: func(id string) *string {
			if id != "repo" {
				t.Fatal(id)
			}
			return &dir
		},
		SeenPulls: func(string) []proto.WorkPullRequest {
			return []proto.WorkPullRequest{{Number: 3, Branch: new("main"), State: proto.PullRequestStateOpen}}
		},
	}
	if branches, err := s.ComparisonBranches(ctx, "r"); err != nil || !slices.Equal(branches, []string{"main"}) {
		t.Fatal(branches, err)
	}
	write("second\n")
	check := func() {
		t.Helper()
		all, err := s.Changes(ctx, nil)
		if err != nil || len(all) != 1 || all[0].Added != 1 || all[0].Removed != 1 || all[0].PullRequest == nil || *all[0].PullRequest != 3 || all[0].BranchDeleted {
			t.Fatal(all, err)
		}
		d, err := s.FileDiff(ctx, "r", "example", nil)
		if err != nil || d.Old == nil || *d.Old != "first\n" || d.New == nil || *d.New != "second\n" {
			t.Fatal(d, err)
		}
	}
	check()
	if d, err := s.FileDiff(ctx, "r", "example", new("main")); err != nil || d.New == nil || *d.New != "second\n" {
		t.Fatal(d, err)
	}
	if _, err := s.FileDiff(ctx, "r", "example", new("missing")); !core.IsKind(err, core.Conflict) || err.Error() != "Cannot compare app against missing" {
		t.Fatal(err)
	}
	if _, err := git.CommitAll(ctx, dir, "change", 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), dir+"/out"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FileDiff(ctx, "r", "out/name", nil); !core.IsKind(err, core.Invalid) {
		t.Fatal(err)
	}
	write("local changes in the clone\n")
	s.Detail.Repos[0].Path = dir + "/removed"
	check()
	s.Detail.Repos[0].Branch = new("missing")
	if all, err := s.Changes(ctx, nil); err != nil || len(all) != 1 || !all[0].BranchDeleted || len(all[0].Files) != 0 {
		t.Fatal(all, err)
	}
}
