package queue_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
	queuecommand "noraegaori/internal/commands/queue"
	"noraegaori/internal/messages"
	"noraegaori/internal/queue"
	"noraegaori/internal/vote"
	"noraegaori/tests/testutil"
	"noraegaori/tests/testutil/commandtest"
	"noraegaori/tests/testutil/discordtest"
	"noraegaori/tests/testutil/queuetest"
)

func TestSkipToUsesCheckedSong(t *testing.T) {
	caller := commandtest.CallerID
	fixture := commandtest.NewFixture(t, []string{caller}, queuetest.SongsBy(caller, 5)...)
	advanceQueueBehindCache(t)

	_ = queuecommand.HandleSkipTo(fixture.Session,
		discordtest.SlashInteraction(commandtest.GuildID, "skipto", discordtest.Member(commandtest.GuildID, caller), skipToOption(4)...))

	commandtest.WantTitles("Song 4", "Song 5")(t, nil)
}

func TestSkipToRefusesNewCurrentSong(t *testing.T) {
	caller := commandtest.CallerID
	fixture := commandtest.NewFixture(t, []string{caller}, queuetest.SongsBy(caller, 3)...)
	advanceQueueBehindCache(t)

	_ = queuecommand.HandleSkipTo(fixture.Session,
		discordtest.SlashInteraction(commandtest.GuildID, "skipto", discordtest.Member(commandtest.GuildID, caller), skipToOption(2)...))

	commandtest.WantReplyText(t, fixture.Requests(), messages.T(commandtest.GuildID).Queue.SkipToCurrent)
	commandtest.WantTitles("Song 2", "Song 3")(t, nil)
}

func TestSkipToVote(t *testing.T) {
	caller, other := commandtest.CallerID, commandtest.OtherID
	voteTitle := func(locale *messages.Locale) string { return locale.Titles.SkipToVote }
	skipped := func(locale *messages.Locale) string { return locale.Queue.SkipToCompleteTitle }

	cases := []struct {
		name        string
		songs       []*queue.Song
		isAdmin     bool
		isPlaying   bool
		hasVote     bool
		hasOpenVote bool
		wantText    func(locale *messages.Locale) string
		wantTitles  []string
	}{
		{name: "a vote with other listeners", songs: queuetest.SongsBy(other, 3), hasVote: true, wantText: voteTitle, wantTitles: []string{"Song 1", "Song 2", "Song 3"}},
		{name: "an admin", songs: queuetest.SongsBy(other, 3), isAdmin: true, wantText: skipped, wantTitles: []string{"Song 3"}},
		{name: "an admin ends the open vote", songs: queuetest.SongsBy(other, 3), isAdmin: true, hasOpenVote: true, wantText: skipped, wantTitles: []string{"Song 3"}},
		{name: "a caller who added every skipped song", songs: queuetest.Songs(caller, caller, other), hasVote: true, wantText: skipped, wantTitles: []string{"Song 3"}},
		{name: "a skip over another user's playing song", songs: queuetest.Songs(other, caller, other), hasVote: true, wantText: voteTitle, wantTitles: []string{"Song 1", "Song 2", "Song 3"}},
		{name: "a new song cancels the vote", songs: queuetest.SongsBy(other, 3), isPlaying: true, hasVote: true, wantText: voteTitle, wantTitles: []string{"Song 1", "Song 2", "Song 3"}},
	}

	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			fixture := commandtest.NewFixture(t, []string{caller, other, "voter"}, testCase.songs...)
			if testCase.isPlaying == true {
				commandtest.Playing(t)
			}
			member := discordtest.Member(commandtest.GuildID, caller)
			if testCase.isAdmin == true {
				member.Permissions = discordgo.PermissionAdministrator
			}
			var openVote *vote.Session
			if testCase.hasOpenVote == true {
				openVote = commandtest.OpenVote(t, vote.KindSkipTo, vote.Target{Scope: vote.ScopeSongs, SongIDs: []int{fixture.Queue.SongAt(0).ID()}})
			}

			if err := queuecommand.HandleSkipTo(fixture.Session, discordtest.SlashInteraction(commandtest.GuildID, "skipto", member, skipToOption(3)...)); err != nil {
				t.Fatalf("HandleSkipTo returned %v, want nil", err)
			}

			commandtest.WantEditText(t, fixture.Requests(), testCase.wantText(messages.T(commandtest.GuildID)))
			commandtest.WantTitles(testCase.wantTitles...)(t, nil)

			if testCase.hasOpenVote == true {
				commandtest.WantVoteCancelled(openVote)(t, nil)
			}
			if testCase.isPlaying == true {
				vote.CancelSkipVotes(commandtest.GuildID)
				if _, isLive := (*vote.HookActiveVotes).HookSnapshotOf(commandtest.GuildID, vote.KindSkipTo); isLive == true {
					t.Error("the skipto vote outlived a new song")
				}
			}
			if testCase.hasVote == true {
				vote.CancelOnPlaybackEnd(commandtest.GuildID)
				commandtest.WaitVoteCleared(t, fixture.Requests)
			}
		})
	}
}

