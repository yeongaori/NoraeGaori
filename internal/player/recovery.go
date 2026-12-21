package player

import (
	"fmt"
	"runtime/debug"
	"time"

	"noraegaori/internal/logger"
	"noraegaori/internal/queue"

	"github.com/bwmarrin/discordgo"
)

var teardownCommands = map[string]bool{
	"leave":  true,
	"stop":   true,
	"pause":  true,
	"skip":   true,
	"skipto": true,
}

func recoverSession(session *discordgo.Session, player *GuildPlayer) {
	reason := recover()
	if reason == nil {
		return
	}

	guildID := player.GuildID
	command, age := player.recentCommand()
	logger.Errorf("Playback session panicked for guild %s (last command %q, %s ago): %v\n%s",
		guildID, command, age.Round(time.Millisecond), reason, debug.Stack())

	defer func() {
		if failure := recover(); failure != nil {
			logger.Errorf("Playback recovery failed for guild %s: %v\n%s", guildID, failure, debug.Stack())
		}
	}()

	resetPlaybackState(player)

	if wasInterrupted(player, command, age) == true {
		logger.Infof("Playback panic in guild %s followed %q, leaving the outcome to that command", guildID, command)
		return
	}
	retryAfterPanic(session, guildID, reason)
}

func wasInterrupted(player *GuildPlayer, command string, age time.Duration) bool {
	return player.isHalted() == true || (teardownCommands[command] == true && age < recentCommandWindow)
}

func resetPlaybackState(player *GuildPlayer) {
	player.mu.Lock()
	player.Playing = false
	player.Loading = false
	player.Seeking = false
	player.TogglingNorm = false
	pending := player.PendingStream
	player.PendingStream = nil
	player.mu.Unlock()

	if pending != nil {
		pending.Stream.Stop()
	}
	persistIdleState(player.GuildID, false)
}

func retryAfterPanic(session *discordgo.Session, guildID string, reason any) {
	q, err := queue.GetQueue(guildID, true)
	if err != nil || q == nil || q.SongCount() == 0 {
		leaveAfterPanic(session, guildID)
		return
	}

	song := q.SongAt(0)
	if handlePlaybackError(session, guildID, song, fmt.Errorf("playback panic: %v", reason)) == true {
		startNextSongAsync(session, guildID)
		announcePlaybackCrash(session, guildID, song)
		return
	}

	if err = queue.RemoveSong(guildID, song.ID()); err != nil {
		logger.Errorf("Failed to remove the song that crashed playback: %v", err)
	}
	clearAnnounced(guildID)

	next, err := queue.GetQueue(guildID, true)
	if err != nil || next == nil || next.SongCount() == 0 {
		leaveAfterPanic(session, guildID)
		return
	}
	startNextSongAsync(session, guildID)
}

func leaveAfterPanic(session *discordgo.Session, guildID string) {
	if err := endPlayback(session, guildID, "error"); err != nil {
		logger.Errorf("Failed to stop the player after a playback panic for guild %s: %v", guildID, err)
	}
}
