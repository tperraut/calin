package manager

import (
	"fmt"
	"slices"
	"sync"

	"calin/internal/proto"
)

type sampleOverlay struct {
	mu     sync.Mutex
	items  map[proto.WorkRef]*sampleChange
	reruns map[runKey]bool
	moved  map[string]string
	added  []proto.ProjectItem
}
type runKey struct {
	repo string
	id   uint64
}
type sampleChange struct {
	comments  []proto.WorkComment
	state     proto.PullRequestState
	head      *string
	mergedAt  *int64
	issue     proto.IssueState
	reviewers []string
}

func (o *sampleOverlay) change(item proto.WorkRef, update func(*sampleChange)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.items == nil {
		o.items = map[proto.WorkRef]*sampleChange{}
	}
	if o.items[item] == nil {
		o.items[item] = &sampleChange{}
	}
	update(o.items[item])
}

func (o *sampleOverlay) onPulls(items []proto.WorkPullRequest) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := range items {
		p := &items[i]
		if change := o.items[proto.WorkRef{RepoID: p.RepoID, Kind: proto.WorkKindPullRequest, Number: p.Number}]; change != nil {
			if change.state != "" {
				p.State = change.state
			}
			if change.head != nil {
				p.HeadSHA = change.head
			}
			if change.mergedAt != nil {
				p.MergedAt = change.mergedAt
			}
		}
	}
}

func (o *sampleOverlay) onDetail(d *proto.PullRequestDetail) {
	o.mu.Lock()
	defer o.mu.Unlock()
	p := d.PullRequest
	if change := o.items[proto.WorkRef{RepoID: p.RepoID, Kind: proto.WorkKindPullRequest, Number: p.Number}]; change != nil {
		d.Comments = append(d.Comments, change.comments...)
		for _, name := range change.reviewers {
			if !slices.Contains(d.ReviewRequests, name) {
				d.ReviewRequests = append(d.ReviewRequests, name)
			}
		}
	}
}

func (o *sampleOverlay) onIssue(id string, d *proto.IssueDetail) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if change := o.items[proto.WorkRef{RepoID: id, Kind: proto.WorkKindIssue, Number: d.Issue.Number}]; change != nil {
		if change.issue != "" {
			d.Issue.State, d.Issue.StateReason = change.issue, nil
			if change.issue == proto.IssueStateClosed {
				d.Issue.StateReason = new(proto.IssueStateReasonCompleted)
			}
		}
		d.Comments = append(d.Comments, change.comments...)
	}
}

func (o *sampleOverlay) rerun(id string, run uint64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.reruns == nil {
		o.reruns = map[runKey]bool{}
	}
	o.reruns[runKey{id, run}] = true
}

func (o *sampleOverlay) onRuns(runs []proto.CiRun) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i, r := range runs {
		if o.reruns[runKey{r.RepoID, r.ID}] {
			runs[i].State = proto.RunStateQueued
		}
	}
}

func sampleProjectItem(item proto.WorkRef, title, url, status string) proto.ProjectItem {
	kind := "issue"
	if item.Kind == proto.WorkKindPullRequest {
		kind = "pull"
	}
	return proto.ProjectItem{ID: fmt.Sprintf("sample-item-%s-%d", kind, item.Number), Title: title, StatusID: &status, Kind: &item.Kind, RepoID: &item.RepoID, Number: &item.Number, URL: &url}
}

func (o *sampleOverlay) move(id, status string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.moved == nil {
		o.moved = map[string]string{}
	}
	o.moved[id] = status
}

func (o *sampleOverlay) add(item proto.WorkRef, url string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.added = append(o.added, sampleProjectItem(item, fmt.Sprintf("#%d", item.Number), url, "sample-status-0"))
}

func (m *Manager) sampleBoard() proto.ProjectBoard {
	b := proto.ProjectBoard{Title: "Sample project", URL: sampleRoot + "projects/1"}
	for i, name := range []string{"Todo", "In progress", "In review", "Done"} {
		b.Statuses = append(b.Statuses, proto.ProjectStatus{ID: fmt.Sprintf("sample-status-%d", i), Name: name})
	}
	for _, repo := range m.repos.List() {
		if !repo.Available || repo.Path == "" {
			continue
		}
		for _, d := range m.sampleIssues(repo) {
			if d.Issue.Number == 4 || d.Issue.Number == 2 {
				ref := proto.WorkRef{RepoID: repo.ID, Kind: proto.WorkKindIssue, Number: d.Issue.Number}
				b.Items = append(b.Items, sampleProjectItem(ref, d.Issue.Title, d.Issue.URL, b.Statuses[0].ID))
			}
		}
		for i, index := range []int{1, 0, 2} {
			p := samplePulls[index].summary(repo)
			ref := proto.WorkRef{RepoID: repo.ID, Kind: proto.WorkKindPullRequest, Number: p.Number}
			b.Items = append(b.Items, sampleProjectItem(ref, p.Title, p.URL, b.Statuses[i+1].ID))
		}
		break
	}
	o := &m.overlay
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, item := range o.added {
		if !slices.ContainsFunc(b.Items, func(v proto.ProjectItem) bool { return v.ID == item.ID }) {
			b.Items = append(b.Items, item)
		}
	}
	for i, item := range b.Items {
		if status, ok := o.moved[item.ID]; ok {
			b.Items[i].StatusID = &status
		}
	}
	return b
}
