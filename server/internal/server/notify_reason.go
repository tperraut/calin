package server

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"unicode/utf8"

	"calin/internal/proto"
)

const (
	// logTail is how many events are read back from the end of a log to find why a session stopped.
	logTail = 512
	// maxLine is the length of a notification's line, in characters.
	maxLine = 160
)

// reason is what the body of a notification says.
func (w *watcher) reason(ctx context.Context, kind proto.PushKind, session *proto.Session) string {
	switch kind {
	case proto.PushKindWaiting:
		return w.waitingReason(ctx, session)
	case proto.PushKindReview:
		return w.reviewSummary(ctx, session)
	case proto.PushKindFailed:
		return w.failureReason(ctx, session)
	case proto.PushKindMerged, proto.PushKindTest:
	}
	return "All pull requests merged."
}

// oneLine is the first line of text that is not blank, cut to maxLine.
func oneLine(text string) string {
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if utf8.RuneCountInString(line) > maxLine {
			return string([]rune(line)[:maxLine-1]) + "…"
		}
		return line
	}
	return ""
}

// events reads the session's log after a sequence number.
func (w *watcher) events(ctx context.Context, id string, after uint64) []*proto.Event {
	read, err := w.store.Subscribe(ctx, id, after)
	if err != nil {
		slog.Warn("could not read the session for a push", "session", id, "error", err)
		return nil
	}
	read.Live.Close()
	return read.Backlog
}

func tailStart(session *proto.Session) uint64 { return session.HeadSeq - min(session.HeadSeq, logTail) }

// waitingReason is what the newest open permission request or question of the session asks.
func (w *watcher) waitingReason(ctx context.Context, session *proto.Session) string {
	open := w.openRequests(ctx, session.ID)
	if len(open) == 0 {
		return "Waiting for you."
	}
	after := tailStart(session)
	asked := newestOpen(w.events(ctx, session.ID, after), open)
	if asked == "" && after > 0 {
		asked = newestOpen(w.events(ctx, session.ID, 0), open)
	}
	if asked == "" {
		return "Waiting for you."
	}
	return asked
}

// openRequests are the ids of the events that ask what the user has not answered.
func (w *watcher) openRequests(ctx context.Context, id string) map[string]bool {
	open := map[string]bool{}
	permissions, err := w.store.OpenPermissions(ctx, &id)
	if err != nil {
		slog.Warn("could not list open permission requests", "error", err)
	}
	for _, request := range permissions {
		open[request.EventID] = true
	}
	questions, err := w.store.OpenQuestions(ctx, &id)
	if err != nil {
		slog.Warn("could not list open questions", "error", err)
	}
	for _, question := range questions {
		open[question.EventID] = true
	}
	return open
}

func newestOpen(events []*proto.Event, open map[string]bool) string {
	for _, event := range slices.Backward(events) {
		if !open[event.ID] {
			continue
		}
		if asked, ok := event.Body.(*proto.EventQuestionAsked); ok {
			return oneLine(asked.Question.Text)
		}
		if wanted, ok := event.Body.(*proto.EventPermissionRequested); ok {
			return "Wants to run: " + oneLine(wanted.Request.Title)
		}
		return ""
	}
	return ""
}

func (w *watcher) failureReason(ctx context.Context, session *proto.Session) string {
	events := w.events(ctx, session.ID, tailStart(session))
	if at := lastStatus(events, proto.SessionStatusFailed); at >= 0 {
		if why := events[at].Body.(*proto.EventSessionStatus).Reason; why != nil && oneLine(*why) != "" {
			return oneLine(*why)
		}
	}
	return "The session failed."
}

// lastStatus is the place of the newest event that gave the session that status, -1 for none.
func lastStatus(events []*proto.Event, status proto.SessionStatus) int {
	for i, event := range slices.Backward(events) {
		if changed, ok := event.Body.(*proto.EventSessionStatus); ok && changed.Status == status {
			return i
		}
	}
	return -1
}

// reviewSummary counts the files changed since the review before this one, when the end of the log
// holds the whole turn.
func (w *watcher) reviewSummary(ctx context.Context, session *proto.Session) string {
	const unknown = "Ready for review."
	after := tailStart(session)
	events := w.events(ctx, session.ID, after)
	end := lastStatus(events, proto.SessionStatusReview)
	if end < 0 {
		return unknown
	}
	start := lastStatus(events[:end], proto.SessionStatusReview) + 1
	if start == 0 && after > 0 {
		return unknown
	}
	files, repos := map[[2]string]bool{}, map[string]bool{}
	for _, event := range events[start:end] {
		if changed, ok := event.Body.(*proto.EventFileChanged); ok && changed.SessionRepoID != nil {
			files[[2]string{*changed.SessionRepoID, changed.Path}] = true
			repos[*changed.SessionRepoID] = true
		}
	}
	if len(files) == 0 {
		return unknown
	}
	return fmt.Sprintf("Finished. %s changed in %s.", counted(len(files), "file"), counted(len(repos), "repo"))
}

func counted(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
