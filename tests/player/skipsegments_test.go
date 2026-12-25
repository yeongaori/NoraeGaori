package player_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"noraegaori/internal/audio/analysis"
	"noraegaori/internal/audio/ffmpeg"
	"noraegaori/internal/dependency"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
	"noraegaori/internal/youtube"
	"noraegaori/tests/testutil"
	"noraegaori/tests/testutil/queuetest"
)

var errNoSkipSegments = errors.New("skip segments unavailable")

func stubSkipSegments(t *testing.T, segments []youtube.SkipSegment, err error) *atomic.Int32 {
	t.Helper()

	lookups := &atomic.Int32{}
	testutil.Swap(t, player.HookFetchSkipSegments, func(context.Context, string) ([]youtube.SkipSegment, error) {
		lookups.Add(1)
		if err != nil {
			return nil, err
		}
		return segments, nil
	})
	return lookups
}

func openStreams(t *testing.T, streams ...player.HookAudioStream) *[][]string {
	t.Helper()

	opened := [][]string{}
	testutil.Swap(t, player.HookNewAudioStream, func(_ string, args []string, _ bool, _ int, _ func()) (player.HookAudioStream, error) {
		cuts := []string{}
		for i, arg := range args {
			if arg == "-ss" || arg == "-to" {
				cuts = append(cuts, arg, args[i+1])
			}
		}
		opened = append(opened, cuts)
		return streams[len(opened)-1], nil
	})
	return &opened
}

func playFrames(t *testing.T, stream *fakeStream, mock *mockVoiceConn, count int) {
	t.Helper()

	for i := range count {
		select {
		case stream.pcm <- loudFrame():
		case <-time.After(5 * time.Second):
			t.Fatalf("sent %d frames, want %d", i, count)
		}
		select {
		case <-mock.opusSend:
		case <-time.After(5 * time.Second):
			t.Fatalf("sent %d frames, want %d", i, count)
		}
	}
}

func TestFindNextPart(t *testing.T) {
	middle := youtube.SkipSegment{Start: 60, End: 90}
	ending := youtube.SkipSegment{Start: 180, End: 199.5}

	cases := []struct {
		name        string
		segments    []youtube.SkipSegment
		positionSec float64
		songSec     float64
		want        string
	}{
		{"no segments", nil, 0, 200, "{0 0 false} true"},
		{"a leading segment", []youtube.SkipSegment{{Start: 0, End: 10}}, 0, 200, "{10 0 false} true"},
		{"a middle segment", []youtube.SkipSegment{middle, ending}, 0, 200, "{0 60 true} true"},
		{"an ending segment", []youtube.SkipSegment{middle, ending}, 90, 200, "{90 180 false} true"},
		{"a start inside a segment", []youtube.SkipSegment{middle}, 70, 200, "{90 0 false} true"},
		{"a segment within a second of the start", []youtube.SkipSegment{{Start: 1, End: 10}}, 0, 200, "{10 0 false} true"},
		{"a fully covered song", []youtube.SkipSegment{{Start: 0, End: 199}}, 0, 200, "{0 0 false} false"},
		{"an unknown length", []youtube.SkipSegment{ending}, 0, 0, "{0 180 true} true"},
	}
	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			part, hasPart := player.HookFindNextPart(testCase.segments, testCase.positionSec, testCase.songSec)
			if got := fmt.Sprint(part, hasPart); got != testCase.want {
				t.Errorf("song part = %v, want %v", got, testCase.want)
			}
		})
	}
}

