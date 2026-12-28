package git

import (
	"slices"
	"strings"
	"unicode"

	"calin/internal/proto"
)

// noOpeners open no pull request: programs, and the words of a loop the lexer takes for programs.
var noOpeners = strings.Fields(`
	[ [[ awk basename break case cat cd continue cut date diff dirname done echo egrep esac exit
	export false fi find for grep head jq ls mkdir printf pwd read rg sed set sleep sort tail tee
	test touch tr true uniq wc xargs`)

// ghGroups are the groups of `gh` commands that open no pull request. What is not here may be an
// extension or an alias.
var ghGroups = strings.Fields(
	"auth browse config issue label project release repo run search status workflow")

// gitCommands are git's own commands but `push`. What is not here may be an alias or an extension.
var gitCommands = strings.Fields(`
	add am apply blame branch checkout cherry-pick clean clone commit config describe diff fetch
	for-each-ref init log ls-files ls-remote merge merge-base mv pull rebase reflog remote reset
	restore rev-list rev-parse rm show stash status symbolic-ref tag worktree`)

// Flags of `git` and of `git push` that take the next word.
var (
	gitValued  = []string{"-C", "-c", "--git-dir", "--work-tree"}
	pushValued = []string{"-o", "--push-option", "--receive-pack", "--exec"}
)

// PullRequestCreation is a `gh pr create`, or the API call that does the same.
type PullRequestCreation struct {
	// Repository is the `owner/name` it names, lowercase.
	Repository *string

	// Head is the head branch it names, when it is plain text: `owner:branch` for a fork's.
	Head *string
}

// Fits tells whether c can have made pull: nothing it names says otherwise.
func (c PullRequestCreation) Fits(pull MyPullRequest) bool {
	if c.Repository != nil && *c.Repository != pull.Repository {
		return false
	}
	if c.Head == nil {
		return true
	}
	owner, branch, qualified := strings.Cut(*c.Head, ":")
	if !qualified {
		return !pull.FromFork && *c.Head == pull.Branch
	}
	own, _, _ := strings.Cut(pull.Repository, "/")
	return branch == pull.Branch && strings.EqualFold(own, owner) != pull.FromFork
}

// Opening is what a command has to do with opening a pull request.
type Opening struct {
	Creations []PullRequestCreation

	// Branches are those the other commands push, create or are given as a head.
	Branches []string

	// Unknown is true when what one of its commands does is unknown: it may open any pull request.
	Unknown bool
	Pushes  bool
}

// MayOpen tells whether the command can have opened a pull request.
func (o Opening) MayOpen() bool { return o.Unknown || len(o.Creations) > 0 }

// Speaks tells whether what the command printed can say something of a pull request it opened.
func (o Opening) Speaks() bool { return o.MayOpen() || o.Pushes }

// OpeningOf is what a shell command says of a pull request it may have opened without printing its
// address alone on a line (docs/specs/2026-11-29-github-work.md, section 1). It is as wary as
// [CreatedByCommand]: a branch counts only where a branch stands, and a command that only reads is
// none.
func OpeningOf(command string) Opening {
	var opening Opening
	VisitShellCommands(command, func(program string, args []string) {
		switch {
		case program == "gh":
			opening.takeGh(args)
		case program == "git":
			opening.takeGit(args)
		case program == "curl":
			opening.Unknown = opening.Unknown || slices.ContainsFunc(args, sends)
		case !slices.Contains(noOpeners, program):
			opening.takeUnknown(args)
		}
	})
	return opening
}

// sends tells whether a flag of `curl` makes it send something.
func sends(arg string) bool {
	return slices.ContainsFunc([]string{"-X", "-d", "--request", "--data", "--json"}, func(flag string) bool {
		return strings.HasPrefix(arg, flag)
	})
}

func (o *Opening) takeGh(args []string) {
	repository, args := withoutRepository(args)
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		args = args[1:]
	}
	if len(args) == 0 {
		return
	}
	switch group, rest := args[0], args[1:]; {
	case group == "pr":
		if len(rest) > 0 && (rest[0] == "create" || rest[0] == "new") && !isDryRun(rest) {
			head := plainWord(flagValue(rest, "--head", "-H"))
			o.Creations = append(o.Creations, PullRequestCreation{filled(&repository), filled(&head)})
		}
	case group == "api":
		call := readAPICall(rest)
		made, creates := call.creation()
		if !creates {
			mutates := slices.ContainsFunc(rest, func(arg string) bool { return strings.Contains(arg, "mutation") })
			o.Unknown = o.Unknown || call.posts && (call.endpoint != "graphql" || mutates)
		} else if made.kind == proto.WorkKindPullRequest {
			repository := strings.ToLower(made.repository)
			o.Creations = append(o.Creations, PullRequestCreation{&repository, filled(&call.head)})
		}
	case !slices.Contains(ghGroups, group):
		o.Unknown = true
	}
}

