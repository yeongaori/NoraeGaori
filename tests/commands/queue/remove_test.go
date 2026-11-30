package queue_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
	queuecommand "noraegaori/internal/commands/queue"
	"noraegaori/internal/messages"
	"noraegaori/internal/queue"
	"noraegaori/internal/vote"
	"noraegaori/tests/testutil/commandtest"
	"noraegaori/tests/testutil/discordtest"
	"noraegaori/tests/testutil/precachetest"
	"noraegaori/tests/testutil/queuetest"
)

const (
	targetUserID = "12345678901234567"
	stubUsername = "fetched-user"
)

func songRemoved(locale *messages.Locale) string {
	return fmt.Sprintf(locale.Queue.SongRemoved, "Song 2")
}

func missingUser(r *http.Request) int {
	if strings.Contains(r.URL.Path, "/users/") {
		return http.StatusNotFound
	}
	return http.StatusOK
}

func longTitledSongs(count int, requesterID string) []*queue.Song {
	songs := make([]*queue.Song, 0, count)
	for index := range count {
		songs = append(songs, queuetest.Song(fmt.Sprintf("%s%d", strings.Repeat("Long title ", 20), index+1), requesterID))
	}
	return songs
}

func TestRemove(t *testing.T) {
	nextCache := precachetest.Track(commandtest.GuildID)
	laterCache := precachetest.Track(commandtest.GuildID)

	commandtest.Run(t, "remove", queuecommand.HandleRemove, slices.Concat(
		removeAllCases(),
		removeUserCases(),
		removeUserPlayingCases(),
		rangeInputCases(),
		rangeQueueCases(),
		positionInputCases(),
		positionQueueCases(),
		removePreCacheCases(nextCache, laterCache),
	))
}

func removeAllCases() []commandtest.Case {
	caller, other := commandtest.CallerID, commandtest.OtherID

	return []commandtest.Case{
		{
			Name:     "all with none of the caller's songs",
			Songs:    queuetest.Songs(other, other),
			Options:  removeOption("all"),
			WantText: func(locale *messages.Locale) string { return locale.Queue.NoUserSongs },
			Check:    commandtest.WantTitles("Song 1", "Song 2"),
		},
		{
			Name:     "all with only the playing song",
			Songs:    queuetest.Songs(caller),
			Options:  removeOption("ALL"),
			Prepare:  commandtest.Playing,
			WantText: func(*messages.Locale) string { return "1 songs by caller have been removed." },
			Check:    commandtest.WantTitles(),
		},
		{
			Name:     "all of the caller's songs",
			Songs:    queuetest.Songs(caller, other, caller),
			Options:  removeOption("all"),
			WantText: func(*messages.Locale) string { return "2 songs by caller have been removed." },
			Check:    commandtest.WantTitles("Song 2"),
		},
		{
			Name:     "all of the caller's songs while one plays",
			Songs:    queuetest.SongsBy(caller, 2),
			Options:  removeOption("all"),
			Prepare:  commandtest.Playing,
			WantText: func(*messages.Locale) string { return "2 songs by caller have been removed." },
			Check:    commandtest.WantTitles(),
		},
		{
			Name:     "all of the caller's songs while one loads",
			Songs:    queuetest.SongsBy(caller, 2),
			Options:  removeOption("all"),
			Prepare:  commandtest.Loading,
			WantText: func(*messages.Locale) string { return "2 songs by caller have been removed." },
			Check:    commandtest.WantTitles(),
		},
	}
}

func removedFromTarget(count int) func(locale *messages.Locale) string {
	return func(locale *messages.Locale) string {
		return fmt.Sprintf(locale.Admin.DeleteCompleteDesc, stubUsername, count)
	}
}

func removeUserCases() []commandtest.Case {
	caller := commandtest.CallerID
	mention := "<@" + targetUserID + ">"

	return []commandtest.Case{
		{
			Name:     "a user with a single queued song",
			Songs:    queuetest.Songs(targetUserID),
			IsAdmin:  true,
			Options:  removeOption(targetUserID),
			WantText: removedFromTarget(1),
			Check:    commandtest.WantTitles(),
		},
		{
			Name:          "a user Discord cannot find",
			Songs:         queuetest.Songs(caller, targetUserID),
			IsAdmin:       true,
			Options:       removeOption(targetUserID),
			DiscordStatus: missingUser,
			WantText:      func(locale *messages.Locale) string { return locale.Admin.UserNotFound },
			Check:         commandtest.WantTitles("Song 1", "Song 2"),
		},
		{
			Name:     "a user with no songs",
			Songs:    queuetest.SongsBy(caller, 2),
			IsAdmin:  true,
			Options:  removeOption(mention),
			WantText: func(locale *messages.Locale) string { return fmt.Sprintf(locale.Admin.UserNoSongs, stubUsername) },
			Check:    commandtest.WantTitles("Song 1", "Song 2"),
		},
		{
			Name:     "a user's songs among others",
			Songs:    queuetest.Songs(caller, targetUserID, targetUserID),
			IsAdmin:  true,
			Options:  removeOption(mention),
			WantText: removedFromTarget(2),
			Check:    commandtest.WantTitles("Song 1"),
		},
		{
			Name:     "another user's mention by a member",
			Songs:    queuetest.Songs(caller, targetUserID),
			Options:  removeOption(mention),
			WantText: func(locale *messages.Locale) string { return locale.Errors.AdminOnly },
			Check:    commandtest.WantTitles("Song 1", "Song 2"),
		},
	}
}