func TestApplySkipToVote(t *testing.T) {
	cases := []struct {
		name       string
		target     int
		isPlaying  bool
		removed    int
		wantText   func(locale *messages.Locale) string
		wantTitles []string
	}{
		{"the target left the queue", 2, false, 2, func(locale *messages.Locale) string { return locale.Queue.SkipToTargetGone }, []string{"Song 1", "Song 2"}},
		{"the target is now playing", 1, true, 0, func(locale *messages.Locale) string { return locale.Queue.SkipToCurrent }, []string{"Song 2", "Song 3"}},
	}

	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			fixture := commandtest.NewFixture(t, nil, queuetest.SongsBy(commandtest.OtherID, 3)...)
			target := fixture.Queue.SongAt(testCase.target)
			if testCase.isPlaying == true {
				commandtest.Playing(t)
			}
			if err := queue.RemoveSongsByIDs(commandtest.GuildID, []int{fixture.Queue.SongAt(testCase.removed).ID()}); err != nil {
				t.Fatalf("failed to update the queue state: %v", err)
			}
			queue.InvalidateCache(commandtest.GuildID)
			var shown string
			testutil.Swap(t, vote.HookEditVoteMessage, func(_ *discordgo.Session, _, _ string, embed *discordgo.MessageEmbed) { shown = embed.Description })

			queuecommand.HookApplySkipToVote(commandtest.GuildID, target)(fixture.Session, &vote.Session{}, vote.Progress{})

			if want := testCase.wantText(messages.T(commandtest.GuildID)); strings.Contains(shown, want) == false {
				t.Errorf("the reply %q does not contain %q", shown, want)
			}
			commandtest.WantTitles(testCase.wantTitles...)(t, nil)
		})
	}
}

func TestSkipTo(t *testing.T) {
	inVoice := []string{commandtest.CallerID}
	outOfRange := func(locale *messages.Locale) string { return fmt.Sprintf(locale.Queue.EnterValidRange, 3) }
	unchanged := commandtest.WantTitles("Song 1", "Song 2", "Song 3")

	commandtest.Run(t, "skipto", queuecommand.HandleSkipTo, []commandtest.Case{
		{
			Name:       "a missing position",
			VoiceUsers: inVoice,
			WantText:   func(locale *messages.Locale) string { return locale.Queue.SkipToEnterPosition },
		},
		{
			Name:     "a caller outside voice",
			Songs:    queuetest.SongsBy(commandtest.CallerID, 3),
			Options:  skipToOption(2),
			WantText: func(locale *messages.Locale) string { return locale.Music.EnterVoiceChannel },
			Check:    unchanged,
		},
		{
			Name:       "an empty queue",
			VoiceUsers: inVoice,
			Options:    skipToOption(2),
			WantText:   emptyQueueText,
		},
		{
			Name:       "position zero",
			Songs:      queuetest.SongsBy(commandtest.CallerID, 3),
			VoiceUsers: inVoice,
			Options:    skipToOption(0),
			WantText:   outOfRange,
			Check:      unchanged,
		},
		{
			Name:       "the position just past the queue",
			Songs:      queuetest.SongsBy(commandtest.CallerID, 3),
			VoiceUsers: inVoice,
			Options:    skipToOption(4),
			WantText:   outOfRange,
			Check:      unchanged,
		},
		{
			Name:       "the current song",
			Songs:      queuetest.SongsBy(commandtest.CallerID, 3),
			VoiceUsers: inVoice,
			Options:    skipToOption(1),
			WantText:   func(locale *messages.Locale) string { return locale.Queue.SkipToCurrent },
			Check:      unchanged,
		},
		{
			Name:       "the last song",
			Songs:      queuetest.SongsBy(commandtest.CallerID, 3),
			VoiceUsers: inVoice,
			Options:    skipToOption(3),
			WantText:   func(locale *messages.Locale) string { return fmt.Sprintf(locale.Queue.SkipToSongsCount, 2) },
			Check: func(t *testing.T, reply map[string]any) {
				commandtest.ReplyContains("Song 3")(t, reply)
				commandtest.WantTitles("Song 3")(t, reply)
			},
		},
	})
}
