package youtube_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"noraegaori/internal/youtube"
	"noraegaori/tests/testutil"
)

func TestYtDlpRunsAreLimited(t *testing.T) {
	for i := range ytDlpRuns {
		tc := &ytDlpRuns[i]
		t.Run(tc.name, func(t *testing.T) {
			resetAvailability(t)
			useVersionManager(t)
			writeFakeBinary(t, "echo run >> runs.txt\necho https://example.invalid/stream")
			testutil.StubInnertube(t, "LOGIN_REQUIRED", botCheckReason)
			release := testutil.FillYtDlpSlots(t)

			done := make(chan struct{})
			go func() {
				defer close(done)
				tc.run()
			}()
			time.Sleep(200 * time.Millisecond)
			if _, err := os.Stat("runs.txt"); err == nil {
				t.Errorf("%d yt-dlp runs at once, want at most %d", youtube.HookSharedYtDlpSlotCount+1, youtube.HookSharedYtDlpSlotCount)
			}

			release()
			<-done
			runs, _ := os.ReadFile("runs.txt")
			if got := strings.Count(string(runs), "run"); got != 1 {
				t.Errorf("yt-dlp ran %d times, want %d", got, 1)
			}
		})
	}
}

func TestPlaybackSkipsYtDlpQueue(t *testing.T) {
	var runs atomic.Int32
	testutil.Swap(t, youtube.HookRunYtDlpStreamURL, func(string, bool, int) (string, error) {
		runs.Add(1)
		return "https://rr1.googlevideo.com/videoplayback?id=priority", nil
	})
	const url = "https://www.youtube.com/watch?v=skipsQueue1"
	t.Cleanup(func() { youtube.InvalidateStreamURL(url, false, 128000) })
	release := testutil.FillYtDlpSlots(t)

	queued := make(chan struct{})
	go func() {
		defer close(queued)
		_, _ = youtube.GetStreamURLContext(context.Background(), url, false, 128000)
	}()
	time.Sleep(50 * time.Millisecond)
	if got := runs.Load(); got != 0 {
		t.Errorf("%d yt-dlp runs at once, want at most %d", youtube.HookSharedYtDlpSlotCount+1, youtube.HookSharedYtDlpSlotCount)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := youtube.GetStreamURLContext(youtube.WithPlaybackPriority(ctx), url, false, 128000); err != nil {
		t.Error("playback waited behind the queued yt-dlp runs")
	}

	release()
	<-queued
	if got := runs.Load(); got != 1 {
		t.Errorf("yt-dlp ran %d times, want %d", got, 1)
	}
}

func TestGetStreamURLCancelInQueue(t *testing.T) {
	testutil.Swap(t, youtube.HookRunYtDlpStreamURL, func(string, bool, int) (string, error) {
		return "https://rr1.googlevideo.com/videoplayback?id=queued", nil
	})
	const url = "https://www.youtube.com/watch?v=cancelQueu1"
	t.Cleanup(func() { youtube.InvalidateStreamURL(url, false, 128000) })
	release := testutil.FillYtDlpSlots(t)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	timer := time.AfterFunc(2*time.Second, release)

	if _, err := youtube.GetStreamURLContext(ctx, url, false, 128000); errors.Is(err, context.Canceled) == false {
		t.Errorf("GetStreamURLContext returned %v, want %v", err, context.Canceled)
	}
	if timer.Stop() == false {
		t.Error("the cancelled request waited for a free yt-dlp slot")
	}
}

func TestYtDlpTimeoutSkipsQueue(t *testing.T) {
	release := testutil.FillYtDlpSlots(t)
	time.AfterFunc(300*time.Millisecond, release)

	const timeout = 10 * time.Second
	ctx, finish := youtube.HookCreateYtDlpContext(timeout)
	defer finish()

	deadline, hasDeadline := ctx.Deadline()
	if hasDeadline == false || time.Until(deadline) < timeout-150*time.Millisecond {
		t.Error("the time in the queue counted towards the timeout")
	}
}

func TestYtDlpSlotReleasedOnJoin(t *testing.T) {
	const url = "https://www.youtube.com/watch?v=slotOnJoin1"
	t.Cleanup(func() { youtube.InvalidateStreamURL(url, false, 128000) })
	unblock := make(chan struct{})
	testutil.Swap(t, youtube.HookRunYtDlpStreamURL, func(string, bool, int) (string, error) {
		<-unblock
		return "https://rr1.googlevideo.com/videoplayback?id=joined", nil
	})
	release := testutil.FillYtDlpSlots(t)

	queued := make(chan struct{})
	go func() {
		defer close(queued)
		_, _ = youtube.GetStreamURLContext(context.Background(), url, false, 128000)
	}()
	time.Sleep(50 * time.Millisecond)
	playback := make(chan struct{})
	go func() {
		defer close(playback)
		_, _ = youtube.GetStreamURLContext(youtube.WithPlaybackPriority(context.Background()), url, false, 128000)
	}()
	time.Sleep(50 * time.Millisecond)
	release()
	time.Sleep(50 * time.Millisecond)
	close(unblock)
	<-queued
	<-playback

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, finishFirst := youtube.HookCreateYtDlpContext(time.Second)
		_, finishSecond := youtube.HookCreateYtDlpContext(time.Second)
		finishFirst()
		finishSecond()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s kept its yt-dlp slot", "a joined fetch")
	}
}

func TestYtDlpSlotReleased(t *testing.T) {
	const url = "https://www.youtube.com/watch?v=slotReleas1"
	fetch := func(ctx context.Context) {
		_, _ = youtube.GetStreamURLContext(ctx, url, false, 128000)
	}

	cases := []struct {
		name   string
		stream func(string, bool, int) (string, error)
		run    func()
	}{
		{"a failed fetch", func(string, bool, int) (string, error) { return "", errors.New("video unavailable") }, func() { fetch(context.Background()) }},
		{"a panicking fetch", func(string, bool, int) (string, error) { panic("stream URL fetch") }, func() { fetch(context.Background()) }},
		{"a playback fetch", func(string, bool, int) (string, error) { return "", errors.New("video unavailable") }, func() { fetch(youtube.WithPlaybackPriority(context.Background())) }},
		{"a finished run", nil, func() {
			_, finish := youtube.HookCreateYtDlpContext(time.Second)
			finish()
		}},
	}
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			testutil.Swap(t, youtube.HookRunYtDlpStreamURL, tc.stream)

			done := make(chan struct{})
			go func() {
				defer close(done)
				for range youtube.HookSharedYtDlpSlotCount + youtube.HookPlaybackYtDlpSlotCount + 1 {
					tc.run()
				}
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s kept its yt-dlp slot", tc.name)
			}
		})
	}
}