func (o *Opening) takeGit(args []string) {
	at := 0
	for at < len(args) && strings.HasPrefix(args[at], "-") {
		if slices.Contains(gitValued, args[at]) {
			at++
		}
		at++
	}
	if at >= len(args) {
		return
	}
	command, rest := args[at], args[at+1:]
	switch {
	case command == "push":
		o.Pushes = true
		o.Branches = append(o.Branches, pushedBranches(rest)...)
	case command == "checkout":
		o.takeBranch(flagValue(rest, "-b", "-B"))
	case command == "switch":
		o.takeBranch(flagValue(rest, "-c", "-C", "--create", "--force-create"))
	case !slices.Contains(gitCommands, command):
		o.takeUnknown(rest)
	}
}

func (o *Opening) takeUnknown(args []string) {
	o.Unknown = true
	o.takeBranch(flagValue(args, "--head"))
	for _, arg := range args {
		if _, branch, names := strings.Cut(arg, "refs/heads/"); names {
			o.takeBranch(branch)
		}
	}
}

func (o *Opening) takeBranch(word string) {
	if branch := plainWord(word); branch != "" {
		o.Branches = append(o.Branches, branch)
	}
}

// withoutRepository is `gh`'s arguments without `-R <repository>`, which may stand anywhere, and
// the `owner/name` it says, lowercase, or "": the end of `[host/]owner/name` or of an address.
func withoutRepository(args []string) (repository string, rest []string) {
	flags := []string{"--repo", "-R"}
	named := plainWord(flagValue(args, flags...))
	for strings.HasSuffix(named, ".git") {
		named = strings.TrimSuffix(named, ".git")
	}
	parts := strings.Split(strings.ReplaceAll(strings.ToLower(named), ":", "/"), "/")
	if len(parts) >= 2 {
		repository = strings.Join(parts[len(parts)-2:], "/")
	}
	for at := 0; at < len(args); at++ {
		if slices.Contains(flags, args[at]) {
			at++
		} else if !strings.HasPrefix(args[at], "--repo=") {
			rest = append(rest, args[at])
		}
	}
	return repository, rest
}

// pushedBranches are the branches `git push <remote> [+]<from>[:<to>]…` writes; one it deletes is
// none.
func pushedBranches(args []string) []string {
	if slices.Contains(args, "--delete") || slices.Contains(args, "-d") {
		return nil
	}
	var plain []string
	for at := 0; at < len(args); at++ {
		if !strings.HasPrefix(args[at], "-") {
			plain = append(plain, args[at])
		} else if slices.Contains(pushValued, args[at]) {
			at++
		}
	}
	var branches []string
	for _, refspec := range plain[min(len(plain), 1):] {
		from, to, both := strings.Cut(strings.TrimLeft(refspec, "+"), ":")
		if !both {
			to = from
		}
		to = plainWord(strings.TrimPrefix(to, "refs/heads/"))
		if !strings.HasPrefix(refspec, ":") && to != "HEAD" && to != "" {
			branches = append(branches, to)
		}
	}
	return branches
}

// BranchesPrinted are the branches an output names where a branch stands: git's report of a push,
// GitHub's hint to open a pull request for one, `refs/heads/<name>`, and `branch=<name>` as a tool
// prints it.
func BranchesPrinted(output string) []string {
	var found []string
	for _, line := range lines(output) {
		if branch := pushedLine(line); branch != "" {
			found = append(found, branch)
		}
	}
	for _, word := range strings.Fields(output) {
		name, named := strings.CutPrefix(word, "branch=")
		for _, before := range []string{"/pull/new/", "refs/heads/"} {
			if !named {
				_, name, named = strings.Cut(word, before)
			}
		}
		if name = strings.Trim(name, `'",`); named && name != "" {
			found = append(found, name)
		}
	}
	return found
}

// pushedLine is the branch in what git prints of a ref it pushed: ` * [new branch]      HEAD -> fix`,
// `   1a2b3c4..5d6e7f8  fix -> fix`. A fetch prints `fix -> origin/fix`, a refused push begins
// with `!`.
func pushedLine(line string) string {
	line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "*+"))
	refs, created := strings.CutPrefix(line, "[new branch]")
	if !created {
		space := strings.IndexFunc(line, unicode.IsSpace)
		if space < 0 {
			return ""
		}
		from, to, ranged := strings.Cut(line[:space], "..")
		if !ranged || !isShortCommit(from) || !isShortCommit(strings.TrimLeft(to, ".")) {
			return ""
		}
		refs = line[space:]
	}
	words := strings.Fields(refs)
	if len(words) < 3 || words[1] != "->" {
		return ""
	}
	return words[2]
}

func isShortCommit(id string) bool {
	return len(id) >= 4 && strings.Trim(id, "0123456789abcdefABCDEF") == ""
}
