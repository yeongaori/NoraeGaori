package playback_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/commands/playback"
	"noraegaori/internal/messages"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
	"noraegaori/internal/vote"
	"noraegaori/tests/testutil/commandtest"
	"noraegaori/tests/testutil/dbtest"
	"noraegaori/tests/testutil/discordtest"
	"noraegaori/tests/testutil/queuetest"
)

func TestSkipEmptyQueue(t *testing.T) {
	fixture := commandtest.NewFixture(t, []string{commandtest.CallerID})
	ic := discordtest.SlashInteraction(commandtest.GuildID, "skip", discordtest.Member(commandtest.GuildID, commandtest.CallerID))

	if err := playback.HandleSkip(fixture.Session, ic); err != nil {
		t.Fatalf("HandleSkip returned %v, want nil", err)
	}
	commandtest.WantReplyText(t, fixture.Requests(), messages.T(commandtest.GuildID).Errors.EmptyQueue)
}

func TestImmediateRunCancelsVote(t *testing.T) {
	everyone := []string{commandtest.CallerID, commandtest.OtherID, "voter"}
	alone := []string{commandtest.CallerID}
	queueEnded := func(locale *messages.Locale) string { return locale.Music.PlaybackEndedTitle }
	stopped := func(locale *messages.Locale) string { return locale.Music.StopSuccessDesc }

	cases := []struct {
		name       string
		command    string
		handle     commandtest.Handler
		kind       vote.Kind
		scope      vote.Scope
		voiceUsers []string
		isAdmin    bool
		wantText   func(locale *messages.Locale) string
	}{
		{"skip by an admin", "skip", playback.HandleSkip, vote.KindSkip, vote.ScopeCurrentSong, everyone, true, queueEnded},
		{"skip by a lone listener", "skip", playback.HandleSkip, vote.KindSkip, vote.ScopeCurrentSong, alone, false, queueEnded},
		{"stop by an admin", "stop", playback.HandleStop, vote.KindStop, vote.ScopeWholeQueue, everyone, true, stopped},
		{"stop by a lone listener", "stop", playback.HandleStop, vote.KindStop, vote.ScopeWholeQueue, alone, false, stopped},
	}

	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			fixture := commandtest.NewFixture(t, testCase.voiceUsers, queuetest.SongsBy(commandtest.OtherID, 1)...)
			t.Cleanup(func() { player.DeletePlayer(commandtest.GuildID) })
			openVote := commandtest.OpenVote(t, testCase.kind, vote.Target{Scope: testCase.scope})
			caller := discordtest.Member(commandtest.GuildID, commandtest.CallerID)
			if testCase.isAdmin == true {
				caller.Permissions = discordgo.PermissionAdministrator
			}

			if err := testCase.handle(fixture.Session, discordtest.SlashInteraction(commandtest.GuildID, testCase.command, caller)); err != nil {
				t.Fatalf("the handler returned %v, want error = %v", err, false)
			}

			commandtest.WantReplyText(t, fixture.Requests(), testCase.wantText(messages.T(commandtest.GuildID)))
			commandtest.WantVoteCancelled(openVote)(t, nil)
		})
	}
}

func TestSkipResultEmbedEmptied(t *testing.T) {
	song := queue.CreateSong(&queue.SongFields{Title: "Song", URL: "https://example.com/song", Thumbnail: "https://example.com/thumb.jpg"})

	skipped := playback.HookSkipResultEmbed("g1", song, false, false)
	ended := playback.HookSkipResultEmbed("g1", song, true, false)

	if skipped.Title == ended.Title {
		t.Errorf("both embeds titled %q, want the queue-ended variant to differ", skipped.Title)
	}
	if ended.Title != messages.T("g1").Music.PlaybackEndedTitle {
		t.Errorf("queue-ended title = %q, want the playback-ended title", ended.Title)
	}
	if skipped.Thumbnail == nil || skipped.Thumbnail.URL != song.Thumbnail() {
		t.Error("the skip embed lost the song thumbnail")
	}
}

func TestSkipResultEmbedLeaving(t *testing.T) {
	song := queue.CreateSong(&queue.SongFields{Title: "Song", URL: "https://example.com/song"})
	link := messages.FormatMaskedLink(song.Title(), song.URL())
	music := &messages.T("g1").Music

	if got := playback.HookSkipResultEmbed("g1", song, true, false).Description; got != fmt.Sprintf(music.PlaybackEndedSkip, link) {
		t.Errorf("leaving description = %q, want the leaving text", got)
	}
	if got := playback.HookSkipResultEmbed("g1", song, true, true).Description; got != fmt.Sprintf(music.PlaybackEndedSkipStay, link) {
		t.Errorf("staying description = %q, want the staying text", got)
	}
	if got := playback.HookSkipResultEmbed("g1", song, false, true).Description; got != fmt.Sprintf(messages.T("g1").Descriptions.Skipped, link) {
		t.Errorf("mid-queue description = %q, want the plain skip text", got)
	}
}

