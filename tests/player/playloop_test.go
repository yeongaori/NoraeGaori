package player_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"noraegaori/internal/player"
	"noraegaori/internal/queue"
	"noraegaori/internal/youtube"
	"noraegaori/tests/testutil"
	"noraegaori/tests/testutil/queuetest"
)

var errNoStreamURL = errors.New("stream url unavailable")

func stubStreamURL(t *testing.T, url string, err error) {
	t.Helper()

	testutil.Swap(t, player.HookFetchStreamURL, func(context.Context, string, bool, int) (string, error) { return url, err })
}

func countYtDlpRuns(t *testing.T, url string) *atomic.Int32 {
	t.Helper()

	runs := &atomic.Int32{}
	testutil.Swap(t, youtube.HookRunYtDlpStreamURL, func(string, bool, int) (string, error) {
		runs.Add(1)
		return "https://example.invalid/stream", nil
	})
	t.Cleanup(func() { youtube.InvalidateStreamURL(url, false, 128000) })

	return runs
}

func stubJoinVoice(t *testing.T, conn player.HookVoiceConnection, err error) {
	t.Helper()

	testutil.Swap(t, player.HookJoinVoiceChannel, func(*discordgo.Session, string, string) (player.HookVoiceConnection, error) {
		return conn, err
	})
}

func stubJoinVoiceResults(t *testing.T, results ...error) *int {
	t.Helper()

	calls := 0
	conn := newMockVoiceConn()

	testutil.Swap(t, player.HookVoiceRejoinDelay, time.Millisecond)
	testutil.Swap(t, player.HookJoinVoiceChannel, func(*discordgo.Session, string, string) (player.HookVoiceConnection, error) {
		index := calls
		calls++
		if index < len(results) && results[index] != nil {
			return nil, results[index]
		}
		return conn, nil
	})

	return &calls
}

func stubPlayAudioResult(t *testing.T, err error) {
	t.Helper()

	testutil.Swap(t, player.HookNewAudioStream, func(string, []string, bool, int, func()) (player.HookAudioStream, error) {
		return boundedAudioStream(3), nil
	})
}

func preparedPlayer(t *testing.T, guildID string, songs int) *player.GuildPlayer {
	t.Helper()

	setupPlayerDB(t, guildID, songs)

	guildPlayer := player.GetPlayer(guildID)
	guildPlayer.HookMu().Lock()
	guildPlayer.VoiceConn = newMockVoiceConn()
	*guildPlayer.HookStopChan() = make(chan struct{})
	guildPlayer.PendingStream = nil
	guildPlayer.HookMu().Unlock()

	return guildPlayer
}

func TestPlaySingleSongEmptyQueue(t *testing.T) {
	guildID := "singleempty"
	preparedPlayer(t, guildID, 0)

	if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayStop {
		t.Errorf("got %v, want playStop for an empty queue", got)
	}
}

func TestPlaySingleSongJoinFails(t *testing.T) {
	guildID := "singlejoin"
	guildPlayer := preparedPlayer(t, guildID, 1)

	guildPlayer.HookMu().Lock()
	guildPlayer.VoiceConn = nil
	guildPlayer.HookMu().Unlock()

	stubJoinVoice(t, nil, errors.New("cannot join"))

	if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayStop {
		t.Errorf("got %v, want playStop when the voice join fails", got)
	}
}

func TestPlaySingleSongRetriesJoin(t *testing.T) {
	guildID := "singlegatewayback"
	guildPlayer := preparedPlayer(t, guildID, 1)

	guildPlayer.HookMu().Lock()
	guildPlayer.VoiceConn = nil
	guildPlayer.HookMu().Unlock()

	calls := stubJoinVoiceResults(t, discordgo.ErrWSNotFound, discordgo.ErrWSNotFound)

	if got := player.HookPlaySingleSong(nil, guildID); got == player.HookPlayStop {
		t.Errorf("got playStop, want playback to continue once the gateway returned")
	}
	if *calls != 3 {
		t.Errorf("got %d join attempts, want 3", *calls)
	}
}

func TestPlaySingleSongGatewayGone(t *testing.T) {
	guildID := "singlegatewaygone"
	guildPlayer := preparedPlayer(t, guildID, 1)

	guildPlayer.HookMu().Lock()
	guildPlayer.VoiceConn = nil
	guildPlayer.HookMu().Unlock()

	testutil.Swap(t, player.HookVoiceRejoinDelay, time.Millisecond)
	stubJoinVoice(t, nil, discordgo.ErrWSNotFound)

	if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayStop {
		t.Errorf("got %v, want playStop once the rejoin budget is spent", got)
	}
}

