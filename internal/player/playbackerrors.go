package player

import (
	"context"
	"errors"
	"strings"
	"time"

	"noraegaori/internal/logger"
	"noraegaori/internal/messages"
	"noraegaori/internal/queue"
	"noraegaori/internal/youtube"

	"github.com/bwmarrin/discordgo"
)

func isDefinitiveError(errMsg string) bool {
	errorLower := strings.ToLower(errMsg)
	definitivePatterns := []string{
		"video unavailable",
		"not available",
		"private video",
		"deleted video",
		"age-restricted",
		"age restricted",
		"not available in your country",
		"geo",
		"members-only",
		"members only",
		"premium",
		"copyright",
		"blocked",
		"removed by the uploader",
		"account associated with this video has been terminated",
	}
	for _, pattern := range definitivePatterns {
		if strings.Contains(errorLower, pattern) == true {
			return true
		}
	}
	return false
}

func cleanErrorMessage(guildID, errMsg string) string {
	errorLower := strings.ToLower(errMsg)
	t := messages.T(guildID)
	errorMappings := map[string]string{
		"private video":                 t.Player.ErrorPrivateVideo,
		"deleted video":                 t.Player.ErrorDeletedVideo,
		"age-restricted":                t.Player.ErrorAgeRestricted,
		"age restricted":                t.Player.ErrorAgeRestricted,
		"not available in your country": t.Player.ErrorGeoRestricted,
		"geo":                           t.Player.ErrorGeoRestricted,
		"members-only":                  t.Player.ErrorMembersOnly,
		"members only":                  t.Player.ErrorMembersOnly,
		"premium":                       t.Player.ErrorPremiumOnly,
		"copyright":                     t.Player.ErrorCopyright,
		"blocked":                       t.Player.ErrorBlocked,
		"removed by the uploader":       t.Player.ErrorRemovedByUploader,
		"account associated with this video has been terminated": t.Player.ErrorAccountTerminated,
	}
	for pattern, message := range errorMappings {
		if strings.Contains(errorLower, pattern) == true {
			return message
		}
	}

	if strings.Contains(errorLower, "video unavailable") == true || strings.Contains(errorLower, "not available") == true {
		return t.Player.ErrorUnavailable
	}
	return t.Player.ErrorUnavailable
}

func retryKey(guildID, songURL string) string {
	return guildID + ":" + songURL
}

func TransitionPending(guildID string) bool {
	playersMu.Lock()
	player, exists := players[guildID]
	playersMu.Unlock()
	if exists == false {
		return false
	}
	return player.transitionArmed.Load()
}

func markAnnounced(guildID string, songID int) bool {
	announcedSongsMu.Lock()
	defer announcedSongsMu.Unlock()
	if current, exists := announcedSongs[guildID]; exists == true && current == songID {
		return false
	}
	announcedSongs[guildID] = songID
	return true
}

func clearAnnounced(guildID string) {
	announcedSongsMu.Lock()
	defer announcedSongsMu.Unlock()
	delete(announcedSongs, guildID)
}

func resolveRestartURL(guildID string, song *queue.Song, sponsorBlock bool, bitrate int, current string) (string, error) {
	if current != "" || song.IsLive() == true {
		return current, nil
	}
	invalidatePreCache(guildID, song.ID())
	youtube.InvalidateStreamURL(song.URL(), sponsorBlock, bitrate)
	return fetchStreamURL(youtube.WithPlaybackPriority(context.Background()), song.URL(), sponsorBlock, bitrate)
}

func clearRetryCount(guildID, songURL string) {
	playbackRetriesMu.Lock()
	delete(playbackRetries, retryKey(guildID, songURL))
	playbackRetriesMu.Unlock()
}

func clearRetryCounts(guildID string) {
	clearAnnounced(guildID)
	prefix := guildID + ":"
	playbackRetriesMu.Lock()
	for key := range playbackRetries {
		if strings.HasPrefix(key, prefix) == true {
			delete(playbackRetries, key)
		}
	}
	playbackRetriesMu.Unlock()
}

