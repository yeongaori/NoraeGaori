package player_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"noraegaori/internal/audio/ffmpeg"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
	"noraegaori/internal/youtube"
	"noraegaori/tests/testutil"
)

var errFakeStream = errors.New("fake stream failure")

func seedCrossfadeQueue(t *testing.T, guildID string) *queue.Queue {
	t.Helper()

	setupPlayerDB(t, guildID, 2)

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("failed to read the seeded queue: %v", err)
	}
	if q.SongCount() < 2 {
		t.Fatalf("got %d songs, want 2", q.SongCount())
	}
	return q
}

func seedQueueWithNext(t *testing.T, guildID string, next *queue.Song) *queue.Queue {
	t.Helper()

	setupPlayerDB(t, guildID, 1)

	if err := queue.AddSong(guildID, next, -1); err != nil {
		t.Fatalf("failed to add the next song: %v", err)
	}

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("failed to read the seeded queue: %v", err)
	}
	if q.SongCount() < 2 {
		t.Fatalf("got %d songs, want 2", q.SongCount())
	}
	return q
}

func cacheNextStreamURL(t *testing.T, guildID string, songID int, url string) {
	t.Helper()

	cacheKey := fmt.Sprintf("%s_%d", guildID, songID)
	player.HookPreCacheStoreMu.Lock()
	(*player.HookPreCacheStore)[cacheKey] = &player.PreCache{StreamURL: url, SongID: songID, Timestamp: time.Now()}
	player.HookPreCacheStoreMu.Unlock()

	t.Cleanup(func() {
		player.HookPreCacheStoreMu.Lock()
		delete(*player.HookPreCacheStore, cacheKey)
		player.HookPreCacheStoreMu.Unlock()
	})
}

func stubAudioStream(t *testing.T) player.HookAudioStream {
	t.Helper()

	stream := newFakeStream(0)

	testutil.Swap(t, player.HookNewAudioStream, func(_ string, _ []string, _ bool, bufSize int, _ func()) (player.HookAudioStream, error) {
		if bufSize != ffmpeg.BufSize {
			t.Errorf("buffer size = %d, want %d", bufSize, ffmpeg.BufSize)
		}
		return stream, nil
	})

	return stream
}

func failingAudioStream(t *testing.T) {
	t.Helper()

	testutil.Swap(t, player.HookNewAudioStream, func(string, []string, bool, int, func()) (player.HookAudioStream, error) { return nil, errFakeStream })
}

func crossfadeFade() *player.HookFadeSettings {
	return player.HookCreateFadeSettings(&player.HookFadeSettingsFields{Crossfade: true, CrossfadeSec: 6, RepeatMode: queue.RepeatOff})
}

func crossfadeEndState() *ffmpeg.EndState {
	return &ffmpeg.EndState{TotalFrames: 9000, TailStartFrame: 8000}
}

func TestCrossfadePlanFrameMath(t *testing.T) {
	guildID := "planarm"
	q := seedCrossfadeQueue(t, guildID)
	cacheNextStreamURL(t, guildID, q.SongAt(1).ID(), "https://example.invalid/next")

	guildPlayer := player.GetPlayer(guildID)
	cs := player.HookNewCrossfadeState()
	*cs.HookArmed() = false

	if planned := cs.HookPlan(guildPlayer, crossfadeEndState(), 100, 0, crossfadeFade(), false, 128000); planned == false {
		t.Fatal("plan returned false, want an armed crossfade")
	}

	if *cs.HookArmed() == false {
		t.Error("plan reported success but did not arm")
	}
	if *cs.HookAutoMix() == true {
		t.Error("a crossfade-only plan was marked as automix")
	}
	if *cs.HookCrossfadeFrames() != 300 {
		t.Errorf("got %d crossfade frames, want 300 for 6s at 50fps", *cs.HookCrossfadeFrames())
	}
	if *cs.HookTransitionFrame() != 8700 {
		t.Errorf("got transition frame %d, want 8700 (9000 total minus 300 crossfade)", *cs.HookTransitionFrame())
	}
	if *cs.HookTotalFrames() != 9000 {
		t.Errorf("got total frames %d, want the effective end 9000", *cs.HookTotalFrames())
	}
	if *cs.HookMinUsableFrames() != player.HookMinUsableCrossfadeFrames {
		t.Errorf("got %d min usable frames, want %d", *cs.HookMinUsableFrames(), player.HookMinUsableCrossfadeFrames)
	}
	if *cs.HookSlideFrames() != player.HookFallbackSlideFrames {
		t.Errorf("got %d slide frames, want the fallback %d without analysis", *cs.HookSlideFrames(), player.HookFallbackSlideFrames)
	}
	if *cs.HookNextSongID() != q.SongAt(1).ID() {
		t.Errorf("got next song ID %d, want %d", *cs.HookNextSongID(), q.SongAt(1).ID())
	}
	if *cs.HookGuildID() != guildID {
		t.Errorf("got guild ID %q, want %q", *cs.HookGuildID(), guildID)
	}
	if *cs.HookBitrate() != 128000 {
		t.Errorf("got bitrate %d, want 128000", *cs.HookBitrate())
	}
	if *cs.HookProcessor() == nil {
		t.Fatal("no transition processor was built")
	}
	if aGain, bGain := (*cs.HookProcessor()).Gains(0.5); aGain == 1 && bGain == 1 {
		t.Error("crossfade gains were flat, want fade.crossfade to shape them")
	}
	if *cs.HookBeatLoop() != nil {
		t.Error("a loop-free recipe armed a beat loop")
	}
}

