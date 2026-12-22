package player

import (
	"fmt"
	"math"
	"noraegaori/internal/audio/dsp"
	"time"

	"noraegaori/internal/logger"
	"noraegaori/internal/queue"
)

const stopFadeMargin = 2 * time.Second

type stopFade struct {
	totalFrames  int
	passedFrames int
	done         chan struct{}
	isSongOver   bool
	isSkipped    bool
}

func SetVolume(guildID string, volume float64) error {

	if math.IsNaN(volume) == true || math.IsInf(volume, 0) == true {
		return fmt.Errorf("volume must be a valid number")
	}

	if volume < 0 || volume > 1000 {
		return fmt.Errorf("volume must be between 0 and 1000")
	}

	if err := queue.SetVolume(guildID, volume); err != nil {
		return err
	}

	player := GetPlayer(guildID)
	player.mu.Lock()
	player.Volume = volume / 100.0
	player.mu.Unlock()

	logger.Debugf("Set volume to %g%% for guild: %s", volume, guildID)
	return nil
}

func rampVolumeBeforeStop(guildID string) *stopFade {
	if enabled, err := queue.GetFadeOnStop(guildID); err == nil && enabled == true {
		return rampVolumeDown(guildID, 1)
	}

	player := GetPlayer(guildID)
	player.mu.Lock()
	fadingIn := player.FadingIn
	player.mu.Unlock()
	if fadingIn == false {
		return nil
	}
	if fadeOut, err := queue.GetFadeOut(guildID); err == nil && fadeOut == true {
		return rampVolumeDown(guildID, 1)
	}
	return nil
}

func rampVolumeDown(guildID string, seconds float64) *stopFade {
	player := GetPlayer(guildID)

	player.mu.Lock()
	fade := player.stopFade
	if fade == nil {
		if player.Playing == false || player.Paused == true || player.Volume <= 0 {
			player.mu.Unlock()
			return nil
		}
		fade = &stopFade{
			totalFrames: max(1, int(seconds*dsp.FramesPerSecond)),
			done:        make(chan struct{}),
		}
		player.stopFade = fade
	}
	player.mu.Unlock()

	timeout := time.Duration(fade.totalFrames)*20*time.Millisecond + stopFadeMargin
	select {
	case <-fade.done:
	case <-time.After(timeout):
		player.endStopFade(false)
	}
	return fade
}

func (player *GuildPlayer) nextFrameVolume() (float64, bool) {
	player.mu.Lock()
	defer player.mu.Unlock()

	fade := player.stopFade
	if fade == nil {
		return player.Volume, false
	}
	if fade.passedFrames < fade.totalFrames {
		fade.passedFrames++
		if fade.passedFrames == fade.totalFrames {
			close(fade.done)
		}
	}
	return player.Volume * dsp.QSinOut(float64(fade.passedFrames)/float64(fade.totalFrames)), true
}

func (player *GuildPlayer) endStopFade(isSongOver bool) {
	player.mu.Lock()
	defer player.mu.Unlock()
	player.endStopFadeLocked(isSongOver)
}

func (player *GuildPlayer) endStopFadeLocked(isSongOver bool) {
	fade := player.stopFade
	if fade == nil {
		return
	}
	player.stopFade = nil
	fade.isSongOver = isSongOver
	if fade.passedFrames < fade.totalFrames {
		close(fade.done)
	}
}
