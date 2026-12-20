package queue_test

import (
	"slices"
	"strconv"
	"testing"

	"github.com/bwmarrin/discordgo"
	queuecommand "noraegaori/internal/commands/queue"
	"noraegaori/internal/messages"
	"noraegaori/internal/queue"
	"noraegaori/internal/vote"
	"noraegaori/tests/testutil/commandtest"
	"noraegaori/tests/testutil/dbtest"
	"noraegaori/tests/testutil/discordtest"
	"noraegaori/tests/testutil/queuetest"
)

func TestSongIDsAndOwnership(t *testing.T) {
	q := queuetest.QueueOf("a", "b", "a")

	if ids := queuecommand.HookSongIDsOf(q.Songs()); len(ids) != 3 || ids[0] != 1 || ids[2] != 3 {
		t.Errorf("songIDsOf = %v, want 1, 2, 3", ids)
	}

	if queuecommand.HookOwnedBy(q.Songs()[:1], "a") == false {
		t.Error("a caller's own song was not recognised")
	}
	if queuecommand.HookOwnedBy(q.Songs(), "a") == true {
		t.Error("a range containing another user's song was treated as owned")
	}
	if queuecommand.HookOwnedBy(nil, "a") == false {
		t.Error("an empty selection was not treated as owned")
	}
}

func TestRemovableFromDrops(t *testing.T) {
	queued := queuetest.QueueOf("a", "b", "c").Songs()
	q := queue.HookCreateQueue(&queue.HookQueueFields{Songs: queued, Playing: true})

	songs := queuecommand.HookRemovableFrom(q, []int{1, 2, 99})
	if len(songs) != 2 || songs[0].ID() != 1 || songs[1].ID() != 2 {
		t.Errorf("removable = %v, want songs 1 and 2: 99 is gone", songs)
	}

	if songs := queuecommand.HookRemovableFrom(q, []int{99}); len(songs) != 0 {
		t.Errorf("removable = %v, want nothing when every target is gone", songs)
	}

	q = queue.HookCreateQueue(&queue.HookQueueFields{Songs: queued, Loading: true})
	if songs := queuecommand.HookRemovableFrom(q, []int{1, 2}); len(songs) != 2 || songs[0].ID() != 1 || songs[1].ID() != 2 {
		t.Errorf("removable = %v, want songs 1 and 2 while song 1 is loading", songs)
	}

	idle := queuetest.QueueOf("a", "b")
	if songs := queuecommand.HookRemovableFrom(idle, []int{1}); len(songs) != 1 {
		t.Errorf("removable = %v, want the head removable while nothing is playing", songs)
	}

	if songs := queuecommand.HookRemovableFrom(nil, []int{1}); songs != nil {
		t.Errorf("removable = %v, want nothing from a nil queue", songs)
	}
}

func seededRemoveVote(t *testing.T) (int, func() []int) {
	t.Helper()

	fixture := commandtest.NewFixture(t, nil, queuetest.SongsBy(commandtest.OtherID, 2)...)
	target := fixture.Queue.SongAt(1).ID()
	return target, func() []int {
		var results []int
		result := func(removed int) *discordgo.MessageEmbed {
			results = append(results, removed)
			return messages.CreateSuccessEmbed("removed", strconv.Itoa(removed))
		}
		queuecommand.HookApplyRemoveVote(commandtest.GuildID, []int{target}, result)(fixture.Session, &vote.Session{}, vote.Progress{})
		return results
	}
}

func TestRemoveAdminSkipsVote(t *testing.T) {
	fixture := commandtest.NewFixture(t, []string{commandtest.CallerID, commandtest.OtherID, "voter"}, queuetest.SongsBy(commandtest.OtherID, 2)...)
	admin := discordtest.Member(commandtest.GuildID, commandtest.CallerID)
	admin.Permissions = discordgo.PermissionAdministrator

	if err := queuecommand.HandleRemove(fixture.Session, discordtest.SlashInteraction(commandtest.GuildID, "remove", admin, removeOption("2")...)); err != nil {
		t.Fatalf("HandleRemove returned %v, want nil", err)
	}

	commandtest.WantReplyText(t, fixture.Requests(), songRemoved(messages.T(commandtest.GuildID)))
	commandtest.WantTitles("Song 1")(t, nil)
}

func TestRemoveCancelsOverlappingVote(t *testing.T) {
	cases := []struct {
		name          string
		voteSong      int
		isOverlapping bool
	}{
		{name: "an overlapping vote", voteSong: 1, isOverlapping: true},
		{name: "a vote on other songs", voteSong: 2},
	}

	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			fixture := commandtest.NewFixture(t, nil, queuetest.Songs(commandtest.OtherID, commandtest.CallerID, commandtest.OtherID)...)
			target := vote.Target{Scope: vote.ScopeSongs, SongIDs: []int{fixture.Queue.SongAt(testCase.voteSong).ID()}}
			openVote := commandtest.OpenVote(t, vote.KindRemove, target)

			if err := queuecommand.HandleRemove(fixture.Session, discordtest.SlashInteraction(commandtest.GuildID, "remove", discordtest.Member(commandtest.GuildID, commandtest.CallerID), removeOption("2")...)); err != nil {
				t.Fatalf("HandleRemove returned %v, want nil", err)
			}

			if testCase.isOverlapping == true {
				commandtest.WantVoteCancelled(openVote)(t, nil)
				return
			}
			if _, isLive := (*vote.HookActiveVotes).HookSnapshotOf(commandtest.GuildID, vote.KindRemove); isLive == false {
				t.Error("the vote on other songs was cancelled, want it kept")
			}
		})
	}
}

func TestApplyRemoveVote(t *testing.T) {
	t.Run("removes the target", func(t *testing.T) {
		_, apply := seededRemoveVote(t)
		if results := apply(); slices.Equal(results, []int{1}) == false {
			t.Errorf("the result was built for %v removals, want one for 1", results)
		}
		commandtest.WantTitles("Song 1")(t, nil)
	})

	t.Run("leaves the queue alone when the target is already gone", func(t *testing.T) {
		target, apply := seededRemoveVote(t)
		if err := queue.RemoveSongsByIDs(commandtest.GuildID, []int{target}); err != nil {
			t.Fatalf("failed to remove the target early: %v", err)
		}
		queue.InvalidateCache(commandtest.GuildID)

		if results := apply(); len(results) != 0 {
			t.Errorf("a vote on a vanished song reported %v removals", results)
		}
		commandtest.WantTitles("Song 1")(t, nil)
	})

	t.Run("keeps the songs when the removal fails", func(t *testing.T) {
		_, apply := seededRemoveVote(t)
		var results []int
		dbtest.WhileClosed(t, func() { results = apply() })
		if len(results) != 0 {
			t.Errorf("a failed removal reported %v removals", results)
		}
		commandtest.WantTitles("Song 1", "Song 2")(t, nil)
	})
}