func TestCrossfadePlanTrimsTail(t *testing.T) {
	guildID := "plantrim"
	q := seedCrossfadeQueue(t, guildID)
	cacheNextStreamURL(t, guildID, q.SongAt(1).ID(), "https://example.invalid/next")

	es := crossfadeEndState()
	es.SilentTailFrames = 500

	cs := player.HookNewCrossfadeState()
	if planned := cs.HookPlan(player.GetPlayer(guildID), es, 100, 0, crossfadeFade(), false, 128000); planned == false {
		t.Fatal("plan returned false, want an armed crossfade")
	}

	if *cs.HookTotalFrames() != 8500 {
		t.Errorf("got total frames %d, want 8500 with 500 silent tail frames trimmed", *cs.HookTotalFrames())
	}
	if *cs.HookTransitionFrame() != 8200 {
		t.Errorf("got transition frame %d, want 8200", *cs.HookTransitionFrame())
	}
}

func TestCrossfadePlanClamps(t *testing.T) {
	guildID := "planclamp"
	q := seedCrossfadeQueue(t, guildID)
	cacheNextStreamURL(t, guildID, q.SongAt(1).ID(), "https://example.invalid/next")

	cs := player.HookNewCrossfadeState()
	if planned := cs.HookPlan(player.GetPlayer(guildID), crossfadeEndState(), 8699, 0, crossfadeFade(), false, 128000); planned == false {
		t.Fatal("plan returned false, want an armed crossfade at the boundary")
	}

	if *cs.HookTransitionFrame() != 8700 {
		t.Errorf("got transition frame %d, want 8700", *cs.HookTransitionFrame())
	}
}

func planNextStream(t *testing.T, guildID string, sentFrames int, fade *player.HookFadeSettings, normalization bool) (*player.GuildPlayer, *player.HookCrossfadeState) {
	t.Helper()

	q := seedCrossfadeQueue(t, guildID)
	cacheNextStreamURL(t, guildID, q.SongAt(1).ID(), "https://example.invalid/next")
	guildPlayer := player.GetPlayer(guildID)
	cs := player.HookNewCrossfadeState()
	if planned := cs.HookPlan(guildPlayer, crossfadeEndState(), sentFrames, 0, fade, normalization, 128000); planned == false {
		t.Fatal("plan returned false, want an armed crossfade")
	}
	return guildPlayer, cs
}

