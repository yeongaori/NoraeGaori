//go:build testhooks

package commandtest

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"noraegaori/internal/vote"
	"noraegaori/tests/testutil/discordtest"
)

func OpenVote(t *testing.T, kind vote.Kind, target vote.Target) *vote.Session {
	t.Helper()

	session := vote.HookCreateSession(GuildID, kind, "", "", VoiceChannelID, 2)
	*session.HookTarget() = target
	if _, claimed := (*vote.HookActiveVotes).HookClaim(session); claimed == false {
		t.Fatalf("failed to seed a vote for guild %s", GuildID)
	}
	if (*vote.HookActiveVotes).HookAttachMessage(session, "open-vote-message", "chan-"+GuildID) == false {
		t.Fatalf("failed to attach a message for guild %s", GuildID)
	}
	t.Cleanup(func() { (*vote.HookActiveVotes).HookRelease(session) })
	return session
}

func WaitVoteCleared(t *testing.T, requests func() []discordtest.Request) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for {
		sent := requests()
		for i := range sent {
			if sent[i].Method == http.MethodDelete && strings.Contains(sent[i].Path, "/reactions") == true {
				return
			}
		}
		if time.Now().After(deadline) == true {
			t.Fatal("the vote's reactions were never cleared")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func WantVoteCancelled(session *vote.Session) func(t *testing.T, reply map[string]any) {
	return func(t *testing.T, _ map[string]any) {
		t.Helper()

		if _, isLive := (*vote.HookActiveVotes).HookSnapshotOf(GuildID, *session.HookKind()); isLive == true {
			t.Fatal("the open vote is still live, want it cancelled")
		}
		select {
		case reason := <-*session.HookDone():
			if reason != vote.HookEndCancelled {
				t.Errorf("the vote ended with %v, want %v", reason, vote.HookEndCancelled)
			}
		default:
			t.Errorf("the vote ended with %v, want %v", nil, vote.HookEndCancelled)
		}
	}
}
