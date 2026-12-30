package manager

import (
	"slices"

	"calin/internal/proto"
)

// pullRequestRecorded keeps the pull request, and shows a merge on the Work page without waiting for
// its next read.
func (d *driver) pullRequestRecorded(pull proto.PullRequest) {
	d.keepPullRequest(pull)
	if pull.State != proto.PullRequestStateMerged {
		return
	}
	for _, repo := range d.repos {
		if repo.ID == pull.SessionRepoID && d.m.board.repo(repo.RepoID).recordMerge(pull) {
			d.m.store.WorkChanged(repo.RepoID)
		}
	}
}

// keepPullRequest keeps the pull request on record, one per repo.
func (d *driver) keepPullRequest(pull proto.PullRequest) {
	at := slices.IndexFunc(d.pullRequests, func(known proto.PullRequest) bool { return known.SessionRepoID == pull.SessionRepoID })
	if at < 0 {
		d.pullRequests = append(d.pullRequests, pull)
		return
	}
	d.pullRequests[at] = pull
}

// samePullRequest is true when two values describe the same pull request in the same state,
// whenever each was observed.
func samePullRequest(a, b proto.PullRequest) bool {
	a.UpdatedAt, b.UpdatedAt = 0, 0
	return a == b
}

func (d *driver) recordObserved(observed []proto.PullRequest) error {
	for _, now := range observed {
		at := slices.IndexFunc(d.pullRequests, func(p proto.PullRequest) bool { return p.SessionRepoID == now.SessionRepoID && p.Number == now.Number })
		if at < 0 {
			continue
		}
		known := d.pullRequests[at]
		if known.State == proto.PullRequestStateMerged && now.State != proto.PullRequestStateMerged || samePullRequest(known, now) {
			continue
		}
		if _, err := d.append(byCalin(&proto.EventPullRequestUpdated{PullRequest: now}, nil)); err != nil {
			return err
		}
	}
	return nil
}
