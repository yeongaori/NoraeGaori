package player

import (
	"fmt"
	"noraegaori/internal/audio/dsp"
	"noraegaori/internal/audio/ffmpeg"
	"noraegaori/internal/audio/opus"
	"time"

	"noraegaori/internal/logger"
	"noraegaori/internal/queue"
	"noraegaori/internal/youtube"
)

func GetTrimRange(guildID string) (int, int) {
	player := GetPlayer(guildID)
	player.mu.Lock()
	defer player.mu.Unlock()
	return player.TrimStartMs, player.TrimEndMs
}

func readFadeSettings(q *queue.Queue) fadeSettings {
	return fadeSettings{
		fadeIn:         q.Settings().FadeIn,
		fadeOut:        q.Settings().FadeOut,
		autoMix:        q.Settings().AutoMix,
		crossfade:      q.Settings().Crossfade == true || q.Settings().AutoMix == true,
		trimSilence:    q.Settings().TrimSilence == true || q.Settings().AutoMix == true,
		fadeInSec:      q.Settings().FadeInDuration,
		fadeOutSec:     q.Settings().FadeOutDuration,
		crossfadeSec:   q.Settings().CrossfadeDuration,
		autoMixBeats:   q.Settings().AutoMixBeats,
		repeatMode:     q.Settings().RepeatMode,
		styleOverrides: q.AutoMixOverrides(),
	}
}

func planFadeOutWindow(totalFrames, sentFrames int, fadeOutSec float64) (int, int) {
	remaining := totalFrames - sentFrames
	frames := int(fadeOutSec * dsp.FramesPerSecond)
	if frames > remaining {
		frames = remaining
	}
	if frames <= 0 {
		return 0, 0
	}
	return totalFrames - frames, frames
}

func advanceForAutoMix(player *GuildPlayer, song *queue.Song, crossfade *crossfadeState, announceNext func(*queue.Song)) {
	guildID := player.GuildID

	clearRetryCount(guildID, song.URL())

	if err := advanceAfterSong(guildID, song); err != nil {
		return
	}

	player.mu.Lock()
	player.AutoMixAdvanced = true
	player.PlaybackStart = time.Now().Add(-time.Duration(crossfade.bSeekSec * float64(time.Second)))
	player.mu.Unlock()

	callOnSongStart(guildID)

	q, err := queue.GetQueue(guildID, true)
	isNextCurrent := err == nil && q != nil && q.SongCount() > 0 && q.SongAt(0).ID() == crossfade.nextSongID
	player.endStopFade(isNextCurrent)
	if isNextCurrent == false {
		return
	}
	next := q.SongAt(0)
	if announceNext != nil {
		go announceNext(next)
	}
	crossfade.scope.Debugf("advanced queue to song ID %d at crossfade start for guild: %s", next.ID(), guildID)
}

func opusBitrateFor(channelBitrate int) int {
	bitrate := channelBitrate
	if bitrate < 64000 {
		bitrate = 64000
	}
	if bitrate > 510000 {
		bitrate = 510000
	}
	return bitrate
}

func bufSizeFor(fade *fadeSettings) int {
	if fade.fadeOut == true || fade.crossfade == true || fade.autoMix == true || fade.trimSilence == true {
		return ffmpeg.BufSize
	}
	return ffmpeg.ShortBufSize
}

func fadeInGainAt(frame, startFrame, frames int) (float64, bool) {
	if frames <= 0 || frame >= startFrame+frames {
		return 1.0, false
	}
	return dsp.QSinIn(float64(frame-startFrame) / float64(frames)), true
}

func fadeOutGainAt(frame, startFrame, frames int) (float64, bool) {
	if frames <= 0 || frame < startFrame {
		return 1.0, false
	}
	return dsp.QSinOut(float64(frame-startFrame) / float64(frames)), true
}

func openPlaybackStream(player *GuildPlayer, song *queue.Song, streamURL string, part songPart, bitrate int, normalization bool, fade *fadeSettings) (audioStream, error) {
	if song.IsLive() == true {
		logger.Debugf("Opening live yt-dlp pipe for guild: %s", player.GuildID)
		return player.startLiveStream(song.URL(), bitrate, normalization, false)
	}

	if streamURL == "" {
		return nil, fmt.Errorf("no stream URL available for playback")
	}

	logger.Debugf("Building FFmpeg command for guild: %s", player.GuildID)
	args := []string{
		"-reconnect", "1",
		"-reconnect_streamed", "1",
		"-reconnect_delay_max", "5",
	}

	if part.startSec > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", part.startSec))
	}
	if part.endSec > 0 {
		args = append(args, "-to", fmt.Sprintf("%.3f", part.endSec))
	}

	args = append(args, "-i", streamURL)

	if normalization == true {
		args = append(args, "-af", "dynaudnorm=framelen=500:gausssize=31:peak=0.95")
	}

	args = append(args,
		"-f", "s16le",
		"-ar", "48000",
		"-ac", "2",
		"pipe:1",
	)

	collectTail := (fade.autoMix == true || fade.trimSilence == true) && part.hasNext == false
	return player.startStream(args, collectTail, bufSizeFor(fade))
}

