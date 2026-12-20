package youtube_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noraegaori/internal/youtube"
	"noraegaori/tests/testutil"
)

func TestGetStreamURLSharesFetch(t *testing.T) {
	var runs atomic.Int32
	release := make(chan struct{})
	testutil.Swap(t, youtube.HookRunYtDlpStreamURL, func(string, bool, int) (string, error) {
		runs.Add(1)
		<-release
		return "https://rr1.googlevideo.com/videoplayback?id=shared", nil
	})
	const url = "https://www.youtube.com/watch?v=shareFetch1"
	t.Cleanup(func() { youtube.InvalidateStreamURL(url, false, 128000) })

	const requests = 20
	var wg sync.WaitGroup
	for range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = youtube.GetStreamURLContext(context.Background(), url, false, 128000)
		}()
	}
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := runs.Load(); got != 1 {
		t.Errorf("yt-dlp ran %d times for %d concurrent requests, want 1", got, requests)
	}
}

func TestGetStreamURLCachesResult(t *testing.T) {
	var runs atomic.Int32
	testutil.Swap(t, youtube.HookRunYtDlpStreamURL, func(string, bool, int) (string, error) {
		runs.Add(1)
		return "https://rr1.googlevideo.com/videoplayback?id=cached", nil
	})

	steps := []struct {
		url          string
		sponsorBlock bool
		bitrate      int
		wantRuns     int32
	}{
		{"https://www.youtube.com/watch?v=cacheResul1", false, 128000, 1},
		{"https://www.youtube.com/watch?v=cacheResul1", false, 128000, 1},
		{"https://music.youtube.com/watch?v=cacheResul1", false, 128000, 1},
		{"https://www.youtube.com/watch?v=cacheResul1", false, 32000, 2},
		{"https://www.youtube.com/watch?v=cacheResul1", true, 128000, 3},
		{"https://www.youtube.com/watch?v=cacheResul1", false, 128000, 3},
	}
	for i := range steps {
		step := &steps[i]
		t.Cleanup(func() { youtube.InvalidateStreamURL(step.url, step.sponsorBlock, step.bitrate) })
		if _, err := youtube.GetStreamURLContext(context.Background(), step.url, step.sponsorBlock, step.bitrate); err != nil {
			t.Fatalf("GetStreamURLContext returned %v, want %v", err, nil)
		}
		if got := runs.Load(); got != step.wantRuns {
			t.Errorf("yt-dlp ran %d times, want %d", got, step.wantRuns)
		}
	}
}

func TestGetStreamURLSkipsFailedResult(t *testing.T) {
	var runs atomic.Int32
	testutil.Swap(t, youtube.HookRunYtDlpStreamURL, func(string, bool, int) (string, error) {
		if runs.Add(1) == 1 {
			return "", errors.New("video unavailable")
		}
		return "https://rr1.googlevideo.com/videoplayback?id=retried", nil
	})
	const url = "https://www.youtube.com/watch?v=skipFailed1"
	t.Cleanup(func() { youtube.InvalidateStreamURL(url, false, 128000) })

	for range 3 {
		_, _ = youtube.GetStreamURLContext(context.Background(), url, false, 128000)
	}

	if got := runs.Load(); got != 2 {
		t.Errorf("yt-dlp ran %d times, want %d", got, 2)
	}
}

func TestGetStreamURLExpiredResult(t *testing.T) {
	var runs atomic.Int32
	testutil.Swap(t, youtube.HookRunYtDlpStreamURL, func(string, bool, int) (string, error) {
		runs.Add(1)
		return "https://rr1.googlevideo.com/videoplayback?expire=1000000000&id=expired", nil
	})
	const url = "https://www.youtube.com/watch?v=expiredRes1"
	t.Cleanup(func() { youtube.InvalidateStreamURL(url, false, 128000) })

	for range 2 {
		_, _ = youtube.GetStreamURLContext(context.Background(), url, false, 128000)
	}

	if got := runs.Load(); got != 2 {
		t.Errorf("yt-dlp ran %d times, want %d", got, 2)
	}
}

func TestGetStreamURLFetchPanic(t *testing.T) {
	testutil.Swap(t, youtube.HookRunYtDlpStreamURL, func(string, bool, int) (string, error) {
		panic("stream URL fetch")
	})

	if _, err := youtube.GetStreamURLContext(context.Background(), "https://www.youtube.com/watch?v=fetchPanic1", false, 128000); err == nil {
		t.Error("GetStreamURLContext returned nil, want an error after a panic")
	}
}

func TestGetStreamURLWaiterCancel(t *testing.T) {
	var runs atomic.Int32
	release := make(chan struct{})
	testutil.Swap(t, youtube.HookRunYtDlpStreamURL, func(string, bool, int) (string, error) {
		runs.Add(1)
		<-release
		return "https://rr1.googlevideo.com/videoplayback?id=waited", nil
	})
	const url = "https://www.youtube.com/watch?v=waiterCanc1"
	t.Cleanup(func() { youtube.InvalidateStreamURL(url, false, 128000) })

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := youtube.GetStreamURLContext(ctx, url, false, 128000); errors.Is(err, context.Canceled) == false {
		t.Errorf("GetStreamURLContext returned %v, want %v", err, context.Canceled)
	}

	close(release)
	if _, err := youtube.GetStreamURLContext(context.Background(), url, false, 128000); err != nil {
		t.Errorf("GetStreamURLContext returned %v, want %v", err, nil)
	}
	if got := runs.Load(); got != 1 {
		t.Errorf("yt-dlp ran %d times, want %d", got, 1)
	}
}

func TestInvalidateStreamURL(t *testing.T) {
	var runs atomic.Int32
	testutil.Swap(t, youtube.HookRunYtDlpStreamURL, func(string, bool, int) (string, error) {
		runs.Add(1)
		return "https://rr1.googlevideo.com/videoplayback?id=invalidated", nil
	})
	const url = "https://www.youtube.com/watch?v=invalidate1"
	t.Cleanup(func() { youtube.InvalidateStreamURL(url, false, 128000) })

	_, _ = youtube.GetStreamURLContext(context.Background(), url, false, 128000)
	youtube.InvalidateStreamURL(url, false, 128000)
	_, _ = youtube.GetStreamURLContext(context.Background(), url, false, 128000)

	if got := runs.Load(); got != 2 {
		t.Errorf("yt-dlp ran %d times, want %d", got, 2)
	}
}

func TestStreamURLValidUntil(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	expiring := func(at time.Time) string {
		return fmt.Sprintf("https://rr1.googlevideo.com/videoplayback?expire=%d&id=x", at.Unix())
	}

	cases := []struct {
		name      string
		streamURL string
		want      time.Time
	}{
		{"six hours ahead", expiring(now.Add(6 * time.Hour)), now.Add(6*time.Hour - 30*time.Minute)},
		{"no expire", "https://rr1.googlevideo.com/videoplayback?id=x", now.Add(time.Hour)},
		{"malformed expire", "https://rr1.googlevideo.com/videoplayback?expire=soon&id=x", now.Add(time.Hour)},
		{"ten minutes ahead", expiring(now.Add(10 * time.Minute)), now.Add(10*time.Minute - 30*time.Minute)},
	}
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			if got := youtube.HookStreamURLValidUntil(tc.streamURL, now); got.Equal(tc.want) == false {
				t.Errorf("streamURLValidUntil(%q) = %v, want %v", tc.streamURL, got, tc.want)
			}
		})
	}
}