func TestPlayAudioSkipsSegment(t *testing.T) {
	guildPlayer, mock, song := createBaselinePlayer(t, "skipsegment", fakeAudioStream)
	opened := openStreams(t, loudAudioStream(100), loudAudioStream(20), loudAudioStream(50))
	segments := []youtube.SkipSegment{{Start: 0, End: 10}, {Start: 60, End: 90}, {Start: 100, End: 120}, {Start: 170, End: 180}}

	started := time.Now()
	if err := player.HookPlayAudio(guildPlayer, song, "fake://url", segments, 0, false, 128000, make(chan struct{}, 1), &player.HookFadeSettings{}, func(*queue.Song) {}); err != nil {
		t.Fatalf("playAudio returned %v, want nil", err)
	}

	if got, want := fmt.Sprint(*opened), "[[-ss 10.000 -to 60.000] [-ss 90.000 -to 100.000] [-ss 120.000 -to 170.000]]"; got != want {
		t.Errorf("stream args = %v, want %v", got, want)
	}
	if got := len(mock.opusSend); got != 170 {
		t.Errorf("sent %d frames, want %d", got, 170)
	}
	if got := started.Sub(guildPlayer.PlaybackStart).Round(time.Second); got != 60*time.Second {
		t.Errorf("position = %v, want %v", got, 60*time.Second)
	}
}

func TestPlayAudioFadesAroundSegment(t *testing.T) {
	cases := []struct {
		name    string
		guildID string
		fadeIn  bool
		fadeOut bool
		want    string
	}{
		{"no fades", "partnofades", false, false, "[300 none]"},
		{"fade-in only", "partfadein", true, false, "[50 in 50 none 50 in 50 none 50 in 50 none]"},
		{"fade-out only", "partfadeout", false, true, "[50 none 50 out 50 none 50 out 50 none 50 out]"},
		{"both fades", "partbothfades", true, true, "[50 in 50 out 50 in 50 out 50 in 50 out]"},
	}
	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			guildPlayer, mock, song := createBaselinePlayer(t, testCase.guildID, fakeAudioStream)
			mock.opusSend = make(chan []byte)
			if testCase.fadeOut == true {
				fadeOutOver(t, testCase.guildID, 1)
			}
			first, second, third := newFakeStream(0), newFakeStream(0), newFakeStream(0)
			openStreams(t, first, second, third)

			fade := player.HookCreateFadeSettings(&player.HookFadeSettingsFields{FadeIn: testCase.fadeIn, FadeInSec: 1})
			if err := errors.Join(queue.SetFadeIn(testCase.guildID, testCase.fadeIn), queue.SetFadeInDuration(testCase.guildID, 1)); err != nil {
				t.Fatal(err)
			}
			segments := []youtube.SkipSegment{{Start: 60, End: 90}, {Start: 100, End: 120}}
			done := make(chan error, 1)
			go func() {
				done <- player.HookPlayAudio(guildPlayer, song, "fake://url", segments, 0, false, 128000, make(chan struct{}, 1), fade, func(*queue.Song) {})
			}()

			states := make([]string, 0, 300)
			for _, stream := range []*fakeStream{first, second, third} {
				for frame := range 100 {
					if frame == 10 {
						stream.setEndState(&ffmpeg.EndState{TotalFrames: 100})
					}
					playFrames(t, stream, mock, 1)
					states = append(states, fadeState(guildPlayer))
				}
				close(stream.pcm)
			}
			if err := <-done; err != nil {
				t.Fatalf("playAudio returned %v, want nil", err)
			}
			if got := fmt.Sprint(countRuns(states)); got != testCase.want {
				t.Errorf("fades = %v, want %v", got, testCase.want)
			}
		})
	}
}

func fadeState(guildPlayer *player.GuildPlayer) string {
	guildPlayer.HookMu().Lock()
	defer guildPlayer.HookMu().Unlock()

	if guildPlayer.FadingIn == true {
		return "in"
	}
	if guildPlayer.FadingOut == true {
		return "out"
	}
	return "none"
}

func countRuns(states []string) []string {
	runs := []string{}
	for len(states) > 0 {
		length := slices.IndexFunc(states, func(state string) bool {
			return state != states[0]
		})
		if length == -1 {
			length = len(states)
		}
		runs = append(runs, fmt.Sprintf("%d %s", length, states[0]))
		states = states[length:]
	}
	return runs
}

