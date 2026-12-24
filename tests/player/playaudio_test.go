package player_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"noraegaori/internal/audio/ffmpeg"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
	"noraegaori/tests/testutil"
)

func boundedAudioStream(frames int) player.HookAudioStream {
	s := newFakeStream(ffmpeg.BufSize)
	s.sendFrames(frames)
	return s
}

func createBaselinePlayer(t *testing.T, guildID string, stream func() player.HookAudioStream) (*player.GuildPlayer, *mockVoiceConn, *queue.Song) {
	t.Helper()

	setupPlayerDB(t, guildID, 1)

	guildPlayer := player.GetPlayer(guildID)
	mock := newMockVoiceConn()

	guildPlayer.HookMu().Lock()
	guildPlayer.VoiceConn = mock
	*guildPlayer.HookStopChan() = make(chan struct{})
	guildPlayer.PendingStream = nil
	guildPlayer.HookMu().Unlock()

	testutil.Swap(t, player.HookNewAudioStream, func(_ string, args []string, collectTail bool, _ int, _ func()) (player.HookAudioStream, error) {
		return stream(), nil
	})

	q, err := queue.GetQueue(guildID, true)
	if err != nil || q == nil || q.SongCount() == 0 {
		t.Fatalf("queue not ready: %v", err)
	}

	return guildPlayer, mock, q.SongAt(0)
}

func runPlayAudio(t *testing.T, guildPlayer *player.GuildPlayer, song *queue.Song, firstFrameCh chan struct{}) error {
	t.Helper()

	done := make(chan error, 1)
	go func() {
		done <- player.HookPlayAudio(guildPlayer, song, "fake://url", nil, 0, false, 128000, firstFrameCh, &player.HookFadeSettings{}, func(*queue.Song) {})
	}()

	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("playAudio did not return")
		return nil
	}
}

func TestPlayAudioNaturalEnd(t *testing.T) {
	guildPlayer, _, song := createBaselinePlayer(t, "charend", func() player.HookAudioStream { return boundedAudioStream(5) })

	if err := runPlayAudio(t, guildPlayer, song, make(chan struct{}, 1)); err != nil {
		t.Errorf("got %v, want nil when the stream ends after sending frames", err)
	}
}

func TestPlayAudioEmptyStream(t *testing.T) {
	guildPlayer, _, song := createBaselinePlayer(t, "charempty", func() player.HookAudioStream { return boundedAudioStream(0) })

	err := runPlayAudio(t, guildPlayer, song, make(chan struct{}, 1))
	if err == nil {
		t.Fatal("got nil, want an error when the stream produced no frames")
	}
	if strings.Contains(err.Error(), "no audio frames") == false {
		t.Errorf("got %v, want an error naming the absent frames", err)
	}
}

func TestPlayAudioNeedsVoice(t *testing.T) {
	guildPlayer, _, song := createBaselinePlayer(t, "charnovc", func() player.HookAudioStream { return boundedAudioStream(5) })

	guildPlayer.HookMu().Lock()
	guildPlayer.VoiceConn = nil
	guildPlayer.HookMu().Unlock()

	err := runPlayAudio(t, guildPlayer, song, make(chan struct{}, 1))
	if err == nil || strings.Contains(err.Error(), "voice connection is nil") == false {
		t.Errorf("got %v, want a nil-voice-connection error", err)
	}
}

func TestPlayAudioBufSize(t *testing.T) {
	guildPlayer, _, song := createBaselinePlayer(t, "bufsize", fakeAudioStream)
	guildPlayer.HookMu().Lock()
	guildPlayer.VoiceConn = nil
	guildPlayer.HookMu().Unlock()

	opened := 0
	testutil.Swap(t, player.HookNewAudioStream, func(_ string, _ []string, _ bool, bufSize int, _ func()) (player.HookAudioStream, error) {
		opened = bufSize
		return fakeAudioStream(), nil
	})

	cases := []struct {
		name string
		fade player.HookFadeSettingsFields
		want int
	}{
		{name: "no effects", want: 500},
		{name: "fade-in", fade: player.HookFadeSettingsFields{FadeIn: true}, want: 500},
		{name: "fade-out", fade: player.HookFadeSettingsFields{FadeOut: true}, want: 2000},
		{name: "crossfade", fade: player.HookFadeSettingsFields{Crossfade: true}, want: 2000},
		{name: "automix", fade: player.HookFadeSettingsFields{AutoMix: true}, want: 2000},
		{name: "trim silence", fade: player.HookFadeSettingsFields{TrimSilence: true}, want: 2000},
	}

	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			opened = 0
			err := player.HookPlayAudio(guildPlayer, song, "fake://url", nil, 0, false, 128000, make(chan struct{}, 1), player.HookCreateFadeSettings(&tc.fade), func(*queue.Song) {})
			if err == nil || strings.Contains(err.Error(), "voice connection is nil") == false {
				t.Fatalf("got %v, want a nil-voice-connection error", err)
			}
			if opened != tc.want {
				t.Errorf("buffer size = %d, want %d", opened, tc.want)
			}
		})
	}
}

