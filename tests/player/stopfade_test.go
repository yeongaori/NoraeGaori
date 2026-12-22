package player_test

import (
	"errors"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"noraegaori/internal/audio/opus"
	"noraegaori/internal/audio/transition"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
	"noraegaori/tests/testutil"
	"noraegaori/tests/testutil/audiotest"
	"noraegaori/tests/testutil/queuetest"
)

func pacedAudioStream(frames int) player.HookAudioStream {
	stream := newFakeStream(1)
	go func() {
		defer close(stream.pcm)
		for range frames {
			select {
			case <-stream.stopChan:
				return
			case stream.pcm <- make([]int16, player.HookFrameSize*player.HookChannels):
				time.Sleep(20 * time.Millisecond)
			}
		}
	}()
	return stream
}

func playPacedSongs(t *testing.T, guildID string, songs int, frames ...int) (chan struct{}, chan player.HookPlayResult) {
	t.Helper()

	stubStreamURL(t, "https://example.invalid/stream", nil)
	stubJoinVoice(t, newMockVoiceConn(), nil)
	opened := make(chan struct{}, 10)
	testutil.Swap(t, player.HookNewAudioStream, func(string, []string, bool, int, func()) (player.HookAudioStream, error) {
		index := min(len(opened), len(frames)-1)
		opened <- struct{}{}
		return pacedAudioStream(frames[index]), nil
	})

	results := make(chan player.HookPlayResult, songs)
	var playing sync.WaitGroup
	playing.Go(func() {
		for range songs {
			results <- player.HookPlaySingleSong(nil, guildID)
		}
	})
	t.Cleanup(playing.Wait)

	for deadline := time.Now().Add(5 * time.Second); len(opened) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) == true {
			t.Fatal("playback session never started")
		}
	}
	return opened, results
}

func fadeOutOver(t *testing.T, guildID string, seconds float64) {
	t.Helper()

	if err := queue.SetFadeOut(guildID, true); err != nil {
		t.Fatal(err)
	}
	if err := queue.SetFadeOutDuration(guildID, seconds); err != nil {
		t.Fatal(err)
	}
}

func TestSeekSparesNextSong(t *testing.T) {
	guildID := "seeksparesnext"
	preparedPlayer(t, guildID, 2)
	fadeOutOver(t, guildID, 0.6)
	opened, results := playPacedSongs(t, guildID, 2, 10, 50)

	if err := player.Seek(guildID, 45000); errors.Is(err, player.ErrSongChanged) == false {
		t.Errorf("Seek returned %v, want %v", err, player.ErrSongChanged)
	}

	<-results
	<-results
	if got := len(opened); got != 2 {
		t.Errorf("opened %d streams, want %d", got, 2)
	}
}

func TestSkipSparesNextSong(t *testing.T) {
	cases := []struct {
		name    string
		guildID string
		frames  int
		skips   int
	}{
		{"the song ends during the fade", "skipsparesended", 10, 1},
		{"two skips share a fade", "skipsparesshared", 70, 2},
	}
	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			preparedPlayer(t, testCase.guildID, 3)
			ids := queuetest.SongIDs(t, testCase.guildID)
			if err := queue.SetFadeOnStop(testCase.guildID, true); err != nil {
				t.Fatal(err)
			}
			_, results := playPacedSongs(t, testCase.guildID, 2, testCase.frames, 150)

			started := time.Now()
			var skips sync.WaitGroup
			for range testCase.skips {
				skips.Go(func() {
					if err := player.Skip(nil, testCase.guildID); err != nil {
						t.Errorf("unexpected skip error: %v", err)
					}
				})
			}
			skips.Wait()

			if got, limit := time.Since(started), 3*time.Second; got >= limit {
				t.Errorf("Skip took %v, want less than %v", got, limit)
			}
			if got, want := queuetest.SongIDs(t, testCase.guildID), ids[1:]; slices.Equal(got, want) == false {
				t.Errorf("song IDs = %v, want %v", got, want)
			}
			<-results
			if got := <-results; got != player.HookPlayContinue {
				t.Errorf("got %v, want playContinue", got)
			}
		})
	}
}

