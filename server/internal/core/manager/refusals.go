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

// notPorted refuses what a later step of the port brings.
func notPorted(what string) error {
	return core.Errorf(core.Conflict, "%s is not ported to the Go server yet", what)
}

// ships is true while the session can be delivered: its agent is done for now, and nothing says
// the work is over (the semantics in `calin-proto/src/api.rs`).
func ships(status proto.SessionStatus) bool {
	return status == proto.SessionStatusReview || status == proto.SessionStatusShipping
}

// isClosed is true once the session is over for good or until the user continues it.
func isClosed(status proto.SessionStatus) bool {
	return status == proto.SessionStatusDone || isCutShort(status)
}

func isCutShort(status proto.SessionStatus) bool {
	return status == proto.SessionStatusFailed || status == proto.SessionStatusCancelled
}

// takesMessages is false only for `done`: a `failed` or `cancelled` session is continued by a
// message (the semantics in `calin-proto/src/api.rs`).
func takesMessages(status proto.SessionStatus) bool { return status != proto.SessionStatusDone }

// takesRepos is true while a repo can join the session: its agent is at work or waits for the next
// message (the semantics in `calin-proto/src/api.rs`).
func takesRepos(status proto.SessionStatus) bool {
	return hasTurn(status) || status == proto.SessionStatusReview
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

func noShipping(status proto.SessionStatus) error {
	return core.Errorf(core.Conflict, "a session can only be shipped while it is in review or shipping; it is %s", status)
}

func noAttaching(status proto.SessionStatus) error {
	return core.Errorf(core.Conflict, "a repo can only be attached while the session is running, waiting or in review; it is %s", status)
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
