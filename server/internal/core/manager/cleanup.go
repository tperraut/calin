package manager

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"calin/internal/core/workspace"
	"calin/internal/git"
	"calin/internal/proto"
)

type cleanupEntry struct {
	item     proto.CleanupItem
	archived bool
	skip     string
}

type cleanupBatch []cleanupEntry

func (m *Manager) CleanupPlan(ctx context.Context, task *string) (proto.CleanupPlan, error) {
	var scope proto.CleanupScope = &proto.CleanupScopeUnused{}
	if task != nil {
		scope = &proto.CleanupScopeTask{SessionID: *task}
	}
	ctx, cancel := context.WithCancel(ctx)
	var (
		listed  []proto.CleanupContainer
		listErr error
		listing sync.WaitGroup
	)
	defer listing.Wait()
	defer cancel()
	listing.Go(func() { listed, listErr = m.containersIn(ctx, scope) })
	batch, err := m.gather(ctx, scope, m.knownPulls)
	if err != nil {
		return proto.CleanupPlan{}, err
	}
	listing.Wait()
	plan := batch.plan()
	plan.Containers = listed
	return plan, listErr
}

func (batch cleanupBatch) plan() proto.CleanupPlan {
	var plan proto.CleanupPlan
	allMerged := true
	for _, entry := range batch {
		item := entry.item
		if entry.skip != "" {
			plan.Skipped = append(plan.Skipped, proto.CleanupSkip{SessionID: item.SessionID, SessionTitle: item.SessionTitle, SessionRepoID: item.SessionRepoID, RepoName: item.RepoName, Branch: item.Branch, Reason: entry.skip})
			allMerged = false
		} else if item.Worktree || item.Merged != nil {
			plan.Items = append(plan.Items, item)
			if item.Merged == nil || item.OtherBranch != nil && !item.OtherBranch.Merged {
				allMerged = false
			}
		}
	}
	plan.AllMerged = allMerged && len(plan.Items) > 0
	return plan
}

func (m *Manager) CleanUp(ctx context.Context, request proto.CleanupRequest) (proto.CleanupResult, error) {
	if task, ok := request.Scope.(*proto.CleanupScopeTask); ok {
		if err := m.refuseImported(task.SessionID); err != nil {
			return proto.CleanupResult{}, err
		}
	}
	ctx = context.WithoutCancel(ctx)
	// First: a container may still write in a worktree that goes, and it takes long enough for the
	// user to unarchive a task meanwhile.
	removed := m.removeContainers(ctx, request)
	fresh, err := m.gather(ctx, request.Scope, m.knownPulls)
	if err != nil {
		return proto.CleanupResult{}, err
	}
	result := m.applyCleanup(ctx, request, fresh)
	result.Containers = removed
	return result, nil
}

func (m *Manager) applyCleanup(ctx context.Context, request proto.CleanupRequest, fresh cleanupBatch) proto.CleanupResult {
	var result proto.CleanupResult
	for _, asked := range request.Items {
		outcome := proto.CleanupOutcome{SessionID: asked.SessionID, SessionRepoID: asked.SessionRepoID, Branch: asked.Branch}
		discard, why := fresh.check(asked, request.DiscardUnsaved)
		if why == "" {
			why = m.cleanOne(ctx, asked, discard, &outcome)
		}
		if why != "" {
			outcome.Refused = &why
		}
		result.Items = append(result.Items, outcome)
	}
	return result
}

func (batch cleanupBatch) check(asked proto.CleanupTarget, consent bool) (workspace.Unsaved, string) {
	var discard workspace.Unsaved
	at := slices.IndexFunc(batch, func(e cleanupEntry) bool {
		return e.item.SessionID == asked.SessionID && e.item.SessionRepoID == asked.SessionRepoID
	})
	if at < 0 {
		return discard, "not part of this clean-up"
	}
	entry := batch[at]
	item := entry.item
	if why := entry.changed(asked); why != "" {
		return discard, why
	}
	unsaved := workspace.Unsaved{Uncommitted: item.Uncommitted, Commits: item.UnsavedCommits}
	shown := workspace.Unsaved{Uncommitted: asked.Uncommitted, Commits: asked.UnsavedCommits}
	if !unsaved.Within(shown) {
		return discard, "it holds unsaved work the dialog did not show: look at it again"
	}
	if consent {
		discard = unsaved
	}
	if lost := unsaved.WordsIfOverLimit(discard); lost != "" {
		return discard, fmt.Sprintf("it holds %s: confirm again to discard them", lost)
	}
	return discard, ""
}

func (entry cleanupEntry) changed(asked proto.CleanupTarget) string {
	item := entry.item
	switch {
	case !entry.archived:
		return "its task is not archived"
	case entry.skip != "":
		return entry.skip
	case !item.Worktree && item.Merged == nil:
		return "nothing is left to clean up"
	case item.Branch != asked.Branch || item.Worktree != asked.Worktree || !samePtr(item.LocalTip, asked.LocalTip) || !samePtr(item.RemoteTip, asked.RemoteTip):
		if asked.LocalTip != nil && item.BranchKept != nil {
			return "the branch stays: " + *item.BranchKept
		}
		return "it changed since the dialog read it: look at it again"
	}
	return ""
}

func (m *Manager) cleanOne(ctx context.Context, asked proto.CleanupTarget, discard workspace.Unsaved, outcome *proto.CleanupOutcome) string {
	if asked.Worktree {
		err := m.tell(ctx, asked.SessionID, func(d *driver) error { return d.removeWorktree(asked.SessionRepoID, discard, true) })
		if err != nil {
			return reasonOf(err, "remove a worktree")
		}
		outcome.WorktreeRemoved = true
	}
	if asked.LocalTip == nil {
		return ""
	}
	deleted, err := ask(ctx, m, asked.SessionID, func(d *driver) (git.RemoteDeletion, error) {
		return d.deleteBranch(asked.SessionRepoID, *asked.LocalTip, asked.RemoteTip)
	})
	if err != nil {
		return reasonOf(err, "delete a branch")
	}
	outcome.LocalDeleted = true
	switch deleted.State {
	case git.RemoteDeleted:
		outcome.RemoteDeleted = true
	case git.RemoteRefused:
		return "deleted on this machine; origin kept it: " + deleted.Reason
	case git.RemoteNotAsked:
	}
	return ""
}
