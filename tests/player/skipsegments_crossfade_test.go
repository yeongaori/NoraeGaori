package player_test

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"noraegaori/internal/audio/analysis"
	"noraegaori/internal/audio/ffmpeg"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
	"noraegaori/internal/youtube"
	"noraegaori/tests/testutil"
)

func planAfterSegments(t *testing.T, guildID string, isEnabled bool, segments []youtube.SkipSegment, incoming *analysis.TrackAnalysis, fade *player.HookFadeSettings) (*player.GuildPlayer, *player.HookCrossfadeState, bool) {
	t.Helper()

	next := seedCrossfadeQueue(t, guildID).SongAt(1)
	if err := queue.SetSponsorBlock(guildID, isEnabled); err != nil {
		t.Fatal(err)
	}
	if err := analysis.SaveTrackAnalysis(next.URL(), analysis.SegmentHead, steadyBeat(125)); err != nil {
		t.Fatal(err)
	}
	savePreCachedSegments(t, guildID, 1, segments).Analysis = incoming

	guildPlayer := player.GetPlayer(guildID)
	cs := player.HookNewCrossfadeState()
	planned := cs.HookPlan(guildPlayer, analyzedTailEndState(), 100, 0, fade, false, 128000)
	t.Cleanup(cs.HookAbort)
	return guildPlayer, cs, planned
}

func TestCrossfadeStartsAfterSegment(t *testing.T) {
	cases := []struct {
		name            string
		guildID         string
		isEnabled       bool
		segments        []youtube.SkipSegment
		wantArgs        string
		wantCollectTail bool
	}{
		{"a leading segment", "crossfadeleading", true, []youtube.SkipSegment{{Start: 0, End: 10}, {Start: 170, End: 180}}, "10.000 170.000", true},
		{"a middle segment", "crossfademiddle", true, []youtube.SkipSegment{{Start: 60, End: 90}}, " 60.000", false},
		{"no segments", "crossfadewhole", true, nil, " ", true},
		{"SponsorBlock off", "crossfadesegmentsoff", false, []youtube.SkipSegment{{Start: 0, End: 10}, {Start: 60, End: 90}}, " ", true},
	}
	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			testutil.Swap(t, player.HookNewAudioStream, func(_ string, args []string, collectTail bool, _ int, _ func()) (player.HookAudioStream, error) {
				if got := argumentAfter(args, "-ss") + " " + argumentAfter(args, "-to"); got != testCase.wantArgs {
					t.Errorf("stream args = %v, want %v", got, testCase.wantArgs)
				}
				if collectTail != testCase.wantCollectTail {
					t.Errorf("collect tail = %v, want %v", collectTail, testCase.wantCollectTail)
				}
				return newFakeStream(0), nil
			})
			fade := player.HookCreateFadeSettings(&player.HookFadeSettingsFields{Crossfade: true, CrossfadeSec: 6, TrimSilence: true, RepeatMode: queue.RepeatOff})
			guildPlayer, cs, planned := planAfterSegments(t, testCase.guildID, testCase.isEnabled, testCase.segments, nil, fade)
			if planned == false {
				t.Fatal("plan returned false, want an armed crossfade")
			}

			if _, err := cs.HookConsume(guildPlayer, *cs.HookTransitionFrame()-1); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if *cs.HookBStream() == nil {
				t.Error("the planned state does not hold the stream that was started")
			}
		})
	}
}

func TestCrossfadeRefusesShortPart(t *testing.T) {
	cases := []struct {
		partEnd float64
		fade    *player.HookFadeSettings
		want    bool
	}{
		{20.9, crossfadeFade(), false},
		{21, crossfadeFade(), true},
		{35, autoMixFade(64), false},
		{70, autoMixFade(64), true},
	}
	for i := range cases {
		testCase := &cases[i]
		segments := []youtube.SkipSegment{{Start: 0, End: 10}, {Start: testCase.partEnd, End: 90}}
		_, _, planned := planAfterSegments(t, "shortpart"+strconv.Itoa(i), true, segments, nil, testCase.fade)
		if planned != testCase.want {
			t.Errorf("plan returned %v for a part from 10.0s to %.1fs, want %v", planned, testCase.partEnd, testCase.want)
		}
	}
}

