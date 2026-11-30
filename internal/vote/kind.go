package vote

import "noraegaori/internal/messages"

type Kind int

const (
	KindSkip Kind = iota
	KindStop
	KindRemove
	KindSkipTo
)

var allVoteKinds = []Kind{KindSkip, KindStop, KindRemove, KindSkipTo}

type endReason int

const (
	endExpired endReason = iota
	endCancelled
	endSuperseded
	endQueueEnded
	endPassed
)

func endDescription(guildID string, reason endReason) string {
	t := messages.T(guildID)

	switch reason {
	case endExpired:
		return t.Votes.Expired
	case endSuperseded:
		return t.Votes.Superseded
	case endQueueEnded:
		return t.Votes.QueueEnded
	default:
		return t.Votes.Cancelled
	}
}