func isVoiceError(errMsg string) bool {
	return strings.Contains(errMsg, "voice connection")
}

func isStreamFetchFailure(errMsg string) bool {
	errorLower := strings.ToLower(errMsg)
	return strings.Contains(errorLower, "produced no audio") == true || strings.Contains(errorLower, "403") == true
}

func reportFailure(song *queue.Song, errMsg string) {
	if isStreamFetchFailure(errMsg) == false {
		return
	}

	reportStreamFailure(song.URL(), errors.New(errMsg))
}

var reportStreamFailure = youtube.SaveStreamFailure

func waitBeforeRetry(player *GuildPlayer, err error, delay time.Duration) bool {
	if youtube.IsRateLimitError(err) == true {
		delay = max(delay, rateLimitCooldown())
	}

	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-player.currentStopChan():
		return false
	case <-timer.C:
		return true
	}
}

func hasStaleStop(player *GuildPlayer, song *queue.Song) bool {
	select {
	case <-player.currentStopChan():
		logger.Debugf("Drained stale stop signal before retry for: %s", song.Title())
		return true
	default:
		return false
	}
}

func dropFailedSong(guildID string, songID int) {
	if err := queue.RemoveSong(guildID, songID); err != nil {
		logger.Errorf("Failed to remove failed song: %v", err)
	}
	clearAnnounced(guildID)
}

func handlePlaybackError(session *discordgo.Session, guildID string, song *queue.Song, err error) bool {
	errMsg := err.Error()

	reportFailure(song, errMsg)

	if isDefinitiveError(errMsg) == true {
		reason := cleanErrorMessage(guildID, errMsg)
		logger.Warnf("Definitive error for song %s in guild %s: %s", song.Title(), guildID, reason)
		announceSongError(session, guildID, song, reason)
		clearRetryCount(guildID, song.URL())
		return false
	}

	if song.IsLive() == true {
		if active, _ := youtube.IsLiveStreamActive(song.URL()); active == true {
			logger.Warnf("Live stream still active, reconnecting in guild: %s - %s", guildID, song.Title())
			return true
		}
		logger.Debugf("Live stream ended, not retrying in guild: %s - %s", guildID, song.Title())
		clearRetryCount(guildID, song.URL())
		return false
	}

	if youtube.IsRateLimitError(err) == true {
		logger.Warnf("YouTube is rate limiting, keeping %s queued in guild: %s", song.Title(), guildID)
		announceRateLimit(session, guildID, song)
		return true
	}

	if isVoiceError(errMsg) == true {
		logger.Warnf("Voice connection dropped, keeping %s queued in guild: %s", song.Title(), guildID)
		return true
	}

	key := retryKey(guildID, song.URL())
	playbackRetriesMu.Lock()
	retries := playbackRetries[key]
	retries++
	playbackRetries[key] = retries
	playbackRetriesMu.Unlock()

	if retries < maxRetries {
		logger.Warnf("Retrying song (attempt %d/%d) in guild: %s - %s", retries, maxRetries, guildID, song.Title())
		return true
	}

	logger.Errorf("Max retries exceeded for song %s in guild: %s", song.Title(), guildID)

	if reconnectMsg := reconnectNotices.get(guildID); reconnectMsg != nil {
		failedEmbed := songEmbed(guildID, messages.ColorError, messages.T(guildID).Player.StreamReconnectFailedTitle, messages.T(guildID).Player.StreamReconnectFailedDesc, song)
		_, _ = session.ChannelMessageEditEmbed(reconnectMsg.ChannelID, reconnectMsg.ID, failedEmbed)
		reconnectNotices.remove(guildID)
	} else {
		announceSongError(session, guildID, song, messages.T(guildID).Player.MaxRetriesSkipping)
	}

	clearRetryCount(guildID, song.URL())
	return false
}
