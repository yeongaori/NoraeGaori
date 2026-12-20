package vote

func CancelSuperseded(guildID string, passed Kind, queueEnded bool) {
	switch passed {
	case KindStop:
		activeVotes.cancel(guildID, endSuperseded, KindSkip, KindRemove, KindSkipTo)
	case KindSkip:
		if queueEnded == true {
			activeVotes.cancel(guildID, endQueueEnded, KindStop, KindRemove, KindSkipTo)
		}
	}
}

func CancelOverlapping(guildID string, kind Kind, target Target) {
	activeVotes.cancelOverlapping(guildID, endCancelled, kind, &target)
}

func CancelSkipVotes(guildID string) {
	activeVotes.cancel(guildID, endCancelled, KindSkip)
	activeVotes.cancelPlayingSongVotes(guildID, endCancelled)
}

func CancelOnPlaybackEnd(guildID string) {
	activeVotes.cancel(guildID, endQueueEnded)
}
