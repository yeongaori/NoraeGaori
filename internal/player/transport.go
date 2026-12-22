package player

import (
	"errors"
	"fmt"
	"time"

	"noraegaori/internal/logger"
	"noraegaori/internal/queue"
	"noraegaori/internal/youtube"

	"github.com/bwmarrin/discordgo"
)

func Pause(guildID string) error {
	logger.Debugf("Pause called for guild %s", guildID)
	player := GetPlayer(guildID)
	player.noteCommand("pause")

	player.mu.Lock()
	isActive := player.Playing == true || player.Loading == true
	player.mu.Unlock()
	if isActive == false {
		return ErrNotPlaying
	}

	return pausePlayback(player)
}

func pauseInternal(guildID string) error {
	return Pause(guildID)
}

func Leave(guildID string) error {
	return sendCommandAndWait(Command{Type: "leave", GuildID: guildID}, leaveCommandTimeout)
}

func leaveInternal(guildID string) error {
	forgetAutoPause(guildID)
	return suspendPlayback(GetPlayer(guildID))
}

func suspendPlayback(player *GuildPlayer) error {
	seekTime := haltPlayback(player)
	if err := LeaveVoice(player.GuildID); err != nil {
		return err
	}

	logger.Debugf("Suspended playback at %dms for guild: %s", seekTime, player.GuildID)
	return nil
}

func pausePlayback(player *GuildPlayer) error {
	if ShouldLeaveVoice(player.GuildID) == true {
		return suspendPlayback(player)
	}

	seekTime := haltPlayback(player)
	logger.Debugf("Paused playback at %dms in voice for guild: %s", seekTime, player.GuildID)
	return nil
}

func haltPlayback(player *GuildPlayer) int {
	guildID := player.GuildID

	player.mu.Lock()
	wasPlaying := player.Playing
	isActive := wasPlaying == true || player.Loading == true
	seekTime := int(time.Since(player.PlaybackStart).Milliseconds())
	player.haltLocked()
	if isActive == true {
		player.Paused = true
	}
	pending := player.PendingStream
	player.PendingStream = nil
	player.mu.Unlock()

	if pending != nil {
		pending.Stream.Stop()
	}
	player.waitForSession(sessionExitWait)

	if wasPlaying == true {
		saveCurrentSeekTime(guildID, seekTime)
	}
	if isActive == true {
		persistIdleState(guildID, true)
	}
	return seekTime
}

func saveCurrentSeekTime(guildID string, seekTime int) {
	q, err := queue.GetQueue(guildID, false)
	if err != nil || q == nil || q.SongCount() == 0 {
		return
	}
	if _, err := queue.SaveSeekTime(guildID, q.SongAt(0).ID(), seekTime); err != nil {
		logger.Errorf("Failed to save seek time: %v", err)
	}
}

func sendCommandAndWait(cmd Command, timeout time.Duration) error {
	done := make(chan error, 1)
	cmd.Done = done

	if err := sendCommandToPlayer(cmd.GuildID, cmd); err != nil {
		return err
	}

	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		logger.Warnf("%s command timed out for guild %s", cmd.Type, cmd.GuildID)
		return ErrCommandTimeout
	}
}

func Seek(guildID string, positionMs int) error {
	if positionMs < 0 {
		return fmt.Errorf("seek position cannot be negative")
	}
	player := GetPlayer(guildID)

	q, err := queue.GetQueue(guildID, false)
	if err != nil || q == nil || q.SongCount() == 0 {
		return fmt.Errorf("no current song")
	}
	song := q.SongAt(0)
	if song.IsLive() == true {
		return fmt.Errorf("cannot seek a live stream")
	}

	player.mu.Lock()
	if player.Playing == false {
		player.mu.Unlock()
		return ErrNotPlaying
	}
	fadingOut := player.FadingOut
	player.mu.Unlock()

	if fadeOut, err := queue.GetFadeOut(guildID); err == nil && fadeOut == true && fadingOut == false {
		seconds, err := queue.GetFadeOutDuration(guildID)
		if err != nil || seconds <= 0 {
			seconds = 1
		}
		rampVolumeDown(guildID, seconds)
	}

	q, err = queue.GetQueue(guildID, false)
	if err != nil || q == nil || q.SongCount() == 0 {
		return ErrNotPlaying
	}
	if q.SongAt(0).ID() != song.ID() {
		return ErrSongChanged
	}

	player.mu.Lock()
	if player.Playing == false {
		player.mu.Unlock()
		return ErrNotPlaying
	}
	player.Seeking = true
	player.SeekTargetMs = positionMs
	player.signalStopLocked()
	player.mu.Unlock()

	if _, err := queue.SaveSeekTime(guildID, song.ID(), positionMs); err != nil {
		logger.Errorf("Failed to persist seek time: %v", err)
		return err
	}
	logger.Debugf("Set position to %dms for guild %s", positionMs, guildID)
	return nil
}