func removeUserPlayingCases() []commandtest.Case {
	mention := "<@" + targetUserID + ">"

	return []commandtest.Case{
		{
			Name:     "a user whose only song is playing",
			Songs:    queuetest.Songs(targetUserID),
			IsAdmin:  true,
			Options:  removeOption("<@!" + targetUserID + ">"),
			Prepare:  commandtest.Playing,
			WantText: removedFromTarget(1),
			Check:    commandtest.WantTitles(),
		},
		{
			Name:     "a user's songs while one of them plays",
			Songs:    queuetest.Songs(targetUserID, targetUserID),
			IsAdmin:  true,
			Options:  removeOption(mention),
			Prepare:  commandtest.Playing,
			WantText: removedFromTarget(2),
			Check:    commandtest.WantTitles(),
		},
		{
			Name:     "a user's songs while one of them loads",
			Songs:    queuetest.Songs(targetUserID, targetUserID),
			IsAdmin:  true,
			Options:  removeOption(mention),
			Prepare:  commandtest.Loading,
			WantText: removedFromTarget(2),
			Check:    commandtest.WantTitles(),
		},
	}
}

func TestRemoveOwnMention(t *testing.T) {
	fixture := commandtest.NewFixture(t, nil, queuetest.Songs(targetUserID, commandtest.OtherID, targetUserID)...)
	ic := discordtest.SlashInteraction(commandtest.GuildID, "remove", discordtest.Member(commandtest.GuildID, targetUserID), removeOption("<@"+targetUserID+">")...)

	if err := queuecommand.HandleRemove(fixture.Session, ic); err != nil {
		t.Fatalf("HandleRemove returned %v, want nil", err)
	}

	commandtest.WantReplyText(t, fixture.Requests(), fmt.Sprintf(messages.T(commandtest.GuildID).Queue.SongsRemovedAll, targetUserID, 2))
	commandtest.WantTitles("Song 2")(t, nil)
}

func TestRemoveUserSplitsSummary(t *testing.T) {
	songs := append(queuetest.Songs(commandtest.CallerID), longTitledSongs(30, targetUserID)...)
	fixture := commandtest.NewFixture(t, nil, songs...)
	admin := discordtest.Member(commandtest.GuildID, commandtest.CallerID)
	admin.Permissions = discordgo.PermissionAdministrator
	ic := discordtest.SlashInteraction(commandtest.GuildID, "remove", admin, removeOption(targetUserID)...)

	if err := queuecommand.HandleRemove(fixture.Session, ic); err != nil {
		t.Fatalf("HandleRemove returned %v, want nil", err)
	}

	var sent []discordtest.Request
	for _, request := range fixture.Requests() {
		if strings.Contains(request.Path, "/webhooks/") && (request.Method == http.MethodPost || request.Method == http.MethodPatch) {
			sent = append(sent, request)
		}
	}
	if len(sent) < 2 {
		t.Fatalf("sent %d messages, want the summary split over several", len(sent))
	}
	var summary strings.Builder
	for index := range sent {
		description, _ := discordtest.ReplyEmbed(t, &sent[index])["description"].(string)
		if length := len([]rune(description)); length > 4096 {
			t.Errorf("message %d carries %d characters, over the embed limit", index, length)
		}
		summary.WriteString(description)
		summary.WriteByte('\n')
	}
	for _, song := range longTitledSongs(30, targetUserID) {
		if count := strings.Count(summary.String(), "["+song.Title+"]"); count != 1 {
			t.Errorf("%q is listed %d times, want once", song.Title, count)
		}
	}
	if titles := commandtest.QueueTitles(t); len(titles) != 1 || titles[0] != "Song 1" {
		t.Errorf("queue = %v, want only the caller's song", titles)
	}
}

