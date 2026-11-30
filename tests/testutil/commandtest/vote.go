//go:build testhooks

package commandtest

import (
	"testing"

	"noraegaori/internal/vote"
)

func OpenVote(t *testing.T, kind vote.Kind, target vote.Target) *vote.Session {
	t.Helper()

	session := vote.HookNewVoteSession(GuildID, kind, "", "", VoiceChannelID, 2)
	*session.HookTarget() = target
	if _, claimed := (*vote.HookActiveVotes).HookClaim(session); !claimed {
		t.Fatalf("failed to seed a vote for guild %s", GuildID)
	}
	if !(*vote.HookActiveVotes).HookAttachMessage(session, "open-vote-message", "chan-"+GuildID) {
		t.Fatalf("failed to attach a message for guild %s", GuildID)
	}
	t.Cleanup(func() { (*vote.HookActiveVotes).HookRelease(session) })
	return session
}

func WantVoteCancelled(session *vote.Session) func(t *testing.T, reply map[string]any) {
	return func(t *testing.T, _ map[string]any) {
		t.Helper()

		if _, isLive := (*vote.HookActiveVotes).HookSnapshotOf(GuildID, *session.HookKind()); isLive {
			t.Fatal("the open vote is still live, want it cancelled")
		}
		select {
		case reason := <-*session.HookDone():
			if reason != vote.HookVoteEndCancelled {
				t.Errorf("the vote ended with %v, want %v", reason, vote.HookVoteEndCancelled)
			}
		default:
			t.Errorf("the vote ended with %v, want %v", nil, vote.HookVoteEndCancelled)
		}
	}
}