func TestPlaySingleSongRetriesURL(t *testing.T) {
	guildID := "singlenourl"
	preparedPlayer(t, guildID, 1)
	stubStreamURL(t, "", errNoStreamURL)

	if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayContinue {
		t.Fatalf("got %v, want playContinue after a failed stream URL", got)
	}

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("failed to reload the queue: %v", err)
	}
	if q.SongCount() != 1 {
		t.Errorf("got %d songs, want the song kept for a retry", q.SongCount())
	}
}

func TestPlaySingleSongRefetchesURL(t *testing.T) {
	cases := []struct {
		name     string
		guildID  string
		err      error
		wantRuns int32
	}{
		{"a failed stream", "singlerefetch", errors.New("ffmpeg produced no audio: exit status 8"), 2},
		{"a lost voice connection", "singlekeepurl", errors.New("voice connection died: closed"), 1},
	}
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			preparedPlayer(t, tc.guildID, 1)
			runs := countYtDlpRuns(t, "https://youtube.com/watch?v="+tc.guildID+"0")
			stubJoinVoice(t, newMockVoiceConn(), nil)
			testutil.Swap(t, player.HookRetryDelay, time.Millisecond)
			testutil.Swap(t, player.HookReportStreamFailure, func(string, error) {})

			failed := newFakeStream(0)
			failed.errs <- tc.err
			close(failed.pcm)
			streams := []player.HookAudioStream{failed, boundedAudioStream(3)}
			testutil.Swap(t, player.HookNewAudioStream, func(string, []string, bool, int, func()) (player.HookAudioStream, error) {
				stream := streams[0]
				streams = streams[1:]
				return stream, nil
			})

			for range 2 {
				if got := player.HookPlaySingleSong(nil, tc.guildID); got != player.HookPlayContinue {
					t.Fatalf("got %v, want playContinue", got)
				}
			}

			if got := runs.Load(); got != tc.wantRuns {
				t.Errorf("yt-dlp ran %d times, want %d", got, tc.wantRuns)
			}
		})
	}
}

func TestPlaySingleSongKeepsSeekOnCrash(t *testing.T) {
	guildID := "singlecrashseek"
	preparedPlayer(t, guildID, 1)
	stubStreamURL(t, "https://example.invalid/stream", nil)
	stubJoinVoice(t, newMockVoiceConn(), nil)
	testutil.Swap(t, player.HookRetryDelay, time.Millisecond)
	testutil.Swap(t, player.HookReportStreamFailure, func(string, error) {})

	q, err := queue.GetQueue(guildID, true)
	if err != nil || q == nil || q.SongCount() == 0 {
		t.Fatalf("queue not ready: %v", err)
	}
	const want = 60000
	if _, err := queue.SaveSeekTime(guildID, q.SongAt(0).ID(), want); err != nil {
		t.Fatalf("failed to save the seek time: %v", err)
	}

	failed := newFakeStream(0)
	failed.errs <- errors.New("ffmpeg produced no audio: exit status 8")
	failed.sendFrames(5)
	testutil.Swap(t, player.HookNewAudioStream, func(string, []string, bool, int, func()) (player.HookAudioStream, error) {
		return failed, nil
	})

	if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayContinue {
		t.Fatalf("got %v, want playContinue", got)
	}

	reloaded, err := queue.GetQueue(guildID, true)
	if err != nil || reloaded == nil || reloaded.SongCount() == 0 {
		t.Fatalf("failed to reload the queue: %v", err)
	}
	if got := reloaded.SongAt(0).SeekTime(); got != want {
		t.Errorf("seek time = %d, want %d", got, want)
	}
}

func TestPlaySingleSongExhausted(t *testing.T) {
	guildID := "singleexhaust"
	preparedPlayer(t, guildID, 1)
	stubStreamURL(t, "", errNoStreamURL)

	for attempt := 1; attempt <= player.HookMaxRetries; attempt++ {
		if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayContinue {
			t.Fatalf("attempt %d: got %v, want playContinue", attempt, got)
		}
	}

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("failed to reload the queue: %v", err)
	}
	if q.SongCount() != 0 {
		t.Errorf("got %d songs left, want the song removed after %d attempts", q.SongCount(), player.HookMaxRetries)
	}
}

func TestPlaySingleSongCachedURL(t *testing.T) {
	guildID := "singlecached"
	preparedPlayer(t, guildID, 1)

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("failed to read the queue: %v", err)
	}
	cacheNextStreamURL(t, guildID, q.SongAt(0).ID(), "https://example.invalid/cached")

	stubStreamURL(t, "", errors.New("the cache should have been used instead"))
	stubPlayAudioResult(t, nil)

	if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayContinue {
		t.Errorf("got %v, want playContinue when the cached URL plays through", got)
	}
}

