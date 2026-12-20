package vote_test

import (
	"testing"

	"noraegaori/internal/vote"
)

func seedVote(t *testing.T, guildID string, kind vote.Kind) *vote.Session {
	t.Helper()

	session := vote.HookCreateSession(guildID, kind, "Vote", "⏭", "voice1", 2)
	if _, claimed := (*vote.HookActiveVotes).HookClaim(session); claimed == false {
		t.Fatalf("failed to seed a %v vote for guild %s", kind, guildID)
	}
	t.Cleanup(func() { (*vote.HookActiveVotes).HookRelease(session) })
	return session
}

func endReasonOf(t *testing.T, session *vote.Session) (vote.HookEndReason, bool) {
	t.Helper()

	select {
	case reason := <-*session.HookDone():
		return reason, true
	default:
		return vote.HookEndExpired, false
	}
}

func TestCancelSupersededStopVote(t *testing.T) {
	skip := seedVote(t, "rules-stop", vote.KindSkip)

	vote.CancelSuperseded("rules-stop", vote.KindStop, false)

	reason, ended := endReasonOf(t, skip)
	if ended == false || reason != vote.HookEndSuperseded {
		t.Errorf("skip vote ended=%v reason=%v, want endSuperseded", ended, reason)
	}
}

func TestCancelSupersededSkipVote(t *testing.T) {
	stop := seedVote(t, "rules-skip-alive", vote.KindStop)

	vote.CancelSuperseded("rules-skip-alive", vote.KindSkip, false)

	if _, ended := endReasonOf(t, stop); ended == true {
		t.Error("a skip that left songs in the queue ended the stop vote")
	}

	drained := seedVote(t, "rules-skip-drained", vote.KindStop)

	vote.CancelSuperseded("rules-skip-drained", vote.KindSkip, true)

	reason, ended := endReasonOf(t, drained)
	if ended == false || reason != vote.HookEndQueueEnded {
		t.Errorf("stop vote ended=%v reason=%v, want endQueueEnded", ended, reason)
	}
}

func TestCancelSupersededSkipToVote(t *testing.T) {
	stopped := seedVote(t, "rules-skipto-stop", vote.KindSkipTo)

	vote.CancelSuperseded("rules-skipto-stop", vote.KindStop, false)

	reason, ended := endReasonOf(t, stopped)
	if ended == false || reason != vote.HookEndSuperseded {
		t.Errorf("skipto vote ended=%v reason=%v, want %v", ended, reason, vote.HookEndSuperseded)
	}

	drained := seedVote(t, "rules-skipto-drained", vote.KindSkipTo)

	vote.CancelSuperseded("rules-skipto-drained", vote.KindSkip, true)

	reason, ended = endReasonOf(t, drained)
	if ended == false || reason != vote.HookEndQueueEnded {
		t.Errorf("skipto vote ended=%v reason=%v, want %v", ended, reason, vote.HookEndQueueEnded)
	}
}

func TestCancelSkipVotesKeepsStop(t *testing.T) {
	skip := seedVote(t, "rules-new-song", vote.KindSkip)
	stop := seedVote(t, "rules-new-song", vote.KindStop)

	vote.CancelSkipVotes("rules-new-song")

	reason, ended := endReasonOf(t, skip)
	if ended == false || reason != vote.HookEndCancelled {
		t.Errorf("skip vote ended=%v reason=%v, want endCancelled", ended, reason)
	}
	if _, ended := endReasonOf(t, stop); ended == true {
		t.Error("cancelling skip votes ended the stop vote")
	}
}

func TestCancelOnPlaybackEnd(t *testing.T) {
	skip := seedVote(t, "rules-playback", vote.KindSkip)
	stop := seedVote(t, "rules-playback", vote.KindStop)

	vote.CancelOnPlaybackEnd("rules-playback")

	for _, session := range []*vote.Session{skip, stop} {
		reason, ended := endReasonOf(t, session)
		if ended == false || reason != vote.HookEndQueueEnded {
			t.Errorf("%v vote ended=%v reason=%v, want endQueueEnded", *session.HookKind(), ended, reason)
		}
	}
}

func TestEndDescriptionReasons(t *testing.T) {
	cases := []struct {
		reason vote.HookEndReason
		want   string
	}{
		{vote.HookEndExpired, "The vote has expired."},
		{vote.HookEndCancelled, "The vote has been cancelled."},
		{vote.HookEndSuperseded, "The stop vote passed, so this vote has ended."},
		{vote.HookEndQueueEnded, "The queue is empty, so this vote has ended."},
	}

	for i := range cases {
		testCase := &cases[i]
		if got := vote.HookEndDescription("", testCase.reason); got != testCase.want {
			t.Errorf("endDescription(%v) = %q, want %q", testCase.reason, got, testCase.want)
		}
	}
}