func TestPlayAudioSpeaking(t *testing.T) {
	guildPlayer, mock, song := createBaselinePlayer(t, "charspeak", func() player.HookAudioStream { return boundedAudioStream(5) })

	if err := runPlayAudio(t, guildPlayer, song, make(chan struct{}, 1)); err != nil {
		t.Fatalf("playAudio returned %v, want nil", err)
	}

	mock.mu.Lock()
	speaking := append([]bool(nil), mock.speaking...)
	mock.mu.Unlock()

	if len(speaking) < 2 {
		t.Fatalf("got %d Speaking calls, want at least an on and an off", len(speaking))
	}
	if speaking[0] == false {
		t.Error("the first Speaking call was false, want playback to open with Speaking(true)")
	}
	if speaking[len(speaking)-1] == true {
		t.Error("the last Speaking call was true, want playback to close with Speaking(false)")
	}
	if mock.disconnectCount() != 0 {
		t.Errorf("got %d disconnects, want playAudio to leave the voice connection open", mock.disconnectCount())
	}
}

func TestPlayAudioSignalsPlaybackDone(t *testing.T) {
	guildPlayer, _, song := createBaselinePlayer(t, "chardone", func() player.HookAudioStream { return boundedAudioStream(5) })

	if err := runPlayAudio(t, guildPlayer, song, make(chan struct{}, 1)); err != nil {
		t.Fatalf("playAudio returned %v, want nil", err)
	}

	select {
	case <-guildPlayer.PlaybackDone:
	case <-time.After(2 * time.Second):
		t.Error("playAudio returned without signalling PlaybackDone")
	}
}

func TestPlayAudioClearsState(t *testing.T) {
	guildPlayer, _, song := createBaselinePlayer(t, "charstate", func() player.HookAudioStream { return boundedAudioStream(5) })

	guildPlayer.HookMu().Lock()
	guildPlayer.FadingIn = true
	guildPlayer.FadingOut = true
	guildPlayer.HookMu().Unlock()
	guildPlayer.HookTransitionArmed().Store(true)

	if err := runPlayAudio(t, guildPlayer, song, make(chan struct{}, 1)); err != nil {
		t.Fatalf("playAudio returned %v, want nil", err)
	}

	guildPlayer.HookMu().Lock()
	fadingIn, fadingOut := guildPlayer.FadingIn, guildPlayer.FadingOut
	guildPlayer.HookMu().Unlock()

	if fadingIn == true {
		t.Error("FadingIn was left set after playAudio returned")
	}
	if fadingOut == true {
		t.Error("FadingOut was left set after playAudio returned")
	}
	if guildPlayer.HookTransitionArmed().Load() == true {
		t.Error("transitionArmed was left set after playAudio returned")
	}
}

func TestPlayAudioFirstFrameOnce(t *testing.T) {
	guildPlayer, _, song := createBaselinePlayer(t, "charfirst", func() player.HookAudioStream { return boundedAudioStream(10) })

	firstFrame := make(chan struct{}, 4)
	if err := runPlayAudio(t, guildPlayer, song, firstFrame); err != nil {
		t.Fatalf("playAudio returned %v, want nil", err)
	}

	if len(firstFrame) != 1 {
		t.Errorf("got %d first-frame signals, want exactly 1", len(firstFrame))
	}
}

