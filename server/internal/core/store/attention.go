package store

import (
	"slices"

	"calin/internal/proto"
)

const (
	waitingForPermission = "permission"
	waitingForAnswer     = "question"
	waitingAtGate        = "gate"
	waitingForReset      = "limit"
)

type openWork struct{ question, permission, background bool }

func ownAttention(status proto.SessionStatus, waitReason string, open openWork) proto.Attention {
	switch status {
	case proto.SessionStatusQueued, proto.SessionStatusPreparing, proto.SessionStatusRunning:
		return proto.AttentionWorking
	case proto.SessionStatusWaiting:
		switch {
		case open.question:
			return proto.AttentionQuestion
		case open.permission:
			return proto.AttentionPermission
		case waitReason == waitingForReset:
			return proto.AttentionLimit
		case waitReason == waitingForPermission:
			return proto.AttentionPermission
		}
		return proto.AttentionQuestion
	case proto.SessionStatusReview:
		if open.background {
			return proto.AttentionWorking
		}
		return proto.AttentionReview
	case proto.SessionStatusShipping:
		return proto.AttentionReview
	case proto.SessionStatusDone:
		return proto.AttentionDone
	case proto.SessionStatusFailed:
		return proto.AttentionError
	case proto.SessionStatusCancelled:
		return proto.AttentionStopped
	}
	return proto.AttentionWorking
}

// waitsByUrgency are the attentions that ask for the user, most urgent first.
var waitsByUrgency = []proto.Attention{
	proto.AttentionQuestion, proto.AttentionPermission, proto.AttentionLimit,
}

func teamAttention(root proto.Attention, children []proto.Attention) proto.Attention {
	for _, wait := range waitsByUrgency {
		if root == wait || slices.Contains(children, wait) {
			return wait
		}
	}
	if root != proto.AttentionError && slices.Contains(children, proto.AttentionWorking) {
		return proto.AttentionWorking
	}
	return root
}