func TestNextPartOpensEarly(t *testing.T) {
	guildPlayer, mock, song := createBaselinePlayer(t, "partopensearly", fakeAudioStream)
	mock.opusSend = make(chan []byte)
	first, second := newFakeStream(0), newFakeStream(0)
	first.setEndState(&ffmpeg.EndState{TotalFrames: 600})
	opened := openStreams(t, first, second)

	done := make(chan error, 1)
	go func() {
		done <- player.HookPlayAudio(guildPlayer, song, "fake://url", []youtube.SkipSegment{{Start: 60, End: 90}}, 0, false, 128000, make(chan struct{}, 1), &player.HookFadeSettings{}, func(*queue.Song) {})
	}()

	playFrames(t, first, mock, 100)
	if got := len(*opened); got != 1 {
		t.Errorf("opened %d streams, want %d", got, 1)
	}
	playFrames(t, first, mock, 1)
	if got := len(*opened); got != 2 {
		t.Errorf("opened %d streams, want %d", got, 2)
	}

	close(*guildPlayer.HookStopChan())
	<-done
	isStopped := false
	select {
	case <-second.stopChan:
		isStopped = true
	default:
	}
	if isStopped == false {
		t.Errorf("next stream stopped: got %v, want %v", isStopped, true)
	}
}

func TestPlayAudioTrimsPlayedParts(t *testing.T) {
	guildID := "parttrims"
	guildPlayer, _, song := createBaselinePlayer(t, guildID, fakeAudioStream)
	if err := queue.SetTrimSilence(guildID, true); err != nil {
		t.Fatal(err)
	}
	first := newFakeStream(50)
	for i := range 50 {
		if i < 20 {
			first.pcm <- make([]int16, player.HookFrameSize*player.HookChannels)
			continue
		}
		first.pcm <- loudFrame()
	}
	close(first.pcm)
	second := newFakeStream(50)
	second.setEndState(&ffmpeg.EndState{TotalFrames: 50, SilentTailFrames: 10, Analysis: &analysis.TrackAnalysis{BPM: 128, Duration: 30}})
	second.sendFrames(50)

	streams := []player.HookAudioStream{first, second}
	collectsTail := []bool{}
	testutil.Swap(t, player.HookNewAudioStream, func(_ string, _ []string, collectTail bool, _ int, _ func()) (player.HookAudioStream, error) {
		collectsTail = append(collectsTail, collectTail)
		return streams[len(collectsTail)-1], nil
	})

	segments := []youtube.SkipSegment{{Start: 0, End: 10}, {Start: 60, End: 90}, {Start: 170, End: 180}}
	fade := player.HookCreateFadeSettings(&player.HookFadeSettingsFields{TrimSilence: true})
	if err := player.HookPlayAudio(guildPlayer, song, "fake://url", segments, 0, false, 128000, make(chan struct{}, 1), fade, func(*queue.Song) {}); err != nil {
		t.Fatalf("playAudio returned %v, want nil", err)
	}

	if want := []bool{false, true}; slices.Equal(collectsTail, want) == false {
		t.Errorf("collect tail = %v, want %v", collectsTail, want)
	}
	if guildPlayer.TrimStartMs != 10400 {
		t.Errorf("trim start = %d, want %d", guildPlayer.TrimStartMs, 10400)
	}
	if guildPlayer.TrimEndMs != 90800 {
		t.Errorf("trim end = %d, want %d", guildPlayer.TrimEndMs, 90800)
	}
	if stored := analysis.LoadTrackAnalysis(song.URL(), analysis.SegmentTail); stored != nil {
		t.Errorf("stored tail = %+v, want nil", stored)
	}
}

