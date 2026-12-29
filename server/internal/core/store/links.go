package store

import (
	"cmp"
	"slices"

	"calin/internal/core"
	"calin/internal/proto"
)

// LinkFilter says which links to read: every field that is set must match (GitHub work spec,
// section 1). The zero value reads every link.
type LinkFilter struct {
	SessionID *string
	RepoID    *string
	Kind      *proto.WorkKind
	Number    *uint32
	// Branch is a pull request's head branch. Issues have none, so it leaves them out.
	Branch *string
}

func matches[T comparable](wanted *T, found T) bool { return wanted == nil || *wanted == found }

func (f *LinkFilter) admits(link *proto.WorkLink) bool {
	return matches(f.SessionID, link.SessionID) && matches(f.RepoID, link.RepoID) &&
		matches(f.Kind, link.Kind) && matches(f.Number, link.Number) &&
		(f.Branch == nil || link.Branch != nil && *link.Branch == *f.Branch)
}

func linkedItem(link *proto.WorkLink) proto.WorkRef {
	return proto.WorkRef{RepoID: link.RepoID, Kind: link.Kind, Number: link.Number}
}

func indexOpened(db *database, event *proto.Event, pull *proto.PullRequest) error {
	var repoID string
	var branch *string
	found, err := db.queryOne("SELECT repo_id, branch FROM session_repos WHERE id = ?1", func(r *row) {
		repoID, branch = r.text(0), r.optionalText(1)
	}, text(pull.SessionRepoID))
	if err != nil || !found {
		return err
	}
	return db.exec(`INSERT INTO work_links (session_id, repo_id, kind, number, url, title, origin, branch, 
         linked_at, seq) VALUES (?1, ?2, 'pull_request', ?3, ?4, ?5, 'opened', ?6, ?7, ?8) 
         ON CONFLICT (session_id, repo_id, kind, number) DO UPDATE SET url = excluded.url, 
         title = excluded.title, origin = 'opened', branch = excluded.branch`,
		text(event.SessionID), text(repoID), integer(pull.Number), text(pull.URL), text(pull.Title),
		optionalText(branch), integer(event.TS), integer(event.Seq))
}

func indexLinked(db *database, event *proto.Event, link *proto.WorkLink) error {
	return db.exec(`INSERT INTO work_links (session_id, repo_id, kind, number, url, title, origin, branch, 
         linked_at, seq) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10) 
         ON CONFLICT (session_id, repo_id, kind, number) DO NOTHING`,
		text(event.SessionID), text(link.RepoID), text(link.Kind), integer(link.Number), text(link.URL),
		text(link.Title), text(link.Origin), optionalText(link.Branch), integer(link.LinkedAt),
		integer(event.Seq))
}

// indexUnlinked removes a link that a `work_linked` event made, and no other.
func indexUnlinked(db *database, event *proto.Event, item *proto.WorkRef) error {
	return db.exec(`DELETE FROM work_links WHERE session_id = ?1 AND repo_id = ?2 AND kind = ?3 
         AND number = ?4 AND origin IN ('branch', 'user')`,
		text(event.SessionID), text(item.RepoID), text(item.Kind), integer(item.Number))
}

// readLinks lists the links the filter admits, oldest first: the projected rows, and the issue
// each session started from.
func readLinks(db *database, filter LinkFilter) ([]proto.WorkLink, error) {
	type found struct {
		link proto.WorkLink
		seq  int64
	}
	type key struct {
		sessionID string
		item      proto.WorkRef
	}
	keyOf := func(link *proto.WorkLink) key { return key{link.SessionID, linkedItem(link)} }

	var all []found
	started, err := startedFrom(db, filter.SessionID)
	if err != nil {
		return nil, err
	}
	origins := make(map[key]bool)
	for _, link := range started {
		if filter.admits(&link) {
			all = append(all, found{link: link})
			origins[keyOf(&link)] = true
		}
	}
	number := optional(filter.Number, integer[uint32])
	err = db.query(`SELECT session_id, repo_id, kind, number, url, title, origin, branch, linked_at, seq 
         FROM work_links WHERE (?1 IS NULL OR session_id = ?1) AND (?2 IS NULL OR repo_id = ?2) 
         AND (?3 IS NULL OR number = ?3)`, func(r *row) bool {
		link := linkFromRow(r)
		// The session's issue is its origin, whatever else linked it too.
		if filter.admits(&link) && !origins[keyOf(&link)] {
			all = append(all, found{link, r.integer(9)})
		}
		return true
	}, optionalText(filter.SessionID), optionalText(filter.RepoID), number)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(all, func(a, b found) int {
		return cmp.Or(cmp.Compare(a.link.LinkedAt, b.link.LinkedAt),
			cmp.Compare(a.link.SessionID, b.link.SessionID), cmp.Compare(a.seq, b.seq))
	})
	links := make([]proto.WorkLink, len(all))
	for i := range all {
		links[i] = all[i].link
	}
	return links, nil
}

func linkFromRow(r *row) proto.WorkLink {
	return proto.WorkLink{
		SessionID: r.text(0),
		RepoID:    r.text(1),
		Kind:      proto.WorkKind(r.text(2)),
		Number:    r.number(3),
		URL:       r.text(4),
		Title:     r.text(5),
		Origin:    proto.LinkOrigin(r.text(6)),
		Branch:    r.optionalText(7),
		LinkedAt:  r.integer(8),
	}
}

// startedFrom is the issue of each session started from one, as a link.
func startedFrom(db *database, sessionID *string) ([]proto.WorkLink, error) {
	type origin struct {
		sessionID, issue string
		createdAt        int64
	}
	origins, err := queryAll(db, `SELECT id, issue, created_at FROM sessions WHERE issue IS NOT NULL 
         AND (?1 IS NULL OR id = ?1)`,
		func(r *row) origin { return origin{r.text(0), r.text(1), r.integer(2)} }, optionalText(sessionID))
	if err != nil {
		return nil, err
	}
	links := make([]proto.WorkLink, len(origins))
	for i, o := range origins {
		issue, err := proto.Unmarshal[proto.IssueRef]([]byte(o.issue))
		if err != nil {
			return nil, core.EncodingFailure(err)
		}
		links[i] = proto.WorkLink{
			SessionID: o.sessionID,
			RepoID:    issue.RepoID,
			Kind:      proto.WorkKindIssue,
			Number:    issue.Number,
			URL:       issue.URL,
			Title:     issue.Title,
			Origin:    proto.LinkOriginStartedFrom,
			LinkedAt:  o.createdAt,
		}
	}
	return links, nil
}

// RecordedPullRequest is a pull request a session of this machine recorded.
type RecordedPullRequest struct {
	SessionID   string
	PullRequest proto.PullRequest
	Branch      *string
}

func recordedPullRequests(db *database, repoID string) ([]RecordedPullRequest, error) {
	return queryAll(db, `SELECT p.session_id, p.session_repo_id, p.number, p.url, p.title, p.state, p.checks, 
         p.review, p.updated_at, r.branch FROM pull_requests p 
         JOIN session_repos r ON r.id = p.session_repo_id WHERE r.repo_id = ?1 
         ORDER BY p.updated_at DESC, p.number DESC`, func(r *row) RecordedPullRequest {
		return RecordedPullRequest{r.text(0), pullRequestAt(r, 1), r.optionalText(9)}
	}, text(repoID))
}

func sessionsOnBranch(db *database, repoID, branch string) ([]string, error) {
	return queryAll(db, `SELECT DISTINCT session_id FROM session_repos WHERE repo_id = ?1 AND branch = ?2 
         ORDER BY session_id`, firstText, text(repoID), text(branch))
}