func TestAutoMixStartsAfterSegment(t *testing.T) {
	cases := []struct {
		name       string
		guildID    string
		segments   []youtube.SkipSegment
		incoming   *analysis.TrackAnalysis
		wantStart  float64
		wantFrames int
		isMatched  bool
	}{
		{"beatmatched", "automixafter", []youtube.SkipSegment{{Start: 0, End: 10}}, steadyBeat(125), 10.295, 750, true},
		{"not beatmatched", "automixafterfade", []youtube.SkipSegment{{Start: 0, End: 10}}, nil, 10, 250, false},
		{"beatmatched in a short part", "automixaftershort", []youtube.SkipSegment{{Start: 0, End: 10}, {Start: 70, End: 90}}, steadyBeat(125), 10.295, 375, true},
	}
	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			if testCase.incoming != nil {
				testCase.incoming.Offset = 10
			}
			_, cs, planned := planAfterSegments(t, testCase.guildID, true, testCase.segments, testCase.incoming, autoMixFade(64))
			if planned == false {
				t.Fatal("plan returned false, want an armed transition")
			}
			start, err := strconv.ParseFloat(argumentAfter(cs.HookBArgs(), "-ss"), 64)
			if err != nil || math.Abs(start-testCase.wantStart) > 0.02 {
				t.Errorf("next stream starts at %.3fs, want %.3fs", start, testCase.wantStart)
			}
			if got := *cs.HookCrossfadeFrames(); got != testCase.wantFrames {
				t.Errorf("crossfade frames = %d, want %d", got, testCase.wantFrames)
			}
			if got := strings.Contains(argumentAfter(cs.HookBArgs(), "-af"), "atempo"); got != testCase.isMatched {
				t.Errorf("beatmatched = %v, want %v", got, testCase.isMatched)
			}
			if testCase.incoming != nil && testCase.incoming.Offset != 10 {
				t.Errorf("cached head offset = %.1f, want %.1f", testCase.incoming.Offset, 10.0)
			}
		})
	}
}

func TestAutoMixFollowsCutEnd(t *testing.T) {
	guildID := "automixcutend"
	guildPlayer, mock, song := createBaselinePlayer(t, guildID, fakeAudioStream)
	addNextSong(t, guildID, false)
	enableAutoMix(t, guildID)
	drainOpusFrames(t, mock)
	savePreCachedSegments(t, guildID, 1, nil).Analysis = steadyBeat(125)

	tail := steadyBeat(128)
	tail.Duration = 30
	current := newFakeStream(2000)
	current.setEndState(&ffmpeg.EndState{TotalFrames: 2000, TailStartFrame: 500, Analysis: tail})
	current.sendFrames(2000)
	next := endlessLoudStream(t)
	filter := ""
	testutil.Swap(t, player.HookNewAudioStream, func(_ string, args []string, _ bool, _ int, _ func()) (player.HookAudioStream, error) {
		if argumentAfter(args, "-i") == "https://example.invalid/stream" {
			filter = argumentAfter(args, "-af")
			return next, nil
		}
		return current, nil
	})

	if err := player.HookPlayAudio(guildPlayer, song, "fake://url", []youtube.SkipSegment{{Start: 100, End: 180}}, 60000, false, 128000, make(chan struct{}, 1), autoMixFade(64), func(*queue.Song) {}); err != nil {
		t.Fatalf("playAudio returned %v, want nil", err)
	}
	if strings.Contains(filter, "atempo=1.0240") == false {
		t.Errorf("filter %q, want the incoming song sped to 128/125", filter)
	}
}

func TestRefetchNextStreamKeepsPart(t *testing.T) {
	guildID := "refetchpart"
	fade := player.HookCreateFadeSettings(&player.HookFadeSettingsFields{Crossfade: true, CrossfadeSec: 6, TrimSilence: true, RepeatMode: queue.RepeatOff})
	segments := []youtube.SkipSegment{{Start: 0, End: 10}, {Start: 60, End: 90}}
	guildPlayer, cs, planned := planAfterSegments(t, guildID, true, segments, nil, fade)
	if planned == false {
		t.Fatal("plan returned false, want an armed crossfade")
	}
	countYtDlpRuns(t, fmt.Sprintf("https://youtube.com/watch?v=%s1", guildID))
	reopened := make(chan string, 1)
	testutil.Swap(t, player.HookNewAudioStream, func(_ string, args []string, collectTail bool, _ int, _ func()) (player.HookAudioStream, error) {
		reopened <- fmt.Sprint(argumentAfter(args, "-ss"), " ", argumentAfter(args, "-to"), " ", collectTail)
		return newFakeStream(0), nil
	})

	cs.HookRefetchNextStream(guildPlayer)
	waitUntil(t, func() bool { return cs.HookBRefetch().Load() != nil }, "the next stream was never reopened")

	if got, want := <-reopened, "10.000 60.000 false"; got != want {
		t.Errorf("stream args = %v, want %v", got, want)
	}
}

