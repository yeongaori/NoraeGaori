package youtube_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"noraegaori/internal/youtube"
	ytdlpUpdater "noraegaori/internal/ytdlp"
	"noraegaori/tests/testutil"
)

func TestRetryWithBackoffSkipsRateLimits(t *testing.T) {
	for _, err := range []error{errors.New("HTTP Error 429: Too Many Requests"), youtube.ErrRateLimited} {
		calls := 0

		_ = youtube.HookRetryWithBackoff(func() error {
			calls++
			return err
		}, "probe")

		if calls != 1 {
			t.Errorf("called %d times, want 1 for a rate limit error", calls)
		}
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

			if !errors.Is(err, youtube.ErrUnsupportedYouTubeURL) {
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
