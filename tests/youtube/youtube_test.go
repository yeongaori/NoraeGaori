package youtube_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noraegaori/internal/youtube"
	ytdlpUpdater "noraegaori/internal/ytdlp"
	"noraegaori/tests/testutil"
)

func TestRetryWithBackoffSkipsRateLimits(t *testing.T) {
	for _, err := range []error{errors.New("HTTP Error 429: Too Many Requests"), youtube.ErrRateLimited} {
		calls := 0

		_ = youtube.HookRetryWithBackoff(context.Background(), func() error {
			calls++
			return err
		}, "probe")

		if calls != 1 {
			t.Errorf("called %d times, want 1 for a rate limit error", calls)
		}
	}
}

func TestRetryWithBackoffStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0

	err := youtube.HookRetryWithBackoff(ctx, func() error {
		calls++
		cancel()
		return errors.New("network unreachable")
	}, "probe")

	if calls != 1 {
		t.Errorf("called %d times, want 1 once the context was cancelled", calls)
	}
	if errors.Is(err, context.Canceled) == false {
		t.Errorf("retryWithBackoff returned %v, want %v", err, context.Canceled)
	}
}

func TestGetStreamURLTimeoutSavesNoError(t *testing.T) {
	useVersionManager(t)
	testutil.Swap(t, youtube.HookStreamURLTimeout, 300*time.Millisecond)

	for _, script := range []string{
		"exec sleep 5",
		fmt.Sprintf("echo https://example.invalid/stream %d", time.Now().Unix()+5),
	} {
		writeFakeBinary(t, script)

		_, err := youtube.GetStreamURLContext(context.Background(), "https://www.youtube.com/watch?v=SGmfjVIGUcY", 128000)

		if errors.Is(err, context.DeadlineExceeded) == false {
			t.Errorf("GetStreamURLContext returned %v, want %v", err, context.DeadlineExceeded)
		}
		if saved := len(ytdlpUpdater.GetVersionManager().HookState().Versions["2026.08.19"].Errors); saved != 0 {
			t.Errorf("a timed-out fetch saved %d version errors, want 0", saved)
		}
	}
}

func TestGetStreamURLWaitsUntilAvailable(t *testing.T) {
	useVersionManager(t)
	opensAt := time.Unix(time.Now().Unix()+2, 0)
	writeFakeBinary(t, fmt.Sprintf("echo https://example.invalid/stream %d", opensAt.Unix()))
	const url = "https://www.youtube.com/watch?v=opensLater1"
	t.Cleanup(func() { youtube.InvalidateStreamURL(url, 128000) })

	streamURL, err := youtube.GetStreamURLContext(context.Background(), url, 128000)

	if returnedAt := time.Now(); returnedAt.Before(opensAt) == true {
		t.Errorf("GetStreamURLContext returned %v, want %v", returnedAt, opensAt)
	}
	if err != nil {
		t.Errorf("GetStreamURLContext returned %v, want %v", err, nil)
	}
	if streamURL != "https://example.invalid/stream" {
		t.Errorf("GetStreamURLContext returned %v, want %v", streamURL, "https://example.invalid/stream")
	}
}

func useVersionManager(t *testing.T) {
	t.Helper()

	t.Chdir(t.TempDir())

	if err := ytdlpUpdater.InitVersionManager(); err != nil {
		t.Fatalf("InitVersionManager returned %v, want nil", err)
	}
	t.Cleanup(func() { ytdlpUpdater.InitVersionManager() })

	versionmanager := ytdlpUpdater.GetVersionManager()
	versionmanager.RegisterVersion("2026.08.19", filepath.Join("lib", "yt-dlp-2026.08.19", "yt-dlp"))
	versionmanager.SetActiveVersion("2026.08.19")
}

func writeFakeBinary(t *testing.T, script string) {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("fake executables are not portable to windows")
	}

	path := filepath.Join("lib", "yt-dlp-2026.08.19", "yt-dlp")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("failed to create binary directory: %v", err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0755); err != nil {
		t.Fatalf("failed to write the fake binary: %v", err)
	}
}

func readRecentCanaryIDs(t *testing.T) []string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("data", "ytdlp_versions.json"))
	if err != nil {
		t.Fatalf("the version state was never persisted: %v", err)
	}

	var state struct {
		RecentCanaryIDs []string `json:"canary_ring"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("the persisted state is not valid JSON: %v", err)
	}
	return state.RecentCanaryIDs
}

func TestSaveVersionResultBareIDs(t *testing.T) {
	useVersionManager(t)

	youtube.HookSaveVersionResult("https://music.youtube.com/watch?v=SGmfjVIGUcY", nil)

	recentIDs := readRecentCanaryIDs(t)
	if len(recentIDs) != 1 {
		t.Fatalf("got recent canary IDs %v, want exactly one entry", recentIDs)
	}
	if recentIDs[0] != "SGmfjVIGUcY" {
		t.Errorf("got %q, want the bare video ID: a full URL here is pasted into the canary watch template", recentIDs[0])
	}
}

func TestSaveVersionResultNoVideoID(t *testing.T) {
	useVersionManager(t)

	youtube.HookSaveVersionResult("https://www.youtube.com/playlist?list=PLabc", nil)

	if recentIDs := readRecentCanaryIDs(t); len(recentIDs) != 0 {
		t.Errorf("got recent canary IDs %v, want them left empty when no video ID can be read", recentIDs)
	}
}

func TestGetVideoInfoNoVideoID(t *testing.T) {
	cases := []struct {
		name string
		url  string
	}{
		{"channel handle", "https://www.youtube.com/@somechannel/videos"},
		{"legacy channel path", "https://www.youtube.com/channel/UCsomethinglong"},
		{"search results", "https://www.youtube.com/results?search_query=lofi"},
		{"pure playlist", "https://www.youtube.com/playlist?list=PL_x-9Ab_cd"},
		{"open redirect", "https://www.youtube.com/redirect?q=http://attacker.example/"},
	}

	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			var initialized int64
			testutil.Swap(t, youtube.HookInnertubeClient, nil)
			testutil.Swap(t, youtube.HookInnertubeOnce, &sync.Once{})
			testutil.Swap(t, youtube.HookInnertubeInit, func() {
				atomic.AddInt64(&initialized, 1)
				*youtube.HookInnertubeClient = youtube.HookCreateInnertubeClient(&youtube.HookInnertubeClientFields{ClientName: "TEST"})
			})

			song, err := youtube.GetVideoInfo("guild", tc.url, "requester", "requesterID")

			if errors.Is(err, youtube.ErrUnsupportedYouTubeURL) == false {
				t.Errorf("err = %v, want ErrUnsupportedYouTubeURL", err)
			}
			if song != nil {
				t.Errorf("song = %+v, want nil", song)
			}
			if got := atomic.LoadInt64(&initialized); got != 0 {
				t.Errorf("the innertube client was built %d times, want 0 network calls", got)
			}
		})
	}
}