func TestPlayAudioMarksPlaying(t *testing.T) {
	guildPlayer, _, song := createBaselinePlayer(t, "charplaying", func() player.HookAudioStream { return boundedAudioStream(30) })

	observed := make(chan bool, 1)
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) == true {
			guildPlayer.HookMu().Lock()
			playing, loading := guildPlayer.Playing, guildPlayer.Loading
			guildPlayer.HookMu().Unlock()
			if playing == true && loading == false {
				observed <- true
				return
			}
			time.Sleep(time.Millisecond)
		}
		observed <- false
	}()

	if err := runPlayAudio(t, guildPlayer, song, make(chan struct{}, 1)); err != nil {
		t.Fatalf("playAudio returned %v, want nil", err)
	}

	if <-observed == false {
		t.Error("playAudio never reported the player as playing and not loading")
	}
}

func drainedStream(t *testing.T, streamErr error) *fakeStream {
	t.Helper()

	s := newFakeStream(0)
	if streamErr != nil {
		s.errs <- streamErr
	}
	return s
}

func TestClassifyDrainStreamError(t *testing.T) {
	want := errors.New("ffmpeg exploded")
	stream := drainedStream(t, want)

	got := player.HookClassifyDrain(stream, queue.CreateSong(&queue.SongFields{}), 100, 0, false)
	if errors.Is(got, want) == false {
		t.Errorf("got %v, want the stream error", got)
	}
}

func TestClassifyDrainNormalEnd(t *testing.T) {
	stream := drainedStream(t, nil)

	if err := player.HookClassifyDrain(stream, queue.CreateSong(&queue.SongFields{}), 500, 0, false); err != nil {
		t.Errorf("got %v, want nil after frames were sent", err)
	}
}

func TestClassifyDrainSilentStream(t *testing.T) {
	stream := drainedStream(t, nil)

	err := player.HookClassifyDrain(stream, queue.CreateSong(&queue.SongFields{}), 0, 0, false)
	if err == nil {
		t.Fatal("got nil, want an error when no frames were sent")
	}
	if strings.Contains(err.Error(), "no audio frames") == false {
		t.Errorf("got %v, want an error naming the absent frames", err)
	}
}

func TestClassifyDrainEmptyHandoff(t *testing.T) {
	stream := drainedStream(t, nil)
	stream.setEndState(&ffmpeg.EndState{})

	if err := player.HookClassifyDrain(stream, queue.CreateSong(&queue.SongFields{}), 0, 10, true); err != nil {
		t.Errorf("got %v, want nil when a handoff resumed past the end", err)
	}
}

func TestClassifyDrainNoEndState(t *testing.T) {
	stream := drainedStream(t, nil)

	if err := player.HookClassifyDrain(stream, queue.CreateSong(&queue.SongFields{}), 0, 10, true); err == nil {
		t.Error("got nil, want an error when the handoff carried no end state")
	}
}

func TestClassifyDrainPrefersError(t *testing.T) {
	want := errors.New("ffmpeg died early")
	stream := drainedStream(t, want)

	got := player.HookClassifyDrain(stream, queue.CreateSong(&queue.SongFields{}), 0, 0, false)
	if errors.Is(got, want) == false {
		t.Errorf("got %v, want the stream error to win over the frame-count check", got)
	}
}

func TestOffsetEndStateUnshifted(t *testing.T) {
	original := &ffmpeg.EndState{TotalFrames: 100, TailStartFrame: 80, SilentTailFrames: 5}

	if got := player.HookOffsetEndState(original, 0); got != original {
		t.Errorf("offset %d returned a copy, want the original untouched", 0)
	}
}

func TestOffsetEndStateShifts(t *testing.T) {
	original := &ffmpeg.EndState{TotalFrames: 100, TailStartFrame: 80, SilentTailFrames: 5}

	got := player.HookOffsetEndState(original, 30)

	if got == original {
		t.Fatal("the original end state was mutated in place")
	}
	if got.TotalFrames != 70 {
		t.Errorf("totalFrames = %d, want 70", got.TotalFrames)
	}
	if got.TailStartFrame != 50 {
		t.Errorf("tailStartFrame = %d, want 50", got.TailStartFrame)
	}
	if got.SilentTailFrames != 5 {
		t.Errorf("silentTailFrames = %d, want it carried through unchanged", got.SilentTailFrames)
	}
	if original.TotalFrames != 100 || original.TailStartFrame != 80 {
		t.Error("the original end state was modified")
	}

	later := player.HookOffsetEndState(original, -30)
	if later.TotalFrames != 130 {
		t.Errorf("totalFrames = %d, want 130", later.TotalFrames)
	}
	if later.TailStartFrame != 110 {
		t.Errorf("tailStartFrame = %d, want 110", later.TailStartFrame)
	}
}

