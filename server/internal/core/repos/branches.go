package repos

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"

	"calin/internal/core"
	"calin/internal/git"
	"calin/internal/proto"
	"calin/internal/text"
)

const origin = "origin"

// Branches are the ones an entry of repos.yaml names (workspace spec, section 6, "A repo's
// branches").
type Branches struct{ Default, Dev, Prod *string }

type branchKey struct {
	key    string
	branch **string
}

func (b *Branches) keys() []branchKey {
	return []branchKey{{"default_branch", &b.Default}, {"dev_branch", &b.Dev}, {"prod_branch", &b.Prod}}
}

func checkBranchName(ctx context.Context, home, name string) error {
	err := git.CheckBranchName(ctx, home, name)
	_, refused := errors.AsType[*git.CommandError](err)
	if refused || err == nil && (name == "HEAD" || strings.ContainsFunc(name, hidden)) {
		return core.Errorf(core.Invalid, "%s is not a valid branch name", text.Quote(name))
	}
	return core.GitFailure(err)
}

// CheckBranches trims the branches wanted for repo: an absent one stays as it is, a blank one is
// removed. Another that changes must be a branch name (Invalid) and, when the repo has a clone, a branch of its
// origin (Missing).
func CheckBranches(ctx context.Context, home string, repo proto.Repo, wanted Branches) (Branches, error) {
	now := Branches{repo.DeclaredDefaultBranch, repo.DevBranch, repo.ProdBranch}
	declared := now.keys()
	for i, k := range wanted.keys() {
		if *k.branch == nil {
			continue
		}
		*k.branch = new(strings.TrimSpace(**k.branch))
		if **k.branch == "" || reflect.DeepEqual(*k.branch, *declared[i].branch) {
			continue
		}
		if err := checkBranchName(ctx, home, **k.branch); err != nil {
			return Branches{}, err
		}
		if !repo.Available {
			continue
		}
		if err := git.RequireRemoteBranch(ctx, repo.Path, origin, **k.branch); err != nil {
			return Branches{}, core.GitFailure(err)
		}
	}
	return wanted, nil
}

// applyBranches drops the names that are no branch names and records each declared default branch
// in its clone, without any network.
func (c *catalog) applyBranches(ctx context.Context, known []registered) {
	c.branchProblems = map[string]string{}
	applied := map[string]Declared{}
	for i := range c.Repos {
		d := &c.Repos[i]
		var problems []string
		failed := func(key string, err error) {
			problems = append(problems, HomeFilePath+": "+key+": "+err.Error())
		}
		for _, k := range d.Branches.keys() {
			if *k.branch == nil {
				continue
			}
			if err := checkBranchName(ctx, c.home.Path, **k.branch); err != nil {
				failed(k.key, err)
				*k.branch = nil
			}
		}
		if path := c.pathOf(*d, known); d.Default != nil && path != "" {
			if first, ok := applied[path]; ok {
				if *first.Default != *d.Default {
					failed("default_branch", core.Errorf(core.Conflict, "%s declares %s for the same clone", first.Name, text.Quote(*first.Default)))
				}
			} else if err := git.SetDefaultBranch(ctx, path, origin, *d.Default); err != nil {
				failed("default_branch", err)
			} else {
				c.recordDefault(path, d.Default)
				applied[path] = *d
			}
		}
		if len(problems) > 0 {
			c.branchProblems[d.Name] = strings.Join(problems, "; ")
		}
	}
}

func (c *catalog) pathOf(d Declared, known []registered) string {
	if i := slices.IndexFunc(known, func(v registered) bool { return v.Name == d.Name }); i >= 0 {
		return known[i].Path
	}
	if found := c.cloneOf(d); found != nil {
		return found.Root
	}
	return ""
}

func (c *catalog) recordDefault(path string, branch *string) {
	for i := range c.found {
		if c.found[i].Root == path {
			c.found[i].DefaultBranch = branch
		}
	}
}
