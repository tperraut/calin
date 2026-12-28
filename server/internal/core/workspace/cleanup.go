package workspace

import (
	"calin/internal/git"
	"calin/internal/proto"
	"fmt"
	"math"
	"strings"
)

type Unsaved struct{ Uncommitted, Commits uint32 }

var AnyUnsaved = Unsaved{math.MaxUint32, math.MaxUint32}

func (u Unsaved) Within(limit Unsaved) bool {
	return u.Uncommitted <= limit.Uncommitted && u.Commits <= limit.Commits
}
func (u Unsaved) WordsIfOverLimit(limit Unsaved) string {
	if u.Within(limit) {
		return ""
	}
	return u.Words()
}
func (u Unsaved) Words() string {
	var words []string
	if u.Uncommitted > 0 {
		words = append(words, fmt.Sprintf("%d uncommitted paths", u.Uncommitted))
	}
	if u.Commits > 0 {
		words = append(words, fmt.Sprintf("%d unpushed commits", u.Commits))
	}
	return strings.Join(words, " and ")
}

type Scope int

const (
	Task Scope = iota
	Unused
)

type MergedPull struct {
	Number     uint32
	After      *uint32
	Base       *string
	BaseMerged bool
}
type Delivery struct {
	OpenPull       *uint32
	MergedPull     *MergedPull
	ClosedPull     *uint32
	Target         *string
	TargetMerged   bool
	InTarget       *bool
	OwnCommits     *uint32
	InMergedParent bool
}
type Remote struct{ Exists, Ahead, PullsKnown bool }
type Facts struct {
	Scope                                                                          Scope
	Busy                                                                           *string
	Archived, CalinBranch, Worktree                                                bool
	Uncommitted, Stray                                                             uint32
	BranchExists, DefaultBranch, CheckedOutElsewhere, UsedByActive, BaseOfOpenPull bool
	Delivery
	Remote Remote
}

// A zero Cleanup has nothing left to clean. Only a non-nil Merged permits branch removal.
type Cleanup struct {
	Skip                   string
	Worktree               bool
	Merged                 proto.CleanupMerged
	BranchKept, RemoteKept string
	Unsaved                Unsaved
}

const PullsUnknown = "this repo's pull requests were not read since the server started"

func SkipReason(scope Scope, busy *string, archived bool) string {
	if busy != nil {
		return "the task is " + *busy + ": its agent may still work there"
	}
	if scope == Unused && !archived {
		return "its task is not archived"
	}
	return ""
}
func DecideCleanup(f Facts) Cleanup {
	if reason := SkipReason(f.Scope, f.Busy, f.Archived); reason != "" {
		return Cleanup{Skip: reason}
	}
	if !f.Worktree && !f.BranchExists {
		return Cleanup{}
	}
	merged, why := branch(f)
	if !f.Worktree && why != "" {
		return Cleanup{Skip: "worktree already gone; branch kept: " + why}
	}
	c := Cleanup{Worktree: f.Worktree, Merged: merged, BranchKept: why}
	if merged != nil && f.Remote.Exists {
		if f.Remote.Ahead {
			c.RemoteKept = git.OriginAhead
		} else if !f.Remote.PullsKnown {
			c.RemoteKept = PullsUnknown
		}
	}
	if f.Worktree {
		c.Unsaved = Unsaved{f.Uncommitted, f.Stray}
	}
	return c
}
func branch(f Facts) (proto.CleanupMerged, string) {
	switch {
	case !f.BranchExists:
		return nil, "already deleted"
	case !f.CalinBranch:
		return nil, "not a branch Calin created for this task"
	case f.DefaultBranch:
		return nil, "the repository's default branch"
	case f.CheckedOutElsewhere:
		return nil, "checked out in another worktree"
	case f.UsedByActive:
		return nil, "a task that is not archived uses it"
	case f.BaseOfOpenPull:
		return nil, "an open pull request targets it"
	}
	return Delivered(f.Delivery, f.Worktree && f.Uncommitted > 0)
}
func Delivered(d Delivery, uncommitted bool) (proto.CleanupMerged, string) {
	if d.OpenPull != nil {
		return nil, fmt.Sprintf("not merged: pull request #%d is still open", *d.OpenPull)
	}
	if p := d.MergedPull; p != nil && p.After != nil && *p.After == 0 && p.BaseMerged {
		return &proto.CleanupMergedPullRequest{Number: p.Number}, ""
	}
	if d.MergedPull == nil && d.ClosedPull == nil && d.OwnCommits != nil && *d.OwnCommits == 0 {
		if uncommitted {
			return nil, "nothing committed, and its worktree holds uncommitted work"
		}
		return &proto.CleanupMergedEmpty{}, ""
	}
	if d.InTarget != nil && *d.InTarget && d.Target != nil && d.TargetMerged {
		return &proto.CleanupMergedTarget{Target: *d.Target}, ""
	}
	if d.InMergedParent {
		return &proto.CleanupMergedParent{}, ""
	}
	if p := d.MergedPull; p != nil {
		return nil, p.reason()
	}
	if d.ClosedPull != nil {
		return nil, fmt.Sprintf("not merged: pull request #%d was closed without merging", *d.ClosedPull)
	}
	if d.Target != nil {
		return nil, "not merged: its commits are not in " + *d.Target
	}
	return nil, "not merged: no pull request, and no branch to compare it with"
}
func (p MergedPull) reason() string {
	if p.After == nil {
		return fmt.Sprintf("not merged: pull request #%d is merged, but its last commit is not known here", p.Number)
	}
	if *p.After == 0 {
		base := "another branch"
		if p.Base != nil {
			base = *p.Base
		}
		return fmt.Sprintf("not merged: pull request #%d was merged into %s, which is not merged", p.Number, base)
	}
	noun := "commits"
	if *p.After == 1 {
		noun = "commit"
	}
	return fmt.Sprintf("not merged: %d %s after pull request #%d was merged", *p.After, noun, p.Number)
}