func TestSkipRemovesOnlyItsSong(t *testing.T) {
	guildID := "skiponlyitssong"
	guildPlayer := playingPlayer(t, guildID, 3)
	ids := queuetest.SongIDs(t, guildID)
	stopped := *guildPlayer.HookStopChan()
	var songEnd sync.WaitGroup
	songEnd.Go(func() {
		<-stopped
		if err := queue.RemoveSong(guildID, ids[0]); err != nil {
			t.Error(err)
		}
		guildPlayer.PlaybackDone <- struct{}{}
	})

	if err := player.Skip(nil, guildID); err != nil {
		t.Errorf("unexpected skip error: %v", err)
	}
	songEnd.Wait()

	if got, want := queuetest.SongIDs(t, guildID), ids[1:]; slices.Equal(got, want) == false {
		t.Errorf("song IDs = %v, want %v", got, want)
	}
}

func awaitStopFade(t *testing.T, guildPlayer *player.GuildPlayer) float64 {
	t.Helper()

	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		volume, isStopFading := guildPlayer.HookNextFrameVolume()
		if isStopFading == true {
			return volume
		}
		if time.Now().After(deadline) == true {
			t.Fatalf("frame %d volume = %v, want %v", 1, volume, "a stop fade")
		}
	}
}

func playingPlayer(t *testing.T, guildID string, songs int) *player.GuildPlayer {
	t.Helper()

	guildPlayer := preparedPlayer(t, guildID, songs)
	guildPlayer.HookMu().Lock()
	guildPlayer.Playing = true
	guildPlayer.Volume = 0.5
	guildPlayer.HookMu().Unlock()
	return guildPlayer
}

func advanceToSong(t *testing.T, guildPlayer *player.GuildPlayer, guildID string, nextSongID int) {
	t.Helper()

	q, err := queue.GetQueue(guildID, true)
	if err != nil || q == nil || q.SongCount() == 0 {
		t.Fatalf("queue not ready: %v", err)
	}
	crossfade := player.HookNewCrossfadeState()
	*crossfade.HookNextSongID() = nextSongID
	player.HookAdvanceForAutoMix(guildPlayer, q.SongAt(0), crossfade, nil)
}

func TestStopFadeVolume(t *testing.T) {
	guildID := "stopfadevolume"
	guildPlayer := playingPlayer(t, guildID, 1)

	var fades sync.WaitGroup
	fades.Go(func() { player.HookRampVolumeDown(guildID, 0.08) })
	volumes := make([]float64, 0, 5)
	volumes = append(volumes, awaitStopFade(t, guildPlayer))
	fades.Go(func() { player.HookRampVolumeDown(guildID, 0.08) })
	time.Sleep(50 * time.Millisecond)
	for range 4 {
		volume, _ := guildPlayer.HookNextFrameVolume()
		volumes = append(volumes, volume)
	}
	fades.Wait()

	for i, want := range []float64{0.46194, 0.353553, 0.191342, 0, 0} {
		if math.Abs(volumes[i]-want) > 0.00001 {
			t.Errorf("frame %d volume = %v, want %v", i+1, volumes[i], want)
		}
	}
}

func TestStopFadeTimeout(t *testing.T) {
	guildID := "stopfadetimeout"
	guildPlayer := playingPlayer(t, guildID, 1)

	player.HookRampVolumeDown(guildID, 0.04)

	if got, _ := guildPlayer.HookNextFrameVolume(); got != 0.5 {
		t.Errorf("volume = %v, want %v", got, 0.5)
	}
}

func TestStopFadeNeedsPlayback(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(guildPlayer *player.GuildPlayer)
	}{
		{"stopped", func(guildPlayer *player.GuildPlayer) { guildPlayer.Playing = false }},
		{"paused", func(guildPlayer *player.GuildPlayer) { guildPlayer.Paused = true }},
		{"muted", func(guildPlayer *player.GuildPlayer) { guildPlayer.Volume = 0 }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			guildID := "stopfade" + testCase.name
			guildPlayer := playingPlayer(t, guildID, 1)
			guildPlayer.HookMu().Lock()
			testCase.prepare(guildPlayer)
			guildPlayer.HookMu().Unlock()

			if fade := player.HookRampVolumeDown(guildID, 0.02); fade != nil {
				t.Errorf("a fade started while %s", testCase.name)
			}
		})
	}
}

