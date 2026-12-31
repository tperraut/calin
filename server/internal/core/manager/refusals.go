package manager

import (
	"errors"

	"calin/internal/core"
	"calin/internal/proto"
)

const (
	restartReason = "server restarted"
	// expiredMessage is recorded with a request that nobody answered while it could be answered.
	expiredMessage = "the turn ended before this request was answered"
)

func isRefusal(err error) bool {
	var refused *core.Error
	return errors.As(err, &refused) && refused.IsRefusal()
}

// isClosed is true once the session is over, until the user continues it.
func isClosed(status proto.SessionStatus) bool {
	return status == proto.SessionStatusDone || isCutShort(status)
}

// isOver is true once nothing starts the session's agent but the user, who continues it by hand.
func isOver(session *proto.Session) bool { return session.Archived || isCutShort(session.Status) }

func isCutShort(status proto.SessionStatus) bool {
	return status == proto.SessionStatusFailed || status == proto.SessionStatusCancelled
}

// atRest is true for a session whose agent waits for the next message.
func atRest(status proto.SessionStatus) bool {
	return status == proto.SessionStatusReview || status == proto.SessionStatusDone
}

// refuseRepos refuses unless a repo can join the session: its agent is at work or at rest (the
// semantics in `internal/proto/api.go`).
func refuseRepos(status proto.SessionStatus, archived bool) error {
	switch {
	case archived:
		return archivedError()
	case hasTurn(status) || atRest(status):
		return nil
	}
	return core.Errorf(core.Conflict, "a repo can only be attached while the session is running, waiting, in review or done; it is %s", status)
}

// hasTurn is true while an agent's turn is in progress.
func hasTurn(status proto.SessionStatus) bool {
	return status == proto.SessionStatusRunning || status == proto.SessionStatusWaiting
}

// atWork is true for a session whose agent a restart takes with it.
func atWork(status proto.SessionStatus) bool { return !status.IsSettled() }

func closedError(status proto.SessionStatus) error {
	return core.Errorf(core.Conflict, "the session is %s", status)
}

func noTurn(status proto.SessionStatus) error {
	return core.Errorf(core.Conflict, "there is no turn to interrupt: the session's status is %s", status)
}

func archivedError() error { return conflict("the session is archived: unarchive it first") }

func belowArchivedError() error {
	return conflict("a session above this one is archived: unarchive that one first")
}

// expired closes a request nobody answered in time.
func expired(requestID string) proto.EventBody {
	return &proto.EventPermissionResolved{
		RequestID: requestID,
		Decision:  proto.PermissionDecisionDeny,
		By:        proto.DecisionSourceExpired,
		Message:   new(expiredMessage),
	}
}

// unanswered closes a question the user never answered: the session ended first.
func unanswered(questionID string) proto.EventBody {
	return &proto.EventQuestionAnswered{QuestionID: questionID, By: proto.DecisionSourceExpired}
}
