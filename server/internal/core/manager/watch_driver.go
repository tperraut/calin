package manager

import "calin/internal/proto"

func (d *driver) recordObserved(observed []proto.PullRequest) error {
	for _, now := range observed {
		for _, known := range d.pullRequests {
			if known.SessionRepoID != now.SessionRepoID || known.Number != now.Number {
				continue
			}
			if known.State == proto.PullRequestStateMerged && now.State != proto.PullRequestStateMerged {
				break
			}
			if !samePullRequest(known, now) {
				if _, err := d.append(byCalin(&proto.EventPullRequestUpdated{PullRequest: now}, nil)); err != nil {
					return err
				}
			}
			break
		}
	}
	return nil
}

func (d *driver) onPolled(observed []proto.PullRequest) error {
	if err := d.recordObserved(observed); err != nil {
		return err
	}
	if d.shipping.isShipping() || len(d.pullRequests) == 0 {
		return nil
	}
	for _, p := range d.pullRequests {
		if p.State.IsOpen() {
			return nil
		}
	}
	if err := d.dropAgent(); err != nil {
		return err
	}
	if _, err := d.setAgentStatus(proto.AgentStatusDone); err != nil {
		return err
	}
	return d.settle(proto.SessionStatusDone)
}
