package manager

import (
	"context"
	"fmt"

	"calin/internal/core/workspace"
	"calin/internal/git"
	"calin/internal/proto"
)

type branchPulls struct {
	open, closed *uint32
	merged       *proto.WorkPullRequest
}

func (b *branchPulls) consider(p *proto.WorkPullRequest) {
	switch p.State {
	case proto.PullRequestStateDraft, proto.PullRequestStateOpen:
		if b.open == nil {
			b.open = &p.Number
		}
	case proto.PullRequestStateMerged:
		if b.merged == nil {
			b.merged = p
		}
	case proto.PullRequestStateClosed:
		if b.closed == nil {
			b.closed = &p.Number
		}
	}
}

func pullsOn(branch string, recorded *proto.PullRequest, listed []proto.WorkPullRequest) branchPulls {
	var pulls branchPulls
	var linked *proto.WorkPullRequest
	for i := range listed {
		p := &listed[i]
		if orEmpty(p.Branch) == branch {
			pulls.consider(p)
		}
		if recorded != nil && p.Number == recorded.Number {
			linked = p
		}
	}
	if recorded != nil {
		if linked == nil {
			linked = &proto.WorkPullRequest{Number: recorded.Number, State: recorded.State}
		}
		if orEmpty(linked.Branch) != branch {
			pulls.consider(linked)
		}
	}
	return pulls
}

func deliveryOf(ctx context.Context, clone, branch string, recorded *proto.PullRequest, listed []proto.WorkPullRequest) (workspace.Delivery, error) {
	pulls := pullsOn(branch, recorded, listed)
	delivery := workspace.Delivery{OpenPull: pulls.open, ClosedPull: pulls.closed}
	merged := pulls.merged
	if merged == nil {
		return delivery, nil
	}
	pull := &workspace.MergedPull{Number: merged.Number, Base: merged.Base}
	var err error
	if merged.HeadSHA != nil {
		pull.After, err = git.CommitsAfter(ctx, clone, remote, branch, *merged.HeadSHA)
		if err != nil {
			return delivery, err
		}
	}
	if merged.Base != nil {
		pull.BaseMerged, err = git.InDefault(ctx, clone, remote, *merged.Base)
		if err != nil {
			return delivery, err
		}
	}
	delivery.MergedPull = pull
	return delivery, nil
}

func otherBranch(ctx context.Context, clone, path, branch string, listed []proto.WorkPullRequest) (*proto.CleanupOtherBranch, error) {
	other, err := git.CurrentBranch(ctx, path)
	if err != nil || other == "" || other == branch {
		return nil, err
	}
	base, err := git.DefaultBranch(ctx, clone, remote)
	if err != nil {
		return nil, err
	}
	var target *string
	if base != "" {
		target = &base
	}
	state, err := git.StateOfBranch(ctx, clone, remote, other, nil, target)
	if err != nil {
		return nil, err
	}
	delivery, err := deliveryOf(ctx, clone, other, nil, listed)
	if err != nil {
		return nil, err
	}
	delivery.Target, delivery.TargetMerged, delivery.InTarget = target, true, state.InTarget
	merged, words := workspace.Delivered(delivery, false)
	if merged != nil {
		words = mergedWords(merged)
	}
	return &proto.CleanupOtherBranch{Branch: other, Merged: merged != nil, State: words + "; " + branchLocation(state)}, nil
}

func mergedWords(merged proto.CleanupMerged) string {
	switch how := merged.(type) {
	case *proto.CleanupMergedPullRequest:
		return fmt.Sprintf("merged by pull request #%d", how.Number)
	case *proto.CleanupMergedTarget:
		return "merged into " + how.Target
	case *proto.CleanupMergedParent:
		return "merged by its parent task"
	case *proto.CleanupMergedEmpty:
		return "empty"
	}
	panic("unknown merge evidence")
}

func branchLocation(state git.BranchState) string {
	if state.RemoteTip == nil {
		return "only on this machine"
	}
	if state.RemoteAhead {
		return "on origin, with commits this machine does not have"
	}
	return "on origin"
}