func TestCrossfadeEndsStopFade(t *testing.T) {
	cases := []struct {
		name    string
		guildID string
		next    int
		want    bool
	}{
		{"the next song is first", "crossfadenext", 1, true},
		{"another song is first", "crossfadeother", 2, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			guildPlayer := playingPlayer(t, testCase.guildID, 3)
			ids := queuetest.SongIDs(t, testCase.guildID)
			isSongOver := make(chan bool, 1)
			go func() { isSongOver <- player.HookRampVolumeDown(testCase.guildID, 1).HookIsSongOver() }()
			awaitStopFade(t, guildPlayer)

			advanceToSong(t, guildPlayer, testCase.guildID, ids[testCase.next])

			if got := <-isSongOver; got != testCase.want {
				t.Errorf("song over = %v, want %v", got, testCase.want)
			}
		})
	}
}

func TestSongEndEndsStopFade(t *testing.T) {
	guildID := "songendstopfade"
	preparedPlayer(t, guildID, 1)
	playPacedSongs(t, guildID, 1, 10)

	fade := player.HookRampVolumeDown(guildID, 0.6)
	if got := fade != nil && fade.HookIsSongOver() == true; got == false {
		t.Errorf("song over = %v, want %v", got, true)
	}
}

func TestQueueEndDuringStopFade(t *testing.T) {
	t.Run("skip", func(t *testing.T) {
		guildID := "queueendskip"
		preparedPlayer(t, guildID, 1)
		if err := queue.SetFadeOnStop(guildID, true); err != nil {
			t.Fatal(err)
		}
		playPacedSongs(t, guildID, 1, 10)

		if err := player.Skip(nil, guildID); errors.Is(err, player.ErrQueueEmpty) == false {
			t.Errorf("Skip returned %v, want %v", err, player.ErrQueueEmpty)
		}
	})
	t.Run("seek", func(t *testing.T) {
		guildID := "queueendseek"
		preparedPlayer(t, guildID, 1)
		fadeOutOver(t, guildID, 0.6)
		playPacedSongs(t, guildID, 1, 10)

		if err := player.Seek(guildID, 5000); errors.Is(err, player.ErrNotPlaying) == false {
			t.Errorf("Seek returned %v, want %v", err, player.ErrNotPlaying)
		}
	})
}

func TestSkipKeepsCrossfadeTarget(t *testing.T) {
	cases := []struct {
		name    string
		guildID string
		skip    func(session *discordgo.Session, guildID string) error
	}{
		{"skip", "skipcrossfade", player.Skip},
		{"skip to", "skiptocrossfade", player.SkipTo},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			guildPlayer := playingPlayer(t, testCase.guildID, 2)
			ids := queuetest.SongIDs(t, testCase.guildID)
			if err := queue.SetFadeOnStop(testCase.guildID, true); err != nil {
				t.Fatal(err)
			}

			var skip sync.WaitGroup
			skip.Go(func() {
				if err := testCase.skip(nil, testCase.guildID); err != nil {
					t.Errorf("unexpected skip error: %v", err)
				}
			})
			awaitStopFade(t, guildPlayer)
			advanceToSong(t, guildPlayer, testCase.guildID, ids[1])
			skip.Wait()

			guildPlayer.HookMu().Lock()
			defer guildPlayer.HookMu().Unlock()
			select {
			case <-*guildPlayer.HookStopChan():
				t.Errorf("%s stopped the started target", testCase.name)
			default:
			}
		})
	}
}

func TestSkipToKeepsStartedTarget(t *testing.T) {
	guildID := "skiptostarted"
	preparedPlayer(t, guildID, 4)
	ids := queuetest.SongIDs(t, guildID)
	if err := queue.SetFadeOnStop(guildID, true); err != nil {
		t.Fatal(err)
	}
	_, results := playPacedSongs(t, guildID, 2, 10, 70)

	if err := queue.SkipToSong(guildID, ids[2]); err != nil {
		t.Fatal(err)
	}
	if err := player.SkipTo(nil, guildID); err != nil {
		t.Errorf("unexpected skip error: %v", err)
	}

	for range 2 {
		if got := <-results; got != player.HookPlayContinue {
			t.Errorf("got %v, want playContinue", got)
		}
	}
}