func playRepeatedSong(t *testing.T, guildID string, mode int, modeName string) *queue.Queue {
	t.Helper()

	preparedPlayer(t, guildID, 2)

	if err := queue.SetRepeatMode(guildID, mode); err != nil {
		t.Fatalf("failed to set repeat %s: %v", modeName, err)
	}

	stubStreamURL(t, "https://example.invalid/stream", nil)
	stubPlayAudioResult(t, nil)

	if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayContinue {
		t.Fatalf("got %v, want playContinue", got)
	}

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("failed to reload the queue: %v", err)
	}
	return q
}

func TestPlaySingleSongRepeatSingle(t *testing.T) {
	q := playRepeatedSong(t, "singlerepeat", queue.RepeatSingle, "single")
	if q.SongCount() != 2 {
		t.Fatalf("got %d songs, want the song re-added once", q.SongCount())
	}
	if q.SongAt(0).Title() != "Song 0" {
		t.Errorf("got %q at the front, want the repeated song back at the front", q.SongAt(0).Title())
	}
	if q.SongAt(1).Title() != "Song 1" {
		t.Errorf("got %q second, want the untouched next song", q.SongAt(1).Title())
	}
}

func TestPlaySingleSongRepeatAll(t *testing.T) {
	q := playRepeatedSong(t, "singlerepeatall", queue.RepeatAll, "all")
	if q.SongCount() != 2 {
		t.Fatalf("got %d songs, want the played song moved to the end", q.SongCount())
	}
	if q.SongAt(0).Title() != "Song 1" {
		t.Errorf("got %q at the front, want the second song promoted", q.SongAt(0).Title())
	}
	if q.SongAt(1).Title() != "Song 0" {
		t.Errorf("got %q at the end, want the played song re-added there", q.SongAt(1).Title())
	}
}

func TestPlaySingleSongRepeatOff(t *testing.T) {
	guildID := "singlenorepeat"
	preparedPlayer(t, guildID, 2)

	stubStreamURL(t, "https://example.invalid/stream", nil)
	stubPlayAudioResult(t, nil)

	if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayContinue {
		t.Fatalf("got %v, want playContinue", got)
	}

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("failed to reload the queue: %v", err)
	}
	if q.SongCount() != 1 {
		t.Fatalf("got %d songs, want the played song dropped", q.SongCount())
	}
	if q.SongAt(0).Title() != "Song 1" {
		t.Errorf("got %q, want the next song at the front", q.SongAt(0).Title())
	}
}

func TestPlaySingleSongFailureKeepsTarget(t *testing.T) {
	guildID := "singlefailedtarget"
	preparedPlayer(t, guildID, 4)
	ids := queuetest.SongIDs(t, guildID)
	testutil.Swap(t, player.HookFetchStreamURL, func(context.Context, string, bool, int) (string, error) {
		if err := queue.SkipToSong(guildID, ids[2]); err != nil {
			t.Error(err)
		}
		return "", errors.New("ERROR: [youtube] abc: Private video")
	})

	if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayContinue {
		t.Errorf("got %v, want playContinue", got)
	}

	if got, want := queuetest.SongIDs(t, guildID), ids[2:]; slices.Equal(got, want) == false {
		t.Errorf("song IDs = %v, want %v", got, want)
	}
}

func TestPlaySingleSongDropsFailedSong(t *testing.T) {
	guildID := "singledropfailed"
	preparedPlayer(t, guildID, 2)
	ids := queuetest.SongIDs(t, guildID)
	stubStreamURL(t, "https://example.invalid/stream", nil)
	stubJoinVoice(t, newMockVoiceConn(), nil)
	testutil.Swap(t, player.HookReportStreamFailure, func(string, error) {})

	failed := newFakeStream(0)
	failed.errs <- errors.New("ERROR: [youtube] abc: Private video")
	close(failed.pcm)
	testutil.Swap(t, player.HookNewAudioStream, func(string, []string, bool, int, func()) (player.HookAudioStream, error) {
		return failed, nil
	})

	if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayContinue {
		t.Errorf("got %v, want playContinue", got)
	}

	if got, want := queuetest.SongIDs(t, guildID), ids[1:]; slices.Equal(got, want) == false {
		t.Errorf("song IDs = %v, want %v", got, want)
	}
}

func TestAbortPlaybackIsIdempotent(t *testing.T) {
	abortCh := make(chan struct{})
	var abortOnce sync.Once
	abortPlayback := func() { abortOnce.Do(func() { close(abortCh) }) }

	abortPlayback()
	abortPlayback()
	abortPlayback()

	select {
	case <-abortCh:
	case <-time.After(time.Second):
		t.Fatal("the abort channel was never closed")
	}
}