func TestNextStreamStartsLate(t *testing.T) {
	cases := []struct {
		name       string
		sentFrames int
		frames     []int
		want       []int
	}{
		{name: "planned early", sentFrames: 100, frames: []int{100, 8199, 8200, 8201, 8699}, want: []int{0, 0, 1, 1, 1}},
		{name: "planned close to the transition", sentFrames: 8600, frames: []int{8600, 8601}, want: []int{1, 1}},
	}

	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			stream := newFakeStream(0)
			opened := 0
			testutil.Swap(t, player.HookNewAudioStream, func(_ string, args []string, _ bool, bufSize int, _ func()) (player.HookAudioStream, error) {
				if bufSize != ffmpeg.BufSize {
					t.Errorf("buffer size = %d, want %d", bufSize, ffmpeg.BufSize)
				}
				if argumentAfter(args, "-i") == "https://example.invalid/next" {
					opened++
				}
				return stream, nil
			})
			guildPlayer, cs := planNextStream(t, "startslate"+strconv.Itoa(i), tc.sentFrames, crossfadeFade(), false)

			for j, frame := range tc.frames {
				if _, err := cs.HookConsume(guildPlayer, frame); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if opened != tc.want[j] {
					t.Errorf("opened %d streams at frame %d, want %d", opened, frame, tc.want[j])
				}
			}
			if *cs.HookBStream() != stream {
				t.Error("the planned state does not hold the stream that was started")
			}

			cs.HookAbort()
			select {
			case <-stream.stopChan:
			default:
				t.Errorf("next stream stopped: got %v, want %v", false, true)
			}
		})
	}
}

func TestNextStreamFollowsSettings(t *testing.T) {
	cases := []struct {
		name            string
		fade            player.HookFadeSettingsFields
		normalization   bool
		wantCollectTail bool
	}{
		{name: "crossfade only", fade: player.HookFadeSettingsFields{Crossfade: true, CrossfadeSec: 6}},
		{name: "automix", fade: player.HookFadeSettingsFields{AutoMix: true, AutoMixBeats: 64}, wantCollectTail: true},
		{name: "trimmed silence", fade: player.HookFadeSettingsFields{Crossfade: true, CrossfadeSec: 6, TrimSilence: true}, wantCollectTail: true},
		{name: "normalization", fade: player.HookFadeSettingsFields{Crossfade: true, CrossfadeSec: 6}, normalization: true},
	}

	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			testutil.Swap(t, player.HookNewAudioStream, func(_ string, args []string, collectTail bool, _ int, _ func()) (player.HookAudioStream, error) {
				if collectTail != tc.wantCollectTail {
					t.Errorf("collect tail = %v, want %v", collectTail, tc.wantCollectTail)
				}
				if got := strings.Contains(argumentAfter(args, "-af"), "dynaudnorm"); got != tc.normalization {
					t.Errorf("normalized = %v, want %v", got, tc.normalization)
				}
				return newFakeStream(0), nil
			})
			tc.fade.RepeatMode = queue.RepeatOff
			guildPlayer, cs := planNextStream(t, "nextsettings"+strconv.Itoa(i), 100, player.HookCreateFadeSettings(&tc.fade), tc.normalization)

			if _, err := cs.HookConsume(guildPlayer, *cs.HookTransitionFrame()-1); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if *cs.HookBStream() == nil {
				t.Error("the planned state does not hold the stream that was started")
			}
		})
	}
}

func TestNextStreamFailedStart(t *testing.T) {
	failingAudioStream(t)
	guildPlayer, cs := planNextStream(t, "startfails", 100, crossfadeFade(), false)

	for _, frame := range []int{8199, 8200, 8700} {
		if _, err := cs.HookConsume(guildPlayer, frame); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if want := frame >= 8200; *cs.HookCancelled() != want || *cs.HookArmed() == want {
			t.Errorf("cancelled = %v, want %v", *cs.HookCancelled(), want)
		}
	}
}

func TestRefetchNextStreamSkipsCache(t *testing.T) {
	guildID := "refetchnext"
	next := seedCrossfadeQueue(t, guildID).SongAt(1)
	runs := countYtDlpRuns(t, next.URL())
	if _, err := youtube.GetStreamURLContext(context.Background(), next.URL(), false, 128000); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	stubAudioStream(t)

	cs := player.HookNewCrossfadeState()
	*cs.HookGuildID() = guildID
	*cs.HookNextSongID() = next.ID()
	*cs.HookBitrate() = 128000
	cs.HookRefetchNextStream(player.GetPlayer(guildID))
	waitUntil(t, func() bool { return cs.HookBRefetch().Load() != nil }, "the next stream was never reopened")

	if got := runs.Load(); got != 2 {
		t.Errorf("yt-dlp ran %d times, want %d", got, 2)
	}
}