func acquireOpusEncoder(resumeMode bool, pending *PendingStream, bitrate int, guildID string) (*opus.Encoder, error) {
	if resumeMode == true && pending != nil && pending.Encoder != nil {
		logger.Debugf("Reusing Opus encoder from handoff for guild: %s", guildID)
		return pending.Encoder, nil
	}

	logger.Debugf("Creating Opus encoder (%s) for guild: %s", opus.GetEncoderType(), guildID)
	encoder, err := opus.NewEncoder(frameRate, channels)
	if err != nil {
		return nil, fmt.Errorf("failed to create opus encoder: %w", err)
	}

	opusBitrate := opusBitrateFor(bitrate)
	if err := encoder.SetBitrate(opusBitrate); err != nil {
		logger.Warnf("Failed to set opus bitrate: %v", err)
	} else {
		logger.Debugf("Opus bitrate set to %d bps (channel: %d bps) for guild: %s", opusBitrate, bitrate, guildID)
	}

	return encoder, nil
}

func classifyDrain(stream audioStream, song *queue.Song, sentFrames, frameOffset int, resumeMode bool) error {
	select {
	case err := <-stream.Errs():
		return err
	default:
	}

	if sentFrames == 0 {
		if resumeMode == true && frameOffset > 0 && stream.EndState() != nil {
			return nil
		}
		return fmt.Errorf("playback completed with no audio frames sent")
	}

	if song.IsLive() == true {
		if active, _ := youtube.IsLiveStreamActive(song.URL()); active == true {
			return fmt.Errorf("stream stalled: live stream interrupted")
		}
	}

	return nil
}

func offsetEndState(es *ffmpeg.EndState, frameOffset int) *ffmpeg.EndState {
	if frameOffset == 0 {
		return es
	}

	return &ffmpeg.EndState{
		TotalFrames:      es.TotalFrames - frameOffset,
		Analysis:         es.Analysis,
		TailStartFrame:   es.TailStartFrame - frameOffset,
		SilentTailFrames: es.SilentTailFrames,
	}
}

func playAudio(player *GuildPlayer, song *queue.Song, streamURL string, skipSegments []youtube.SkipSegment, seekTime int, normalization bool, bitrate int, firstFrameCh chan<- struct{}, fade *fadeSettings, announceNext func(*queue.Song)) error {
	logger.Debugf("Entered function for guild: %s", player.GuildID)

	stopCh := player.currentStopChan()

	defer signalPlaybackDone(player)
	defer clearFadeFlags(player)

	part, _ := findNextPart(skipSegments, float64(seekTime)/1000, songSeconds(song))
	guildID := markPlaybackStarted(player, song, part.startMs())

	retries := notifySongStart(guildID, song)

	stream, resumed := adoptPendingStream(player, song, seekTime, fade)

	if retries == 0 {
		go preCacheNext(guildID, bitrate)
	}

	if stream == nil {
		opened, openErr := openPlaybackStream(player, song, streamURL, part, bitrate, normalization, fade)
		if openErr != nil {
			return openErr
		}
		stream = opened
	}

	logger.Debugf("FFmpeg started, setting voice speaking state for guild: %s", guildID)

	logger.Debugf("About to call Speaking(true) for guild: %s", guildID)
	conn := player.currentVoice()
	if conn == nil {
		stream.Stop()
		return fmt.Errorf("voice connection is nil")
	}
	_ = conn.Speaking(true)
	logger.Debugf("Speaking(true) completed for guild: %s", guildID)
	var session *playbackSession
	defer func() {
		player.mu.Lock()
		handingOff := player.PendingStream != nil
		player.mu.Unlock()
		if session != nil {
			conn = session.voice
		}
		if handingOff == false {
			_ = conn.Speaking(false)
		}
	}()

	opusEncoder, encoderErr := acquireOpusEncoder(resumed != nil, resumed, bitrate, guildID)
	if encoderErr != nil {
		stream.Stop()
		return encoderErr
	}

	defer player.transitionArmed.Store(false)

	session = createPlaybackSession(player, song, streamURL, skipSegments, part, stopCh, stream, opusEncoder, resumed, seekTime, normalization, bitrate, fade)
	return session.run(firstFrameCh, announceNext)
}