func currentSongID(guildID string) int {
	q, err := queue.GetQueue(guildID, false)
	if err != nil || q == nil || q.SongCount() == 0 {
		return 0
	}
	return q.SongAt(0).ID()
}

func RestartToNormalize(guildID string) {
	player := GetPlayer(guildID)
	player.mu.Lock()
	defer player.mu.Unlock()

	if player.Playing == false {
		return
	}

	player.TogglingNorm = true
	player.signalStopLocked()
	logger.Debugf("Signaled FFmpeg restart for guild: %s", guildID)
}

func Resume(session *discordgo.Session, guildID string) error {
	return sendCommandAndWait(Command{Type: "resume", Session: session, GuildID: guildID}, resumeCommandTimeout)
}

func ResumeOrStart(session *discordgo.Session, guildID string) {
	player := GetPlayer(guildID)

	player.mu.Lock()
	paused := player.Paused
	active := player.Playing == true || player.Loading == true
	player.mu.Unlock()

	if active == true {
		return
	}

	clearAnnounced(guildID)

	if paused == true {
		logger.Debugf("Resuming playback for guild: %s", guildID)
		go startPlayback(Resume, session, guildID, "Failed to resume playback for guild %s: %v")
		return
	}

	logger.Debugf("Starting playback for guild: %s", guildID)
	go startPlayback(Play, session, guildID, "Failed to start playback for guild %s: %v")
}

func startPlayback(start func(*discordgo.Session, string) error, session *discordgo.Session, guildID, failureFormat string) {
	if err := start(session, guildID); errors.Is(err, ErrPlaybackAlreadyActive) == true {
		logger.Debugf("Playback already active for guild %s", guildID)
	} else if err != nil {
		logger.Warnf(failureFormat, guildID, err)
	}
}

func resumeInternal(session *discordgo.Session, guildID string) error {

	q, err := queue.GetQueue(guildID, false)
	if err == nil && q != nil && q.SongCount() > 0 {
		song := q.SongAt(0)

		if song.IsLive() == true {
			active, err := youtube.IsLiveStreamActive(song.URL())
			if err != nil || active == false {
				logger.Warnf("Live stream ended or unavailable: %s", song.Title())

				if err := queue.RemoveSong(guildID, song.ID()); err != nil {
					logger.Errorf("Failed to remove ended live stream: %v", err)
				}

				player := GetPlayer(guildID)
				player.mu.Lock()
				player.Paused = false
				player.mu.Unlock()

				logger.Debugf("Skipping to next song after ended live stream")
				return startPlaybackSession(session, guildID)
			}
		}
	}

	player := GetPlayer(guildID)
	player.mu.Lock()
	player.Paused = false
	player.FadeInNext = true
	player.mu.Unlock()

	ClearAutoPauseTimer(guildID)

	logger.Debugf("Resuming playback for guild: %s", guildID)
	return startPlaybackSession(session, guildID)
}

func Skip(session *discordgo.Session, guildID string) error {
	logger.Debugf("Skip called for guild %s", guildID)
	player := GetPlayer(guildID)
	player.noteCommand("skip")

	if player.isFadingOut() == true {
		logger.Debugf("Fade-out in progress, letting it finish for guild: %s", guildID)
		return nil
	}

	songID := currentSongID(guildID)
	fade := rampVolumeBeforeStop(guildID)
	if currentSongID(guildID) != songID {
		logger.Debugf("Song already ended during the fade for guild: %s", guildID)
		return requireNextSong(guildID, logger.Infof)
	}

	player.mu.Lock()
	if fade != nil {
		if fade.isSkipped == true {
			player.mu.Unlock()
			return nil
		}
		fade.isSkipped = true
	}
	wasPlaying := player.Playing
	wasLoading := player.Loading

	if wasPlaying == true || wasLoading == true {
		player.drainDoneLocked()
		player.signalStopLocked()
	}
	player.mu.Unlock()

	if wasPlaying == true {
		player.awaitPlaybackDone(guildID, 5*time.Second)
		player.clearPlayback()
	}

	if err := removeSkippedSong(guildID, songID, logger.Infof); err != nil {
		return err
	}

	startNextSongAsync(session, guildID)

	return nil
}

func SkipTo(session *discordgo.Session, guildID string) error {
	logger.Debugf("Called for guild %s", guildID)
	fade := rampVolumeBeforeStop(guildID)
	player := GetPlayer(guildID)
	player.noteCommand("skipto")

	player.mu.Lock()
	isTargetStarted := fade != nil && fade.isSongOver == true
	wasPlaying := player.Playing == true && isTargetStarted == false
	wasLoading := player.Loading == true && isTargetStarted == false

	if wasPlaying == true || wasLoading == true {
		player.drainDoneLocked()
		player.signalStopLocked()
	}
	player.mu.Unlock()

	if wasPlaying == true {
		player.awaitPlaybackDone(guildID, 5*time.Second)

		player.mu.Lock()
		player.Playing = false
		player.Loading = false
		player.mu.Unlock()
	}

	logger.Debugf("Starting playback of target song for guild: %s", guildID)

	startNextSongAsync(session, guildID)

	return nil
}

