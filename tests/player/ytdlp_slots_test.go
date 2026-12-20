package player_test

import (
	"testing"
	"time"

	"noraegaori/internal/player"
	"noraegaori/internal/queue"
	"noraegaori/tests/testutil"
)

func TestPlaybackSkipsYtDlpQueue(t *testing.T) {
	cases := []struct {
		name    string
		guildID string
		run     func(guildID string, song *queue.Song)
	}{
		{"a song start", "slotstart", func(guildID string, song *queue.Song) {
			_, _, _ = player.HookResolveSongStreamURL(player.GetPlayer(guildID), song, guildID, false, 128000)
		}},
		{"a restart", "slotrestart", func(guildID string, song *queue.Song) {
			_, _ = player.HookResolveRestartURL(guildID, song, false, 128000, "")
		}},
		{"a crossfade restart", "slotcrossfade", func(guildID string, song *queue.Song) {
			cs := player.HookNewCrossfadeState()
			*cs.HookGuildID() = guildID
			*cs.HookNextSongID() = song.ID()
			*cs.HookBitrate() = 128000
			cs.HookRefetchNextStream(player.GetPlayer(guildID))
			for cs.HookBRefetching().Load() == true {
				time.Sleep(time.Millisecond)
			}
		}},
	}
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			song := seedCrossfadeQueue(t, tc.guildID).SongAt(1)
			stubAudioStream(t)
			runs := countYtDlpRuns(t, song.URL())
			release := testutil.FillYtDlpSlots(t)

			done := make(chan struct{})
			go func() {
				defer close(done)
				tc.run(tc.guildID, song)
			}()
			t.Cleanup(func() {
				release()
				<-done
			})

			waitUntil(t, func() bool { return runs.Load() == 1 }, "playback waited behind the queued yt-dlp runs")
		})
	}
}