func TestFadeInGainAtNoWindow(t *testing.T) {
	for _, frames := range []int{0, -1} {
		gain, active := player.HookFadeInGainAt(10, 0, frames)
		if active == true {
			t.Errorf("frames=%d reported an active fade-in", frames)
		}
		if gain != 1.0 {
			t.Errorf("frames=%d returned gain %g, want unity", frames, gain)
		}
	}
}

func TestFadeInGainAtRange(t *testing.T) {
	const start, frames = 100, 50

	if gain, active := player.HookFadeInGainAt(start, start, frames); active == false || gain != 0 {
		t.Errorf("at the first frame got (%g, %v), want (0, true)", gain, active)
	}

	mid, active := player.HookFadeInGainAt(start+frames/2, start, frames)
	if active == false {
		t.Fatal("the midpoint reported an inactive fade-in")
	}
	if mid <= 0 || mid >= 1 {
		t.Errorf("midpoint gain %g, want strictly between 0 and 1", mid)
	}

	if _, active := player.HookFadeInGainAt(start+frames, start, frames); active == true {
		t.Error("the frame past the window still reported an active fade-in")
	}
}

func TestFadeInGainAtMonotonic(t *testing.T) {
	const start, frames = 0, 64

	previous := -1.0
	for frame := start; frame < start+frames; frame++ {
		gain, active := player.HookFadeInGainAt(frame, start, frames)
		if active == false {
			t.Fatalf("frame %d reported an inactive fade-in inside the window", frame)
		}
		if gain < previous {
			t.Errorf("frame %d gain %g dropped below the previous %g", frame, gain, previous)
		}
		if gain < 0 || gain > 1 {
			t.Errorf("frame %d gain %g is outside [0,1]", frame, gain)
		}
		previous = gain
	}
}

func TestFadeOutGainAtEarly(t *testing.T) {
	gain, active := player.HookFadeOutGainAt(10, 100, 50)
	if active == true {
		t.Error("a frame before the window reported an active fade-out")
	}
	if gain != 1.0 {
		t.Errorf("got gain %g before the window, want unity", gain)
	}

	if _, active := player.HookFadeOutGainAt(200, 100, 0); active == true {
		t.Error("a zero-length window reported an active fade-out")
	}
}

func TestFadeOutGainAtRange(t *testing.T) {
	const start, frames = 100, 50

	if gain, active := player.HookFadeOutGainAt(start, start, frames); active == false || gain != 1 {
		t.Errorf("at the first frame got (%g, %v), want (1, true)", gain, active)
	}

	end, active := player.HookFadeOutGainAt(start+frames, start, frames)
	if active == false {
		t.Fatal("the final frame reported an inactive fade-out")
	}
	if end != 0 {
		t.Errorf("final gain %g, want 0", end)
	}
}

func TestFadeOutGainAtMonotonic(t *testing.T) {
	const start, frames = 0, 64

	previous := math.Inf(1)
	for frame := start; frame <= start+frames; frame++ {
		gain, active := player.HookFadeOutGainAt(frame, start, frames)
		if active == false {
			t.Fatalf("frame %d reported an inactive fade-out inside the window", frame)
		}
		if gain > previous {
			t.Errorf("frame %d gain %g rose above the previous %g", frame, gain, previous)
		}
		if gain < 0 || gain > 1 {
			t.Errorf("frame %d gain %g is outside [0,1]", frame, gain)
		}
		previous = gain
	}
}

func TestFadeGainsClamp(t *testing.T) {
	if gain, active := player.HookFadeInGainAt(-10, 0, 50); active == false || gain != 0 {
		t.Errorf("a frame before the fade-in start gave (%g, %v), want (0, true)", gain, active)
	}

	if gain, active := player.HookFadeOutGainAt(1000, 100, 50); active == false || gain != 0 {
		t.Errorf("a frame far past the fade-out end gave (%g, %v), want (0, true)", gain, active)
	}
}

func TestFadeGainsComplementary(t *testing.T) {
	const frames = 32

	for frame := 0; frame < frames; frame++ {
		in, _ := player.HookFadeInGainAt(frame, 0, frames)
		out, _ := player.HookFadeOutGainAt(frame, 0, frames)

		if math.Abs((in*in)+(out*out)-1) > 1e-9 {
			t.Errorf("frame %d: fade-in %g and fade-out %g are not equal-power complements", frame, in, out)
		}
	}
}