func signalPlaybackDone(player *GuildPlayer) {
	select {
	case player.PlaybackDone <- struct{}{}:
		logger.Debugf("Signaled PlaybackDone for guild: %s", player.GuildID)
	default:

		select {
		case <-player.PlaybackDone:
		default:
		}
		select {
		case player.PlaybackDone <- struct{}{}:
		default:
		}
	}
}

func clearFadeFlags(player *GuildPlayer) {
	player.mu.Lock()
	player.FadingOut = false
	player.FadingIn = false
	player.mu.Unlock()
}

func markPlaybackStarted(player *GuildPlayer, song *queue.Song, seekTime int) string {
	player.mu.Lock()
	player.Playing = true
	player.Loading = false
	player.FadingOut = false
	player.FadingIn = false
	player.TrimStartMs = 0
	player.TrimEndMs = 0
	player.PlaybackStart = time.Now().Add(-time.Duration(seekTime) * time.Millisecond)
	guildID := player.GuildID
	player.mu.Unlock()

	if err := queue.SetPlaying(guildID, true); err != nil {
		logger.Errorf("Failed to set playing state: %v", err)
	}
	if err := queue.SetLoading(guildID, false); err != nil {
		logger.Errorf("Failed to set loading state: %v", err)
	}

	logger.Debugf("Set playing state for guild: %s", guildID)
	return guildID
}

func notifySongStart(guildID string, song *queue.Song) int {
	playbackRetriesMu.Lock()
	retries := playbackRetries[retryKey(guildID, song.URL())]
	playbackRetriesMu.Unlock()
	if retries == 0 {
		callOnSongStart(guildID)
		logger.Debugf("Called onSongStart callback for guild: %s", guildID)
	} else {
		logger.Debugf("Skipping onSongStart callback (retry %d) for guild: %s", retries, guildID)
	}
	return retries
}

func adoptPendingStream(player *GuildPlayer, song *queue.Song, seekTime int, fade *fadeSettings) (audioStream, *PendingStream) {
	player.mu.Lock()
	pending := player.PendingStream
	player.PendingStream = nil
	player.mu.Unlock()

	if pending == nil {
		return nil, nil
	}
	if song.IsLive() == true || pending.SongID != song.ID() || seekTime != 0 {
		pending.Stream.Stop()
		return nil, nil
	}

	offset := time.Duration(pending.FramesConsumed)*20*time.Millisecond +
		time.Duration(pending.StartOffsetSec*float64(time.Second))
	player.mu.Lock()
	player.PlaybackStart = time.Now().Add(-offset)
	if fade.trimSilence == true {
		player.TrimStartMs = int(pending.StartOffsetSec*1000) + pending.LeadingSkipFrames*20
	}
	player.mu.Unlock()
	logger.Debugf("Resuming handed-off stream for guild: %s", player.GuildID)
	return pending.Stream, pending
}

func createPlaybackSession(player *GuildPlayer, song *queue.Song, streamURL string, skipSegments []youtube.SkipSegment, part songPart, stopCh chan struct{}, stream audioStream, opusEncoder *opus.Encoder, resumed *PendingStream, seekTime int, normalization bool, bitrate int, fade *fadeSettings) *playbackSession {
	resumeMode := resumed != nil
	frameOffset := 0
	baseOffsetMs := part.startMs()
	if resumeMode == true {
		frameOffset = resumed.FramesConsumed
		baseOffsetMs = int(resumed.StartOffsetSec * 1000)
	}

	player.mu.Lock()
	fadeInNext := player.FadeInNext
	player.FadeInNext = false
	player.mu.Unlock()

	session := &playbackSession{
		player:         player,
		song:           song,
		guildID:        player.GuildID,
		streamURL:      streamURL,
		skipSegments:   skipSegments,
		stopCh:         stopCh,
		stream:         stream,
		opusEncoder:    opusEncoder,
		crossfade:      newCrossfadeState(),
		outro:          newOutroState(),
		normalization:  normalization,
		bitrate:        bitrate,
		baseOffsetMs:   baseOffsetMs,
		frameOffset:    frameOffset,
		resumeMode:     resumeMode,
		fade:           *fade,
		volumeBuf:      make([]int16, frameSize*channels),
		opusScratch:    make([]byte, maxOpusFrameBytes),
		skipLeading:    fade.trimSilence == true && resumeMode == false && seekTime == 0,
		heldFadeInGain: 1.0,
		replanAllowed:  true,
	}
	session.enterPart(part)

	if resumeMode == true && resumed.Tail != nil {
		session.activeTail = resumed.Tail
		logger.Debugf("Carrying transition tail into song ID %d for guild: %s", song.ID(), player.GuildID)
	}

	if fade.fadeIn == true && resumeMode == false && (seekTime == 0 || fadeInNext == true) {
		session.fadeInFrames = int(fade.fadeInSec * dsp.FramesPerSecond)
	}
	return session
}
