package store

import (
	"slices"

	"calin/internal/proto"
)

const (
	WaitingForPermission = "permission"
	WaitingForAnswer     = "question"
	WaitingAtGate        = "gate"
	WaitingForReset      = "limit"
)

type openWork struct{ question, permission, background, silent bool }

func ownAttention(status proto.SessionStatus, waitReason string, open openWork) proto.Attention {
	switch status {
	case proto.SessionStatusQueued, proto.SessionStatusPreparing:
		return proto.AttentionWorking
	case proto.SessionStatusRunning:
		if open.silent {
			return proto.AttentionSilent
		}
		return proto.AttentionWorking
	case proto.SessionStatusWaiting:
		switch {
		case open.question:
			return proto.AttentionQuestion
		case open.permission:
			return proto.AttentionPermission
		case waitReason == WaitingForReset:
			return proto.AttentionLimit
		case waitReason == WaitingForPermission:
			return proto.AttentionPermission
		}
		return proto.AttentionQuestion
	case proto.SessionStatusReview:
		if open.background {
			return proto.AttentionWorking
		}
		return proto.AttentionReview
	case proto.SessionStatusDone:
		if open.background {
			return proto.AttentionWorking
		}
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
	proto.AttentionQuestion, proto.AttentionPermission, proto.AttentionLimit, proto.AttentionSilent,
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
