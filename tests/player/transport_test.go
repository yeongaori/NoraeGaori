package player_test

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"noraegaori/internal/queue"
	"noraegaori/tests/testutil"
	"noraegaori/tests/testutil/queuetest"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/player"
)

func TestSkipSpamConcurrent(t *testing.T) {
	guildID := "skipspam"
	setupPlayerDB(t, guildID, 2)

	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- player.Skip(nil, guildID)
		}()
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil && err != player.ErrQueueEmpty {
			t.Errorf("unexpected skip error during spam: %v", err)
		}
	}

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("get queue: %v", err)
	}
	if got := q.SongCount(); got >= 2 {
		t.Errorf("got %d songs after 5 skips on 2 songs, want fewer than 2", got)
	}
}

func TestSkipLastQueueEmpty(t *testing.T) {
	guildID := "skiplast"
	setupPlayerDB(t, guildID, 1)

	if err := player.Skip(nil, guildID); err != player.ErrQueueEmpty {
		t.Errorf("expected ErrQueueEmpty skipping the last song, got %v", err)
	}
}

func TestDoubleSkipSafe(t *testing.T) {
	guildID := "skipdouble"
	setupPlayerDB(t, guildID, 2)

	_ = player.Skip(nil, guildID)
	_ = player.Skip(nil, guildID)

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("get queue: %v", err)
	}
	if q == nil || q.SongCount() != 0 {
		t.Errorf("expected empty queue after two skips, got %v", q)
	}
}

func TestSkipFadeOutGuard(t *testing.T) {
	guildID := "skipfade"
	setupPlayerDB(t, guildID, 2)

	guildPlayer := player.GetPlayer(guildID)
	guildPlayer.HookMu().Lock()
	guildPlayer.FadingOut = true
	guildPlayer.HookMu().Unlock()

	if err := player.Skip(nil, guildID); err != nil {
		t.Errorf("fade-out guard: Skip should be a no-op, got %v", err)
	}

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("get queue: %v", err)
	}
	if q == nil || q.SongCount() != 2 {
		t.Errorf("fade-out guard: queue should be untouched (2), got %v", q)
	}
}

func TestSeekKeepsCachedQueue(t *testing.T) {
	guildID := "seekcache"
	setupPlayerDB(t, guildID, 1)

	guildPlayer := player.GetPlayer(guildID)
	guildPlayer.HookMu().Lock()
	guildPlayer.Playing = true
	*guildPlayer.HookStopChan() = make(chan struct{})
	guildPlayer.HookMu().Unlock()

	q, err := queue.GetQueue(guildID, false)
	if err != nil || q == nil || q.SongCount() == 0 {
		t.Fatalf("queue not ready: %v", err)
	}
	song := q.SongAt(0)
	want := song.SeekTime()

	if err := player.Seek(guildID, 5000); err != nil {
		t.Fatalf("Seek returned %v, want nil", err)
	}

	if song.SeekTime() != want {
		t.Errorf("cached seek time = %d, want %d", song.SeekTime(), want)
	}
}

func TestResumeDropsEndedLive(t *testing.T) {
	guildID := "resumeendedlive"
	live := queue.CreateSong(&queue.SongFields{URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", Title: "Live", IsLive: true})
	queuetest.Seed(t, guildID, live, queuetest.Song("Song 1", "user1"))
	ids := queuetest.SongIDs(t, guildID)
	testutil.StubInnertube(t, "OK", "")
	testutil.Swap(t, player.HookPlayCurrentSong, func(*discordgo.Session, string) player.HookPlayResult { return player.HookPlayStop })

	if err := player.GetPlayer(guildID).HookDefaultDispatch(player.Command{Type: "resume", GuildID: guildID}); err != nil {
		t.Fatalf("the resume command returned %v, want nil", err)
	}

	if got, want := queuetest.SongIDs(t, guildID), ids[1:]; slices.Equal(got, want) == false {
		t.Errorf("song IDs = %v, want %v", got, want)
	}
}

func TestPlayAudioStopsOnSignal(t *testing.T) {
	guildID := "stoptest"
	setupPlayerDB(t, guildID, 1)

	guildPlayer := player.GetPlayer(guildID)
	mock := newMockVoiceConn()
	guildPlayer.HookMu().Lock()
	guildPlayer.VoiceConn = mock
	*guildPlayer.HookStopChan() = make(chan struct{})
	guildPlayer.HookMu().Unlock()

	orig := *player.HookNewAudioStream
	*player.HookNewAudioStream = func(_ string, args []string, collectTail bool, _ int, _ func()) (player.HookAudioStream, error) {
		return fakeAudioStream(), nil
	}
	defer func() { *player.HookNewAudioStream = orig }()

	q, err := queue.GetQueue(guildID, true)
	if err != nil || q == nil || q.SongCount() == 0 {
		t.Fatalf("queue not ready: %v", err)
	}
	song := q.SongAt(0)

	firstFrame := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- player.HookPlayAudio(guildPlayer, song, "fake://url", nil, 0, false, 128000, firstFrame, &player.HookFadeSettings{}, func(*queue.Song) {})
	}()

	select {
	case <-mock.opusSend:
	case <-time.After(3 * time.Second):
		t.Fatal("no audio frames produced by playAudio")
	}

	close(*guildPlayer.HookStopChan())

	select {
	case err := <-done:
		if err == nil || strings.Contains(err.Error(), "stopped") == false {
			t.Errorf("expected playback-stopped error, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("playAudio did not return after stop signal")
	}

	if mock.speakingTrueSeen() == false {
		t.Error("playAudio should have signaled Speaking(true) on the voice connection")
	}
	if n := mock.disconnectCount(); n != 0 {
		t.Errorf("playAudio must not disconnect the voice connection, got %d disconnects", n)
	}
}

func TestSkipNonBlocking(t *testing.T) {
	guildID := "skiphandoff"
	setupPlayerDB(t, guildID, 2)

	entered := make(chan struct{})
	release := make(chan struct{})
	defer close(release)

	testutil.Swap(t, player.HookResumePlayback, func(*discordgo.Session, string) error {
		close(entered)
		<-release
		return nil
	})

	returned := make(chan error, 1)
	go func() { returned <- player.Skip(nil, guildID) }()

	select {
	case err := <-returned:
		if err != nil && err != player.ErrQueueEmpty {
			t.Errorf("unexpected skip error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Skip blocked on the next playback session instead of handing off asynchronously")
	}

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the next session was never started")
	}
}