func TestPlayAudioPartFailure(t *testing.T) {
	cases := []struct {
		name       string
		guildID    string
		streamErr  error
		wantOpened int
	}{
		{"a failed stream", "partstreamfails", errFakeStream, 1},
		{"a failed next part", "partopenfails", nil, 3},
	}
	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			guildPlayer, _, song := createBaselinePlayer(t, testCase.guildID, fakeAudioStream)
			first := newFakeStream(0)
			if testCase.streamErr != nil {
				first.errs <- testCase.streamErr
			} else {
				first.setEndState(&ffmpeg.EndState{TotalFrames: 20})
			}
			first.sendFrames(20)
			opened := 0
			testutil.Swap(t, player.HookNewAudioStream, func(string, []string, bool, int, func()) (player.HookAudioStream, error) {
				opened++
				if opened == 1 {
					return first, nil
				}
				return nil, errFakeStream
			})

			err := player.HookPlayAudio(guildPlayer, song, "fake://url", []youtube.SkipSegment{{Start: 60, End: 90}}, 0, false, 128000, make(chan struct{}, 1), &player.HookFadeSettings{}, func(*queue.Song) {})
			if errors.Is(err, errFakeStream) == false {
				t.Errorf("playAudio returned %v, want %v", err, errFakeStream)
			}
			if opened != testCase.wantOpened {
				t.Errorf("opened %d streams, want %d", opened, testCase.wantOpened)
			}
		})
	}
}

func TestLiveSkipsSegmentLookup(t *testing.T) {
	guildID := "liveskipslookup"
	preparedPlayer(t, guildID, 0)
	queuetest.SeedWithVoice(t, guildID, "voice", queue.CreateSong(&queue.SongFields{URL: "https://example.invalid/live", Title: "Live", IsLive: true}))
	if err := queue.SetSponsorBlock(guildID, true); err != nil {
		t.Fatal(err)
	}
	stubJoinVoice(t, newMockVoiceConn(), nil)
	useFFmpegBuilds(t)
	lookups := stubSkipSegments(t, nil, nil)
	testutil.Swap(t, player.HookGetLiveStreamPipe, func(string, int, int, *dependency.Binary) (io.ReadCloser, error) {
		return nil, errors.New("private video")
	})

	if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayContinue {
		t.Errorf("got %v, want playContinue", got)
	}
	if got := lookups.Load(); got != 0 {
		t.Errorf("looked up skip segments %d times, want %d", got, 0)
	}
}

func TestPreCacheSavesSkipSegments(t *testing.T) {
	segments := []youtube.SkipSegment{{Start: 0, End: 10}}
	cases := []struct {
		name        string
		guildID     string
		isEnabled   bool
		lookupErr   error
		wantLookups int32
		wantSaved   bool
	}{
		{"a finished lookup", "precachesegments", true, nil, 1, true},
		{"a failed lookup", "precachesegmentsfail", true, errNoSkipSegments, 1, false},
		{"the setting turned off", "precachesegmentsoff", false, nil, 0, false},
	}
	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			setupPlayerDB(t, testCase.guildID, 2)
			t.Cleanup(func() { player.ClearPreCache(testCase.guildID) })
			if err := queue.SetSponsorBlock(testCase.guildID, testCase.isEnabled); err != nil {
				t.Fatal(err)
			}
			stubStreamURL(t, "https://example.invalid/stream", nil)
			lookups := stubSkipSegments(t, segments, testCase.lookupErr)
			finished := make(chan struct{}, 1)
			testutil.Swap(t, player.HookStartAnalysisBackfill, func(string, int) { finished <- struct{}{} })

			q, err := queue.GetQueue(testCase.guildID, true)
			if err != nil || q == nil || q.SongCount() != 2 {
				t.Fatalf("queue not ready: %v", err)
			}
			player.PreCacheNext(testCase.guildID, 128000)
			<-finished

			cached := player.GetPreCache(testCase.guildID, q.SongAt(1).ID())
			if cached == nil || cached.StreamURL != "https://example.invalid/stream" {
				t.Fatalf("got pre-cache %+v, want the stream URL kept", cached)
			}
			if cached.HasSkipSegments != testCase.wantSaved || slices.Equal(cached.SkipSegments, segments) != testCase.wantSaved {
				t.Errorf("skip segments = %v, saved = %v, want saved = %v", cached.SkipSegments, cached.HasSkipSegments, testCase.wantSaved)
			}
			if got := lookups.Load(); got != testCase.wantLookups {
				t.Errorf("looked up skip segments %d times, want %d", got, testCase.wantLookups)
			}
		})
	}
}