type crossfadeGuardCase struct {
	name       string
	fade       *player.HookFadeSettings
	endState   *ffmpeg.EndState
	sentFrames int
	cacheURL   string
	mutate     func(cs *player.HookCrossfadeState)
}

func checkCrossfadeGuard(t *testing.T, guildID string, nextID int, testCase *crossfadeGuardCase) {
	t.Helper()

	if testCase.cacheURL != "" {
		cacheNextStreamURL(t, guildID, nextID, testCase.cacheURL)
	}

	es := testCase.endState
	if es == nil {
		es = crossfadeEndState()
	}

	cs := player.HookNewCrossfadeState()
	if testCase.mutate != nil {
		testCase.mutate(cs)
	}
	wasArmed := *cs.HookArmed()

	if planned := cs.HookPlan(player.GetPlayer(guildID), es, testCase.sentFrames, 0, testCase.fade, false, 128000); planned == true {
		t.Fatal("plan returned true, want a refusal")
	}
	if *cs.HookArmed() != wasArmed {
		t.Error("a refused plan changed the armed flag")
	}
	if *cs.HookBStream() != nil {
		t.Error("a refused plan left a stream on the state")
	}
}

func TestCrossfadePlanGuards(t *testing.T) {
	guildID := "planguard"
	q := seedCrossfadeQueue(t, guildID)
	nextID := q.SongAt(1).ID()

	cases := []crossfadeGuardCase{
		{
			name:     "neither automix nor crossfade",
			fade:     player.HookCreateFadeSettings(&player.HookFadeSettingsFields{CrossfadeSec: 6}),
			cacheURL: "https://example.invalid/next",
		},
		{
			name:     "already armed",
			fade:     crossfadeFade(),
			cacheURL: "https://example.invalid/next",
			mutate:   func(cs *player.HookCrossfadeState) { *cs.HookArmed() = true },
		},
		{
			name:     "repeat single",
			fade:     player.HookCreateFadeSettings(&player.HookFadeSettingsFields{Crossfade: true, CrossfadeSec: 6, RepeatMode: queue.RepeatSingle}),
			cacheURL: "https://example.invalid/next",
		},
		{
			name:     "next song not pre-cached",
			fade:     crossfadeFade(),
			cacheURL: "",
		},
		{
			name:       "no room left before the end",
			fade:       crossfadeFade(),
			sentFrames: 8800,
			cacheURL:   "https://example.invalid/next",
		},
	}

	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			checkCrossfadeGuard(t, guildID, nextID, testCase)
		})
	}
}

func TestCrossfadePlanRefusesShort(t *testing.T) {
	guildID := "planshort"
	q := seedQueueWithNext(t, guildID, queue.CreateSong(&queue.SongFields{
		URL:            "https://youtube.com/watch?v=short",
		Title:          "Short",
		Duration:       "0:08",
		RequestedByID:  "user1",
		RequestedByTag: "User#1234",
	}))
	cacheNextStreamURL(t, guildID, q.SongAt(1).ID(), "https://example.invalid/next")

	cs := player.HookNewCrossfadeState()
	if planned := cs.HookPlan(player.GetPlayer(guildID), crossfadeEndState(), 100, 0, crossfadeFade(), false, 128000); planned == true {
		t.Error("plan returned true, want a refusal for a next song shorter than the crossfade")
	}
}

func TestCrossfadePlanRefusesLive(t *testing.T) {
	guildID := "planlive"
	q := seedQueueWithNext(t, guildID, queue.CreateSong(&queue.SongFields{
		URL:            "https://youtube.com/watch?v=live",
		Title:          "Live",
		Duration:       "0:00",
		IsLive:         true,
		RequestedByID:  "user1",
		RequestedByTag: "User#1234",
	}))
	if q.SongAt(1).IsLive() == false {
		t.Fatal("the live flag did not survive the round-trip, so this test proves nothing")
	}
	cacheNextStreamURL(t, guildID, q.SongAt(1).ID(), "https://example.invalid/next")

	cs := player.HookNewCrossfadeState()
	if planned := cs.HookPlan(player.GetPlayer(guildID), crossfadeEndState(), 100, 0, crossfadeFade(), false, 128000); planned == true {
		t.Error("plan returned true, want a refusal when the next song is live")
	}
}