func TestHandedOffSongSkipsSegments(t *testing.T) {
	guildID := "handedoffsegments"
	guildPlayer := preparedPlayer(t, guildID, 1)
	stubStreamURL(t, "https://example.invalid/stream", nil)
	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatal(err)
	}
	resumed := newFakeStream(100)
	resumed.setEndState(&ffmpeg.EndState{TotalFrames: 150})
	resumed.sendFrames(100)
	guildPlayer.HookMu().Lock()
	mock := guildPlayer.VoiceConn.(*mockVoiceConn)
	guildPlayer.PendingStream = &player.PendingStream{
		SongID:         q.SongAt(0).ID(),
		Stream:         resumed,
		FramesConsumed: 50,
		StartOffsetSec: 10,
		SkipSegments:   []youtube.SkipSegment{{Start: 0, End: 10}, {Start: 60, End: 90}},
	}
	guildPlayer.HookMu().Unlock()
	opened := openStreams(t, loudAudioStream(50))

	started := time.Now()
	if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayContinue {
		t.Fatalf("got %v, want playContinue", got)
	}

	if got, want := fmt.Sprint(*opened), "[[-ss 90.000]]"; got != want {
		t.Errorf("stream args = %v, want %v", got, want)
	}
	if got := len(mock.opusSend); got != 150 {
		t.Errorf("sent %d frames, want %d", got, 150)
	}
	if got := started.Sub(guildPlayer.PlaybackStart).Round(time.Second); got != 41*time.Second {
		t.Errorf("position = %v, want %v", got, 41*time.Second)
	}
}

func TestStaleHandoffSegments(t *testing.T) {
	cases := []struct {
		name       string
		guildID    string
		idOffset   int
		seekTimeMs int
		wantArgs   string
	}{
		{"another song", "stalehandoffsong", 1, 0, "[[]]"},
		{"a song with a seek time", "stalehandoffseek", 0, 20000, "[[-ss 20.000]]"},
	}
	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			guildPlayer := preparedPlayer(t, testCase.guildID, 1)
			stubStreamURL(t, "https://example.invalid/stream", nil)
			q, err := queue.GetQueue(testCase.guildID, true)
			if err != nil {
				t.Fatal(err)
			}
			songID := q.SongAt(0).ID()
			if err := queue.UpdateSongSeekTime(testCase.guildID, songID, testCase.seekTimeMs); err != nil {
				t.Fatal(err)
			}
			guildPlayer.HookMu().Lock()
			guildPlayer.PendingStream = &player.PendingStream{
				SongID:       songID + testCase.idOffset,
				Stream:       newFakeStream(0),
				SkipSegments: []youtube.SkipSegment{{Start: 0, End: 10}, {Start: 60, End: 180}},
			}
			guildPlayer.HookMu().Unlock()
			opened := openStreams(t, loudAudioStream(20))

			if got := player.HookPlaySingleSong(nil, testCase.guildID); got != player.HookPlayContinue {
				t.Fatalf("got %v, want playContinue", got)
			}
			if got := fmt.Sprint(*opened); got != testCase.wantArgs {
				t.Errorf("stream args = %v, want %v", got, testCase.wantArgs)
			}
		})
	}
}