func TestSetVolumeDuringStopFade(t *testing.T) {
	guildID := "volumestopfade"
	guildPlayer := preparedPlayer(t, guildID, 1)
	fadeOutOver(t, guildID, 0.6)
	opened, _ := playPacedSongs(t, guildID, 1, 100, 50)

	var seek sync.WaitGroup
	seek.Go(func() {
		if err := player.Seek(guildID, 5000); err != nil {
			t.Errorf("Seek returned %v, want nil", err)
		}
	})
	time.Sleep(300 * time.Millisecond)
	if err := player.SetVolume(guildID, 10); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)

	guildPlayer.HookMu().Lock()
	got := guildPlayer.Volume
	guildPlayer.HookMu().Unlock()
	if want := 0.1; got != want {
		t.Errorf("volume = %v, want %v", got, want)
	}
	seek.Wait()

	for deadline := time.Now().Add(5 * time.Second); len(opened) < 2; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) == true {
			t.Fatalf("playback was never restarted after %s", "the seek")
		}
	}
	if got, _ := guildPlayer.HookNextFrameVolume(); got != 0.1 {
		t.Errorf("volume = %v, want %v", got, 0.1)
	}
}

func TestSeekDuringFadeOut(t *testing.T) {
	guildID := "seekfadeout"
	guildPlayer := preparedPlayer(t, guildID, 1)
	fadeOutOver(t, guildID, 3)
	guildPlayer.HookMu().Lock()
	guildPlayer.Playing = true
	guildPlayer.FadingOut = true
	guildPlayer.HookMu().Unlock()

	started := time.Now()
	if err := player.Seek(guildID, 5000); err != nil {
		t.Fatalf("Seek returned %v, want nil", err)
	}
	if got, limit := time.Since(started), 2*time.Second; got >= limit {
		t.Errorf("Seek took %v, want less than %v", got, limit)
	}

	q, err := queue.GetQueue(guildID, true)
	if err != nil || q == nil || q.SongCount() == 0 {
		t.Fatalf("queue not ready: %v", err)
	}
	if got, want := q.SongAt(0).SeekTime(), 5000; got != want {
		t.Errorf("seek time = %d, want %d", got, want)
	}
}

func TestFinishOnDrainFadesOut(t *testing.T) {
	const frames = 1000
	guildID := "drainstopfade"
	guildPlayer := preparedPlayer(t, guildID, 1)
	guildPlayer.HookMu().Lock()
	guildPlayer.Playing = true
	guildPlayer.Volume = 1
	guildPlayer.HookMu().Unlock()

	encoder, err := opus.NewEncoder(player.HookFrameRate, player.HookChannels)
	if err != nil {
		t.Fatalf("opus encoder: %v", err)
	}
	next := newFakeStream(frames)
	tone := &audiotest.ToneGenerator{Frequency: 440, Amplitude: 12000}
	for range frames {
		frame := make([]int16, player.HookFrameSize*player.HookChannels)
		tone.Fill(frame)
		next.pcm <- frame
	}
	recipe := transition.DefaultRecipe()
	crossfade := player.HookNewCrossfadeState()
	*crossfade.HookArmed() = true
	*crossfade.HookBStream() = next
	*crossfade.HookCrossfadeFrames() = frames
	*crossfade.HookProcessor() = transition.NewProcessor(&recipe, &transition.Window{Frames: frames, PeriodSec: 0.5, Bars: 4})

	var fade sync.WaitGroup
	fade.Go(func() { player.HookRampVolumeDown(guildID, 0.2) })
	time.Sleep(50 * time.Millisecond)
	if _, err := crossfade.HookFinishOnDrain(guildPlayer, newMockVoiceConn(), encoder); err != nil {
		t.Fatal(err)
	}
	fade.Wait()

	if got := slices.Max(*crossfade.HookMixBuf()); got != 0 {
		t.Errorf("last frame peak = %d, want %d", got, 0)
	}
}
