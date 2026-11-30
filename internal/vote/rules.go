package vote

func CancelSuperseded(guildID string, passed Kind, queueEnded bool) {
	switch passed {
	case KindStop:
		activeVotes.cancel(guildID, voteEndSuperseded, KindSkip, KindRemove, KindSkipTo)
	case KindSkip:
		if queueEnded {
			activeVotes.cancel(guildID, voteEndQueueEnded, KindStop, KindRemove, KindSkipTo)
		}
	}
}

func CancelOverlapping(guildID string, kind Kind, target Target) {
	activeVotes.cancelOverlapping(guildID, voteEndCancelled, kind, &target)
}

func CancelSkipVotes(guildID string) {
	activeVotes.cancel(guildID, voteEndCancelled, KindSkip)
	activeVotes.cancelPlayingSongVotes(guildID, voteEndCancelled)
}

func CancelOnPlaybackEnd(guildID string) {
	activeVotes.cancel(guildID, voteEndQueueEnded)
}