func TestPlaySingleSongSkipSegments(t *testing.T) {
	cases := []struct {
		name        string
		guildID     string
		isEnabled   bool
		isCached    bool
		lookupErr   error
		wantLookups int32
		wantNotices int32
		wantArgs    string
	}{
		{"a pre-cached lookup", "songsegmentscached", true, true, nil, 0, 0, "[-ss 20.000 -to 160.000] [-to 160.000]"},
		{"no pre-cached lookup", "songsegments", true, false, nil, 1, 0, "[-ss 10.000 -to 170.000] [-to 170.000]"},
		{"a failed lookup", "songsegmentsfail", true, false, errNoSkipSegments, 1, 1, "[] []"},
		{"the setting turned off", "songsegmentsoff", false, true, nil, 0, 0, "[] []"},
	}
	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			preparedPlayer(t, testCase.guildID, 1)
			useQuickRetries(t, 0)
			stubStreamURL(t, "https://example.invalid/stream", nil)
			lookups := stubSkipSegments(t, []youtube.SkipSegment{{Start: 0, End: 10}, {Start: 170, End: 180}}, testCase.lookupErr)
			notices := &atomic.Int32{}
			testutil.Swap(t, player.HookAnnounceSkipFailure, func(*discordgo.Session, string, *queue.Song) { notices.Add(1) })
			if err := queue.SetSponsorBlock(testCase.guildID, testCase.isEnabled); err != nil {
				t.Fatal(err)
			}
			if testCase.isCached == true {
				savePreCachedSegments(t, testCase.guildID, 0, []youtube.SkipSegment{{Start: 0, End: 20}, {Start: 160, End: 180}})
			}

			failed := newFakeStream(0)
			failed.errs <- errors.New("ffmpeg produced no audio: exit status 8")
			failed.sendFrames(0)
			opened := openStreams(t, failed, loudAudioStream(3))
			for range 2 {
				if got := player.HookPlaySingleSong(nil, testCase.guildID); got != player.HookPlayContinue {
					t.Fatalf("got %v, want playContinue", got)
				}
			}

			first, retry := (*opened)[0], (*opened)[1]
			if len(retry) > 0 && retry[0] == "-ss" {
				retry = retry[2:]
			}
			if got := fmt.Sprint(first, retry); got != testCase.wantArgs {
				t.Errorf("stream args = %v, want %v", got, testCase.wantArgs)
			}
			if got := lookups.Load(); got != testCase.wantLookups {
				t.Errorf("looked up skip segments %d times, want %d", got, testCase.wantLookups)
			}
			time.Sleep(50 * time.Millisecond)
			if got := notices.Load(); got != testCase.wantNotices {
				t.Errorf("sent %d skip notices, want %d", got, testCase.wantNotices)
			}
		})
	}
}

func savePreCachedSegments(t *testing.T, guildID string, position int, segments []youtube.SkipSegment) *player.PreCache {
	t.Helper()

	q, err := queue.GetQueue(guildID, true)
	if err != nil || q == nil || q.SongCount() <= position {
		t.Fatalf("queue not ready: %v", err)
	}
	songID := q.SongAt(position).ID()
	cacheNextStreamURL(t, guildID, songID, "https://example.invalid/stream")
	cached := player.GetPreCache(guildID, songID)
	cached.SkipSegments = segments
	cached.HasSkipSegments = true
	return cached
}