func TestPlaySingleSongRestarts(t *testing.T) {
	cases := []struct {
		name    string
		guildID string
		restart func(guildID string) error
	}{
		{"a seek", "singleseek", func(guildID string) error {
			return player.Seek(guildID, 5000)
		}},
		{"a normalization toggle", "singletoggle", func(guildID string) error {
			player.RestartToNormalize(guildID)
			return nil
		}},
	}
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			preparedPlayer(t, tc.guildID, 1)
			stubStreamURL(t, "https://example.invalid/stream", nil)
			stubJoinVoice(t, newMockVoiceConn(), nil)

			opened := make(chan struct{}, 2)
			streams := []player.HookAudioStream{fakeAudioStream(), boundedAudioStream(20)}
			testutil.Swap(t, player.HookNewAudioStream, func(string, []string, bool, int, func()) (player.HookAudioStream, error) {
				stream := streams[0]
				streams = streams[1:]
				opened <- struct{}{}
				return stream, nil
			})

			finished := make(chan struct{})
			go func() {
				defer close(finished)
				if got := player.HookPlaySingleSong(nil, tc.guildID); got != player.HookPlayContinue {
					t.Errorf("got %v, want playContinue", got)
				}
			}()

			<-opened
			if err := tc.restart(tc.guildID); err != nil {
				t.Errorf("unexpected error: %v", err)
			}

			select {
			case <-opened:
			case <-time.After(5 * time.Second):
				t.Fatalf("playback was never restarted after %s", tc.name)
			}
			<-finished
		})
	}
}

func TestPlaySingleSongClearsStop(t *testing.T) {
	guildID := "singlestalestop"
	guildPlayer := preparedPlayer(t, guildID, 1)
	stubStreamURL(t, "https://example.invalid/stream", nil)
	stubJoinVoice(t, newMockVoiceConn(), nil)
	testutil.Swap(t, player.HookNewAudioStream, func(string, []string, bool, int, func()) (player.HookAudioStream, error) {
		return boundedAudioStream(20), nil
	})
	close(*guildPlayer.HookStopChan())

	if got := player.HookPlaySingleSong(nil, guildID); got != player.HookPlayContinue {
		t.Errorf("got %v, want playContinue", got)
	}
}

func TestPlaySingleSongStopDuringFetch(t *testing.T) {
	guildID := "singlestopfetch"
	guildPlayer := preparedPlayer(t, guildID, 1)
	testutil.Swap(t, player.HookReportStreamFailure, func(string, error) {})
	testutil.Swap(t, player.HookFetchStreamURL, func(context.Context, string, bool, int) (string, error) {
		guildPlayer.HookMu().Lock()
		defer guildPlayer.HookMu().Unlock()
		close(*guildPlayer.HookStopChan())
		return "", errors.New("private video")
	})

	player.HookPlaySingleSong(nil, guildID)

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("failed to reload the queue: %v", err)
	}
	if q.SongCount() != 1 {
		t.Errorf("got %d songs, want the song kept after the stop", q.SongCount())
	}
}

func TestAnnounceSurvivesRestart(t *testing.T) {
	guildID := "announcerestart"
	guildPlayer := preparedPlayer(t, guildID, 1)
	t.Cleanup(func() { player.HookClearAnnounced(guildID) })
	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("failed to reload the queue: %v", err)
	}

	announced := make(chan struct{})
	testutil.Swap(t, player.HookAnnounceNowPlaying, func(*discordgo.Session, string, *queue.Song, *queue.Queue) {
		close(announced)
	})

	firstFrameCh := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		player.HookAnnounceOnFirstFrame(nil, guildPlayer, q.SongAt(0), q, guildID, false, firstFrameCh, make(chan struct{}))
	}()

	time.Sleep(50 * time.Millisecond)
	guildPlayer.HookMu().Lock()
	close(*guildPlayer.HookStopChan())
	*guildPlayer.HookStopChan() = make(chan struct{})
	guildPlayer.HookMu().Unlock()
	time.Sleep(50 * time.Millisecond)
	close(firstFrameCh)

	<-finished
	select {
	case <-announced:
	default:
		t.Error("the song was never announced")
	}
}

func TestAnnounceStopsOnAbort(t *testing.T) {
	abortCh := make(chan struct{})
	var abortOnce sync.Once
	abortPlayback := func() { abortOnce.Do(func() { close(abortCh) }) }

	firstFrameCh := make(chan struct{})
	stopChan := make(chan struct{})
	finished := make(chan struct{})

	go func() {
		defer close(finished)
		select {
		case <-firstFrameCh:
		case <-abortCh:
		case <-stopChan:
		}
	}()

	abortPlayback()

	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("the announce goroutine outlived the abort signal")
	}
}