func skipInternal(session *discordgo.Session, guildID string) error {
	logger.Debugf("Called for guild %s", guildID)
	player := GetPlayer(guildID)

	if player.isFadingOut() == true {
		logger.Debugf("Fade-out in progress, letting it finish for guild: %s", guildID)
		return nil
	}

	songID := currentSongID(guildID)
	rampVolumeBeforeStop(guildID)
	player.mu.Lock()

	wasPlaying := player.Playing
	if wasPlaying == true {
		player.drainDoneLocked()
		player.signalStopLocked()
	}

	player.mu.Unlock()

	if wasPlaying == true {
		player.awaitPlaybackDone(guildID, 2*time.Second)
		player.clearPlayback()
	}

	if err := removeSkippedSong(guildID, songID, logger.Debugf); err != nil {
		return err
	}

	startNextSongAsync(session, guildID)

	return nil
}

func removeSkippedSong(guildID string, songID int, logEmpty func(format string, args ...interface{})) error {
	if err := queue.RemoveSong(guildID, songID); err != nil {
		logger.Errorf("Failed to remove song: %v", err)
		return fmt.Errorf("failed to remove song: %w", err)
	}

	logger.Debugf("Skipped song for guild: %s", guildID)
	return requireNextSong(guildID, logEmpty)
}

func requireNextSong(guildID string, logEmpty func(format string, args ...interface{})) error {
	q, err := queue.GetQueue(guildID, true)
	if err != nil || q == nil || q.SongCount() == 0 {
		logEmpty("Queue is empty after skip for guild: %s", guildID)
		return ErrQueueEmpty
	}
	return nil
}

func Stop(guildID string) error {
	return stopPlayback(guildID, ShouldLeaveVoice(guildID))
}

func Teardown(guildID string) error {
	return stopPlayback(guildID, true)
}

func stopPlayback(guildID string, isLeaving bool) error {
	defer callOnPlaybackEnded(guildID)

	logger.Debugf("Stop called for guild %s", guildID)
	rampVolumeBeforeStop(guildID)
	player := GetPlayer(guildID)
	player.noteCommand("stop")

	player.mu.Lock()
	wasPlaying := player.Playing

	if wasPlaying == true || player.Loading == true {
		player.drainDoneLocked()
	}

	player.haltLocked()
	player.Paused = false
	player.mu.Unlock()

	if wasPlaying == true {
		player.awaitPlaybackDone(guildID, 5*time.Second)
	}

	if err := releasePlayback(guildID, isLeaving); err != nil {
		logger.Errorf("Failed to release playback: %v", err)
	}
	return nil
}

func stopInternal(guildID string, isLeaving bool) error {
	defer callOnPlaybackEnded(guildID)

	player := GetPlayer(guildID)
	player.mu.Lock()
	player.haltLocked()
	player.Paused = false
	pending := player.PendingStream
	player.PendingStream = nil
	player.mu.Unlock()

	if pending != nil {
		pending.Stream.Stop()
	}

	return releasePlayback(guildID, isLeaving)
}

func releasePlayback(guildID string, isLeaving bool) error {
	if isLeaving == true {
		if err := LeaveVoice(guildID); err != nil {
			logger.Errorf("Failed to leave voice: %v", err)
		}
	}

	deleteErr := queue.DeleteQueue(guildID)

	ClearPreCache(guildID)
	StopAnalysisBackfill(guildID)
	forgetAutoPause(guildID)
	forgetAwaiting(guildID)

	if isLeaving == true {
		DeletePlayer(guildID)
	}
	logger.Debugf("Stopped playback for guild: %s (left voice: %t)", guildID, isLeaving)

	if deleteErr != nil {
		return fmt.Errorf("failed to delete queue: %w", deleteErr)
	}
	return nil
}

func startNextSongAsync(session *discordgo.Session, guildID string) {
	resume := resumePlayback

	go func() {
		if IsPlaybackActive(guildID) == true {
			logger.Debugf("Play operation already in progress for guild %s, skipping redundant play call", guildID)
			return
		}

		if err := resume(session, guildID); err != nil {
			if errors.Is(err, ErrPlaybackAlreadyActive) == true {
				logger.Debugf("Playback already active for guild %s (expected during rapid skips)", guildID)
			} else {
				logger.Errorf("Failed to play next song: %v", err)
			}
		}
	}()
}
