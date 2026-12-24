package player_test

import (
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"

	"noraegaori/internal/logger"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
	"noraegaori/tests/testutil/localetest"
	"noraegaori/tests/testutil/queuetest"
)

func TestMain(m *testing.M) {
	*player.HookResumePlayback = func(*discordgo.Session, string) error { return nil }
	*player.HookPreCacheNext = func(string, int) {}
	*player.HookAnnounceNowPlaying = func(*discordgo.Session, string, *queue.Song, *queue.Queue) {}
	*player.HookAnnouncePlaybackEnd = func(*discordgo.Session, string, string, bool) {}
	*player.HookAnnounceReconnect = func(*discordgo.Session, string, *queue.Song) {}
	*player.HookAnnounceRateLimit = func(*discordgo.Session, string, *queue.Song) {}
	*player.HookAnnounceSkipFailure = func(*discordgo.Session, string, *queue.Song) {}
	*player.HookDismissLoadingMessage = func(*discordgo.Session, string) {}
	*player.HookLookupVoiceChannelBitrate = func(*discordgo.Session, string) int { return 128000 }
	*player.HookAnnounceSongError = func(*discordgo.Session, string, *queue.Song, string) {}
	*player.HookAnnounceAutoPause = func(*discordgo.Session, string, string) {}
	*player.HookAnnouncePlaybackCrash = func(*discordgo.Session, string, *queue.Song) {}
	*player.HookResumeAutoPaused = func(*discordgo.Session, string) {}
	logger.HookDebugMode.Store(true)
	*logger.HookConsole = io.Discard
	*logger.HookOutput = io.Discard

	localetest.Run(m)
}

func setupPlayerDB(t *testing.T, guildID string, songs int) {
	t.Helper()

	seeded := make([]*queue.Song, 0, songs)
	for i := 0; i < songs; i++ {
		seeded = append(seeded, queue.CreateSong(&queue.SongFields{
			URL:            fmt.Sprintf("https://youtube.com/watch?v=%s%d", guildID, i),
			Title:          fmt.Sprintf("Song %d", i),
			Duration:       "3:00",
			RequestedByID:  "user1",
			RequestedByTag: "User#1234",
		}))
	}
	queuetest.SeedWithVoice(t, guildID, "voice", seeded...)
	t.Cleanup(func() { player.DeletePlayer(guildID) })
}

func loggedSeconds(t *testing.T, log, pattern string) float64 {
	t.Helper()

	match := regexp.MustCompile(pattern).FindStringSubmatch(log)
	if match == nil {
		t.Fatalf("no log line matches %q", pattern)
	}
	seconds, _ := strconv.ParseFloat(match[1], 64)
	return seconds
}

func countLogLines(log, text string) int {
	count := 0
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, text) == true {
			count++
		}
	}
	return count
}