func TestHandedOffSongSkipLookup(t *testing.T) {
	cases := []struct {
		name        string
		guildID     string
		isCached    bool
		isTurnedOff bool
		wantNotices int32
		wantArgs    string
	}{
		{"known segments", "handoffknown", true, false, 0, "[[] [-ss 10.000 -to 60.000] [-ss 90.000]]"},
		{"missing segments", "handoffmissing", false, false, 1, "[[] []]"},
		{"SponsorBlock turned off", "handoffoff", true, true, 0, "[[] [-ss 10.000 -to 60.000] [-ss 90.000]]"},
	}
	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			guildID := testCase.guildID
			preparedPlayer(t, guildID, 2)
			stubStreamURL(t, "https://example.invalid/stream", nil)
			lookups := stubSkipSegments(t, nil, nil)
			notices := &atomic.Int32{}
			testutil.Swap(t, player.HookAnnounceSkipFailure, func(*discordgo.Session, string, *queue.Song) { notices.Add(1) })
			cached := savePreCachedSegments(t, guildID, 1, []youtube.SkipSegment{{Start: 0, End: 10}, {Start: 60, End: 90}})
			cached.HasSkipSegments = testCase.isCached
			for _, err := range []error{queue.SetSponsorBlock(guildID, true), queue.SetCrossfade(guildID, true), queue.SetCrossfadeDuration(guildID, 3)} {
				if err != nil {
					t.Fatal(err)
				}
			}

			if got := fmt.Sprint(playHandoff(t, guildID, testCase.isTurnedOff)); got != testCase.wantArgs {
				t.Errorf("stream args = %v, want %v", got, testCase.wantArgs)
			}
			if got := lookups.Load(); got != 1 {
				t.Errorf("looked up skip segments %d times, want %d", got, 1)
			}
			time.Sleep(50 * time.Millisecond)
			if got := notices.Load(); got != testCase.wantNotices {
				t.Errorf("sent %d skip notices, want %d", got, testCase.wantNotices)
			}
		})
	}
}

func playHandoff(t *testing.T, guildID string, isTurnedOff bool) [][]string {
	t.Helper()

	current, next := newFakeStream(400), newFakeStream(400)
	for _, stream := range []*fakeStream{current, next} {
		stream.setEndState(&ffmpeg.EndState{TotalFrames: 400})
		stream.sendFrames(400)
	}
	opened := openStreams(t, current, next, loudAudioStream(20))

	for i := range 2 {
		if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayContinue {
			t.Fatalf("got %v, want playContinue", got)
		}
		if i == 0 && isTurnedOff == true {
			if err := queue.SetSponsorBlock(guildID, false); err != nil {
				t.Fatal(err)
			}
		}
	}
	return *opened
}

func TestPreCacheAnalyzesPlayedHead(t *testing.T) {
	cases := []struct {
		name        string
		guildID     string
		segments    []youtube.SkipSegment
		wantStart   float64
		wantSeconds int
		wantBPM     float64
	}{
		{"a leading segment", "headleading", []youtube.SkipSegment{{Start: 0, End: 10}}, 10, 75, 125},
		{"a short first part", "headshort", []youtube.SkipSegment{{Start: 40, End: 60}}, 0, 40, 125},
		{"a short part after a leading segment", "headboth", []youtube.SkipSegment{{Start: 0, End: 10}, {Start: 50, End: 60}}, 10, 40, 125},
		{"a segment at the end of the head", "headlate", []youtube.SkipSegment{{Start: 75, End: 90}}, 0, 0, 120},
	}
	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			setupPlayerDB(t, testCase.guildID, 2)
			enableAutoMix(t, testCase.guildID)
			t.Cleanup(func() { player.ClearPreCache(testCase.guildID) })
			if err := queue.SetSponsorBlock(testCase.guildID, true); err != nil {
				t.Fatal(err)
			}
			q, err := queue.GetQueue(testCase.guildID, true)
			if err != nil || q.SongCount() != 2 {
				t.Fatalf("queue not ready: %v", err)
			}
			next := q.SongAt(1)
			if err := analysis.SaveTrackAnalysis(next.URL(), analysis.SegmentHead, steadyBeat(120)); err != nil {
				t.Fatal(err)
			}
			stubStreamURL(t, "https://example.invalid/stream", nil)
			stubSkipSegments(t, testCase.segments, nil)
			startSec, seconds := 0.0, 0
			testutil.Swap(t, player.HookAnalyzeSegment, func(_ context.Context, _ string, start float64, length int) (*analysis.TrackAnalysis, error) {
				startSec, seconds = start, length
				return steadyBeat(125), nil
			})
			finished := make(chan struct{}, 1)
			testutil.Swap(t, player.HookStartAnalysisBackfill, func(string, int) { finished <- struct{}{} })

			runPreCacheAndWait(t, testCase.guildID, next, finished)

			if startSec != testCase.wantStart || seconds != testCase.wantSeconds {
				t.Errorf("analyzed from %.1fs for %ds, want %.1fs for %ds", startSec, seconds, testCase.wantStart, testCase.wantSeconds)
			}
			if got := player.GetCachedAnalysis(testCase.guildID, next.ID()); got == nil || got.BPM != testCase.wantBPM {
				t.Errorf("cached head = %+v, want BPM %.0f", got, testCase.wantBPM)
			}
			if got := analysis.LoadTrackAnalysis(next.URL(), analysis.SegmentHead); got == nil || got.BPM != 120 {
				t.Errorf("stored head = %+v, want BPM %d", got, 120)
			}
		})
	}
}

