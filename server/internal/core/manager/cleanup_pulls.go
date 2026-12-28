package manager

import (
	"context"
	"fmt"

	"calin/internal/core/workspace"
	"calin/internal/git"
	"calin/internal/proto"
)

func deliveryOf(ctx context.Context, clone, branch string, recorded *proto.PullRequest, listed []proto.WorkPullRequest) (workspace.Delivery, error) {
	var delivery workspace.Delivery
	var merged, linked *proto.WorkPullRequest
	consider := func(p *proto.WorkPullRequest) {
		switch p.State {
		case proto.PullRequestStateDraft, proto.PullRequestStateOpen:
			if delivery.OpenPull == nil {
				delivery.OpenPull = &p.Number
			}
		case proto.PullRequestStateMerged:
			if merged == nil {
				merged = p
			}
		case proto.PullRequestStateClosed:
			if delivery.ClosedPull == nil {
				delivery.ClosedPull = &p.Number
			}
		}
	}
	for i := range listed {
		p := &listed[i]
		if orEmpty(p.Branch) == branch {
			consider(p)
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
			consider(linked)
		}
	}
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
		switch how := merged.(type) {
		case *proto.CleanupMergedPullRequest:
			words = fmt.Sprintf("merged by pull request #%d", how.Number)
		case *proto.CleanupMergedTarget:
			words = "merged into " + how.Target
		case *proto.CleanupMergedParent:
			words = "merged by its parent task"
		case *proto.CleanupMergedEmpty:
			words = "empty"
		}
	}
	where := "only on this machine"
	if state.RemoteTip != nil {
		where = "on origin"
		if state.RemoteAhead {
			where += ", with commits this machine does not have"
		}
	}
	return &proto.CleanupOtherBranch{Branch: other, Merged: merged != nil, State: words + "; " + where}, nil
}