func TestIsStayingAfterSkip(t *testing.T) {
	dbtest.Setup(t)

	if playback.HookIsStayingAfterSkip("g1", true) == true {
		t.Error("an emptied queue stays by default, want it to leave")
	}

	if err := queue.SetAutoLeave("g1", false); err != nil {
		t.Fatalf("failed to turn auto-leave off: %v", err)
	}
	if playback.HookIsStayingAfterSkip("g1", true) == false {
		t.Error("an emptied queue leaves with auto-leave off, want it to stay")
	}
	if playback.HookIsStayingAfterSkip("g1", false) == true {
		t.Error("a mid-queue skip reports staying, want the plain skip")
	}
}

func TestSkipLastEndsStopVote(t *testing.T) {
	const guildID = "skip-ends-stop-vote"
	song := queuetest.Song("Last song", "user")
	queuetest.Seed(t, guildID, song)
	t.Cleanup(func() { player.DeletePlayer(guildID) })
	session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))
	t.Cleanup(func() { vote.CancelOnPlaybackEnd(guildID) })

	stopVote := &vote.Request{Kind: vote.KindStop, Title: "Stop vote", Emoji: "⏹", VoiceChannelID: "voice", RequiredVotes: 2}
	if err := vote.Start(session, discordtest.SlashInteraction(guildID, "stop", discordtest.Member(guildID, "voter")), stopVote); err != nil {
		t.Fatalf("failed to start the stop vote: %v", err)
	}

	if _, _, err := playback.HookSkipCurrentSong(session, guildID, song); err != nil {
		t.Fatalf("skipCurrentSong returned %v, want nil", err)
	}

	queueEnded := messages.T(guildID).Votes.QueueEnded
	deadline := time.Now().Add(2 * time.Second)
	for {
		hasEnded, hasCleared := false, false
		sent := requests()
		for i := range sent {
			request := &sent[i]
			hasEnded = hasEnded == true || strings.Contains(string(request.RawBody), queueEnded) == true
			hasCleared = hasCleared == true || (request.Method == http.MethodDelete && strings.HasSuffix(request.Path, "/reactions") == true)
		}
		if hasEnded == true && hasCleared == true {
			return
		}
		if time.Now().After(deadline) == true {
			if hasEnded == false {
				t.Fatalf("the stop vote was never ended with %q after the queue emptied", queueEnded)
			}
			t.Fatal("the stop vote's reactions were never cleared")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func runAutoLeaveVote(t *testing.T, applyVote func(*discordgo.Session, *vote.Session, vote.Progress), songs ...*queue.Song) {
	for _, isEnabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("autoleave=%t", isEnabled), func(t *testing.T) {
			queuetest.Seed(t, commandtest.GuildID, songs...)
			prepare, checkPlayer := commandtest.AutoLeave(isEnabled)
			prepare(t)
			session, _ := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))

			applyVote(session, &vote.Session{}, vote.Progress{})

			checkPlayer(t, nil)
			if q, err := queue.GetQueue(commandtest.GuildID, true); err != nil || q != nil {
				t.Errorf("the queue is %+v (err %v) after the vote passed, want it stopped and cleared", q, err)
			}
		})
	}
}

func TestApplySkipVoteLastAutoLeave(t *testing.T) {
	song := queuetest.Song("Last song", "user")
	runAutoLeaveVote(t, playback.HookApplySkipVote(commandtest.GuildID, song), song)
}

func TestApplyStopVoteAutoLeave(t *testing.T) {
	runAutoLeaveVote(t, playback.HookApplyStopVote(commandtest.GuildID), queuetest.Song("Playing song", "user"))
}

func TestSkipLastDescribesStay(t *testing.T) {
	for _, isLeaving := range []bool{true, false} {
		t.Run(fmt.Sprintf("autoleave=%t", isLeaving), func(t *testing.T) {
			guildID := fmt.Sprintf("skip-last-%t", isLeaving)
			song := queuetest.Song("Last song", "user")
			queuetest.Seed(t, guildID, song)
			t.Cleanup(func() { player.DeletePlayer(guildID) })
			if err := queue.SetAutoLeave(guildID, isLeaving); err != nil {
				t.Fatalf("failed to set auto-leave: %v", err)
			}

			embed, queueEnded, err := playback.HookSkipCurrentSong(nil, guildID, song)
			if err != nil {
				t.Fatalf("skipCurrentSong returned %v, want nil", err)
			}

			template := messages.T(guildID).Music.PlaybackEndedSkipStay
			if isLeaving == true {
				template = messages.T(guildID).Music.PlaybackEndedSkip
			}
			if queueEnded == false {
				t.Error("skipping the only song did not end the queue")
			}
			if want := fmt.Sprintf(template, messages.FormatMaskedLink(song.Title(), song.URL())); embed.Description != want {
				t.Errorf("description = %q, want %q", embed.Description, want)
			}
		})
	}
}