func failSegmentLookup(t *testing.T, guildID string) (*player.PreCache, *queue.Song, <-chan struct{}) {
	t.Helper()

	setupPlayerDB(t, guildID, 2)
	t.Cleanup(func() { player.ClearPreCache(guildID) })
	if err := queue.SetSponsorBlock(guildID, true); err != nil {
		t.Fatal(err)
	}
	q, err := queue.GetQueue(guildID, true)
	if err != nil || q.SongCount() != 2 {
		t.Fatalf("queue not ready: %v", err)
	}
	next := q.SongAt(1)
	stubStreamURL(t, "https://example.invalid/stream", nil)
	finished := make(chan struct{}, 1)
	testutil.Swap(t, player.HookStartAnalysisBackfill, func(string, int) { finished <- struct{}{} })
	stubSkipSegments(t, nil, errNoSkipSegments)
	runPreCacheAndWait(t, guildID, next, finished)
	return player.GetPreCache(guildID, next.ID()), next, finished
}

func backdatePreCache(cache *player.PreCache, age time.Duration) {
	player.HookPreCacheStoreMu.Lock()
	cache.Timestamp = time.Now().Add(-age)
	player.HookPreCacheStoreMu.Unlock()
}

func TestPreCacheRetriesSkipSegments(t *testing.T) {
	const guildID = "segmentsretry"
	failed, next, finished := failSegmentLookup(t, guildID)

	backdatePreCache(failed, 29*time.Second)
	player.PreCacheNext(guildID, 128000)
	if player.GetPreCache(guildID, next.ID()) != failed {
		t.Error("got a retry 29s after the failure, want none before 30s")
	}

	isCancelled := false
	player.HookPreCacheStoreMu.Lock()
	failed.CancelFunc = func() { isCancelled = true }
	player.HookPreCacheStoreMu.Unlock()
	segments := []youtube.SkipSegment{{Start: 0, End: 10}}
	urlDuringRetry := ""
	testutil.Swap(t, player.HookFetchSkipSegments, func(context.Context, string) ([]youtube.SkipSegment, error) {
		urlDuringRetry = player.GetCachedStreamURL(guildID, next.ID())
		return segments, nil
	})
	backdatePreCache(failed, 31*time.Second)
	runPreCacheAndWait(t, guildID, next, finished)
	if isCancelled == false {
		t.Error("the earlier pre-cache was not cancelled")
	}
	cached := player.GetPreCache(guildID, next.ID())
	if cached.HasSkipSegments == false || slices.Equal(cached.SkipSegments, segments) == false {
		t.Errorf("skip segments = %v, saved = %v, want saved = %v", cached.SkipSegments, cached.HasSkipSegments, true)
	}
	if urlDuringRetry != "https://example.invalid/stream" {
		t.Errorf("got stream URL %q during the retry, want %q", urlDuringRetry, "https://example.invalid/stream")
	}
}

func TestPreCacheKeepsSegments(t *testing.T) {
	const guildID = "segmentskept"
	cached, next, _ := failSegmentLookup(t, guildID)
	backdatePreCache(cached, 31*time.Second)

	player.HookPreCacheStoreMu.Lock()
	cached.StreamURL = ""
	player.HookPreCacheStoreMu.Unlock()
	player.PreCacheNext(guildID, 128000)
	if player.GetPreCache(guildID, next.ID()) != cached {
		t.Error("got a retry before the first fetch finished, want none")
	}

	player.HookPreCacheStoreMu.Lock()
	cached.StreamURL = "https://example.invalid/stream"
	cached.HasSkipSegments = true
	player.HookPreCacheStoreMu.Unlock()
	player.PreCacheNext(guildID, 128000)
	if player.GetPreCache(guildID, next.ID()) != cached {
		t.Error("got a new pre-cache for a cached song, want it kept")
	}

	if err := queue.SetSponsorBlock(guildID, false); err != nil {
		t.Fatal(err)
	}
	player.HookPreCacheStoreMu.Lock()
	cached.HasSkipSegments = false
	player.HookPreCacheStoreMu.Unlock()
	player.PreCacheNext(guildID, 128000)
	if player.GetPreCache(guildID, next.ID()) != cached {
		t.Error("got a new pre-cache for a cached song, want it kept")
	}
}
