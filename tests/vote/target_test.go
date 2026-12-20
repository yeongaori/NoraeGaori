package vote_test

import (
	"testing"

	"noraegaori/internal/queue"
	"noraegaori/internal/vote"
	"noraegaori/tests/testutil/queuetest"
)

func requestersOf(songs []*queue.Song) []string {
	ids := make([]string, 0, len(songs))
	for _, song := range songs {
		ids = append(ids, song.RequestedByID())
	}
	return ids
}

func TestAffectedSongsScope(t *testing.T) {
	q := queuetest.QueueOf("a", "b", "c", "b")

	current := vote.AffectedSongs(q, &vote.Target{Scope: vote.ScopeCurrentSong})
	if len(current) != 1 || current[0].RequestedByID() != "a" {
		t.Errorf("current-song scope = %v, want the head of the queue", requestersOf(current))
	}

	whole := vote.AffectedSongs(q, &vote.Target{Scope: vote.ScopeWholeQueue})
	if len(whole) != 4 {
		t.Errorf("whole-queue scope covered %d songs, want 4", len(whole))
	}

	picked := vote.AffectedSongs(q, &vote.Target{Scope: vote.ScopeSongs, SongIDs: []int{2, 4}})
	if len(picked) != 2 || picked[0].ID() != 2 || picked[1].ID() != 4 {
		t.Errorf("song scope = %v, want songs 2 and 4", picked)
	}
}

func TestAffectedSongsIgnoresUnknown(t *testing.T) {
	if songs := vote.AffectedSongs(nil, &vote.Target{Scope: vote.ScopeWholeQueue}); songs != nil {
		t.Errorf("a nil queue produced %v, want nothing", songs)
	}

	if songs := vote.AffectedSongs(queuetest.QueueOf(), &vote.Target{Scope: vote.ScopeCurrentSong}); songs != nil {
		t.Errorf("an empty queue produced %v, want nothing", songs)
	}

	songs := vote.AffectedSongs(queuetest.QueueOf("a", "b"), &vote.Target{Scope: vote.ScopeSongs, SongIDs: []int{99}})
	if len(songs) != 0 {
		t.Errorf("an unknown song id matched %v, want nothing", requestersOf(songs))
	}
}

func TestEveryAdderVotedEmptySet(t *testing.T) {
	votes := map[string]struct{}{"a": {}}

	if vote.HookEveryAdderVoted(votes, nil) == true {
		t.Error("an empty adder set counted as unanimous consent")
	}
	if vote.HookEveryAdderVoted(votes, []string{"a"}) == false {
		t.Error("the only requester having voted was not treated as consent")
	}
	if vote.HookEveryAdderVoted(votes, []string{"a", "b"}) == true {
		t.Error("a missing requester still counted as consent")
	}
}

func TestIsAdder(t *testing.T) {
	adders := []string{"a", "b"}

	if vote.HookIsAdder(adders, "b") == false {
		t.Error("a requester was not recognised")
	}
	if vote.HookIsAdder(adders, "c") == true {
		t.Error("a non-requester was recognised as one")
	}
	if vote.HookIsAdder(nil, "a") == true {
		t.Error("an empty set recognised a requester")
	}
}
