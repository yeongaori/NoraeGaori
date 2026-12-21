package playback_test

import (
	"testing"

	"noraegaori/internal/commands/playback"
	"noraegaori/internal/messages"
	"noraegaori/internal/queue"
	"noraegaori/tests/testutil"
	"noraegaori/tests/testutil/commandtest"
)

func TestResumeDropsEndedLive(t *testing.T) {
	commandtest.Run(t, "resume", playback.HandleResume, []commandtest.Case{
		{
			Name: "the only song",
			Songs: []*queue.Song{queue.CreateSong(&queue.SongFields{
				URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", Title: "Live", RequestedByID: commandtest.CallerID, IsLive: true,
			})},
			VoiceUsers: []string{commandtest.CallerID},
			Prepare: func(t *testing.T) {
				testutil.StubInnertube(t, "OK", "")
			},
			WantText: func(locale *messages.Locale) string { return locale.Music.LiveEndedNoQueue },
			Check:    commandtest.WantTitles(),
		},
	})
}