func TestRemoveVoteEndsWithPlayingSong(t *testing.T) {
	cases := []struct {
		name          string
		position      string
		isPlayingSong bool
	}{
		{name: "a vote on the playing song", position: "1", isPlayingSong: true},
		{name: "a vote on a queued song", position: "2"},
	}

	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			fixture := commandtest.NewFixture(t, []string{commandtest.CallerID, commandtest.OtherID, "voter"}, queuetest.SongsBy(commandtest.OtherID, 2)...)
			commandtest.Playing(t)
			ic := discordtest.SlashInteraction(commandtest.GuildID, "remove", discordtest.Member(commandtest.GuildID, commandtest.CallerID), removeOption(testCase.position)...)

			if err := queuecommand.HandleRemove(fixture.Session, ic); err != nil {
				t.Fatalf("HandleRemove returned %v, want nil", err)
			}
			var edits []discordtest.Request
			for _, request := range fixture.Requests() {
				if request.Method == http.MethodPatch {
					edits = append(edits, request)
				}
			}
			commandtest.WantReplyText(t, edits, messages.T(commandtest.GuildID).Titles.RemoveVote)
			vote.CancelSkipVotes(commandtest.GuildID)

			_, isLive := (*vote.HookActiveVotes).HookSnapshotOf(commandtest.GuildID, vote.KindRemove)
			if testCase.isPlayingSong && isLive {
				t.Error("the remove vote on the playing song outlived a new song")
			}
			if !testCase.isPlayingSong && !isLive {
				t.Error("the remove vote on a queued song was cancelled by a new song")
			}
			vote.CancelOnPlaybackEnd(commandtest.GuildID)
			commandtest.WaitVoteCleared(t, fixture.Requests)
		})
	}
}

func rangeInputCases() []commandtest.Case {
	caller := commandtest.CallerID
	invalidRange := func(locale *messages.Locale) string { return locale.Queue.InvalidRange }

	return []commandtest.Case{
		{
			Name:     "a range with too many parts",
			Songs:    queuetest.SongsBy(caller, 3),
			Options:  removeOption("1-2-3"),
			WantText: invalidRange,
		},
		{
			Name:     "a range that is not a number",
			Songs:    queuetest.SongsBy(caller, 3),
			Options:  removeOption("a-b"),
			WantText: invalidRange,
		},
		{
			Name:     "a backwards range",
			Songs:    queuetest.SongsBy(caller, 3),
			Options:  removeOption("3-1"),
			WantText: invalidRange,
		},
		{
			Name:     "a range from zero",
			Songs:    queuetest.SongsBy(caller, 3),
			Options:  removeOption("0-2"),
			WantText: invalidRange,
			Check:    commandtest.WantTitles("Song 1", "Song 2", "Song 3"),
		},
		{
			Name:     "a range starting past the end",
			Songs:    queuetest.SongsBy(caller, 3),
			Options:  removeOption("4-5"),
			WantText: invalidRange,
			Check:    commandtest.WantTitles("Song 1", "Song 2", "Song 3"),
		},
	}
}

func rangeQueueCases() []commandtest.Case {
	caller, other := commandtest.CallerID, commandtest.OtherID
	inVoice := []string{caller}
	rangeRemoved := func(locale *messages.Locale) string { return fmt.Sprintf(locale.Queue.RangeRemoved, 2, 2, 3) }

	return []commandtest.Case{
		{
			Name:     "a spaced range from the idle head",
			Songs:    queuetest.SongsBy(caller, 3),
			Options:  removeOption(" 1 - 2 "),
			WantText: func(locale *messages.Locale) string { return fmt.Sprintf(locale.Queue.RangeRemoved, 2, 1, 2) },
			Check:    commandtest.WantTitles("Song 3"),
		},
		{
			Name:     "a range over the playing song",
			Songs:    queuetest.SongsBy(caller, 2),
			Options:  removeOption("1-2"),
			Prepare:  commandtest.Playing,
			WantText: func(locale *messages.Locale) string { return fmt.Sprintf(locale.Queue.RangeRemoved, 2, 1, 2) },
			Check:    commandtest.WantTitles(),
		},
		{
			Name:     "a range of only the last song",
			Songs:    queuetest.SongsBy(caller, 3),
			Options:  removeOption("3-3"),
			WantText: func(locale *messages.Locale) string { return fmt.Sprintf(locale.Queue.RangeRemoved, 1, 3, 3) },
			Check:    commandtest.WantTitles("Song 1", "Song 2"),
		},
		{
			Name:     "an owned range past the end",
			Songs:    queuetest.SongsBy(caller, 3),
			Options:  removeOption("2-9"),
			WantText: rangeRemoved,
			Check:    commandtest.WantTitles("Song 1"),
		},
		{
			Name:       "a range with another user's song",
			Songs:      queuetest.Songs(caller, other, caller),
			VoiceUsers: inVoice,
			Options:    removeOption("2-3"),
			WantText:   rangeRemoved,
			Check:      commandtest.WantTitles("Song 1"),
		},
	}
}

func positionInputCases() []commandtest.Case {
	caller := commandtest.CallerID

	return []commandtest.Case{
		{
			Name:     "a missing position",
			WantText: func(locale *messages.Locale) string { return locale.Queue.EnterPosition },
		},
		{
			Name:     "an empty queue",
			Options:  removeOption("1"),
			WantText: emptyQueueText,
		},
		{
			Name:     "a position that is not a number",
			Songs:    queuetest.SongsBy(caller, 2),
			Options:  removeOption("x"),
			WantText: func(locale *messages.Locale) string { return fmt.Sprintf(locale.Queue.EnterValidRange, 2) },
		},
		{
			Name:     "position zero",
			Songs:    queuetest.SongsBy(caller, 2),
			Options:  removeOption("0"),
			WantText: func(locale *messages.Locale) string { return fmt.Sprintf(locale.Queue.EnterValidRange, 2) },
			Check:    commandtest.WantTitles("Song 1", "Song 2"),
		},
		{
			Name:     "the position just past the queue",
			Songs:    queuetest.SongsBy(caller, 2),
			Options:  removeOption("3"),
			WantText: func(locale *messages.Locale) string { return fmt.Sprintf(locale.Queue.EnterValidRange, 2) },
			Check:    commandtest.WantTitles("Song 1", "Song 2"),
		},
	}
}

func positionQueueCases() []commandtest.Case {
	caller, other := commandtest.CallerID, commandtest.OtherID
	inVoice := []string{caller}
	prepareLeave, wantLeft := commandtest.AutoLeave(true)

	return []commandtest.Case{
		{
			Name:     "the last song",
			Songs:    queuetest.SongsBy(caller, 3),
			Options:  removeOption("3"),
			WantText: func(locale *messages.Locale) string { return fmt.Sprintf(locale.Queue.SongRemoved, "Song 3") },
			Check:    commandtest.WantTitles("Song 1", "Song 2"),
		},
		{
			Name:    "the playing song",
			Songs:   queuetest.SongsBy(caller, 1),
			Options: removeOption("1"),
			Prepare: func(t *testing.T) {
				commandtest.Loading(t)
				prepareLeave(t)
			},
			WantText: func(locale *messages.Locale) string { return fmt.Sprintf(locale.Queue.SongRemoved, "Song 1") },
			Check: func(t *testing.T, reply map[string]any) {
				commandtest.WantTitles()(t, reply)
				wantLeft(t, reply)
			},
		},
		{
			Name:       "an admin on another user's playing song",
			Songs:      queuetest.Songs(other),
			VoiceUsers: []string{caller, other, "voter"},
			IsAdmin:    true,
			Options:    removeOption("1"),
			Prepare:    commandtest.Playing,
			WantText:   func(locale *messages.Locale) string { return fmt.Sprintf(locale.Queue.SongRemoved, "Song 1") },
			Check:      commandtest.WantTitles(),
		},
		{
			Name:     "an owned song",
			Songs:    queuetest.SongsBy(caller, 2),
			Options:  removeOption("2"),
			WantText: songRemoved,
			Check:    commandtest.WantTitles("Song 1"),
		},
		{
			Name:     "another user's song with the caller outside voice",
			Songs:    queuetest.Songs(caller, other),
			Options:  removeOption("2"),
			WantText: func(locale *messages.Locale) string { return locale.Music.EnterVoiceChannel },
			Check:    commandtest.WantTitles("Song 1", "Song 2"),
		},
		{
			Name:       "another user's song with the caller alone in voice",
			Songs:      queuetest.Songs(caller, other),
			VoiceUsers: inVoice,
			Options:    removeOption("2"),
			WantText:   songRemoved,
			Check:      commandtest.WantTitles("Song 1"),
		},
	}
}

func removePreCacheCases(nextCache, laterCache *precachetest.Tracker) []commandtest.Case {
	caller := commandtest.CallerID

	return []commandtest.Case{
		{
			Name:    "the next song's pre-cache",
			Songs:   queuetest.SongsBy(caller, 3),
			Options: removeOption("2"),
			Prepare: func(t *testing.T) {
				commandtest.Playing(t)
				nextCache.CacheQueuedSongs(t)
			},
			WantText: songRemoved,
			Check:    nextCache.WantCached("Song 3"),
		},
		{
			Name:    "a later song's pre-cache",
			Songs:   queuetest.SongsBy(caller, 3),
			Options: removeOption("3"),
			Prepare: func(t *testing.T) {
				commandtest.Playing(t)
				laterCache.CacheQueuedSongs(t)
			},
			WantText: func(locale *messages.Locale) string { return fmt.Sprintf(locale.Queue.SongRemoved, "Song 3") },
			Check:    laterCache.WantCached("Song 2"),
		},
	}
}
