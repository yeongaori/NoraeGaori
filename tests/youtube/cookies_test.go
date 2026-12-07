package youtube_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lrstanley/go-ytdlp"

	"noraegaori/internal/messages"
	"noraegaori/internal/youtube"
	"noraegaori/tests/testutil"
)

const botCheckReason = "Sign in to confirm you’re not a bot"

var ytDlpRuns = []struct {
	name string
	run  func()
}{
	{"video info", func() { _, _ = youtube.GetVideoInfo("", restrictedVideoURL, "requester", "requesterID") }},
	{"playlist", func() { _, _ = youtube.GetPlaylistInfo(restrictedVideoURL, "requester", "requesterID") }},
	{"single availability", func() { _, _ = youtube.CheckVideoAvailability("guild", restrictedVideoURL) }},
	{"batch availability", func() { _, _, _ = youtube.CheckAvailability(restrictedVideoURL) }},
	{"live check", func() { _, _ = youtube.IsLiveStreamActive(restrictedVideoURL) }},
	{"live end check", func() { _, _ = youtube.HasLiveStreamEnded(restrictedVideoURL) }},
}

func TestYtDlpRunsPassCookies(t *testing.T) {
	for i := range ytDlpRuns {
		tc := &ytDlpRuns[i]
		t.Run(tc.name, func(t *testing.T) {
			resetAvailability(t)
			useVersionManager(t)
			writeFakeBinary(t, testutil.SaveCookiesScript)
			testutil.UseYouTubeCookies(t)
			stubInnertube(t, "LOGIN_REQUIRED", botCheckReason)

			tc.run()

			testutil.WantPassedCookies(t)
		})
	}
}

func TestGetStreamURLPassesCookies(t *testing.T) {
	resetAvailability(t)
	useVersionManager(t)
	writeFakeBinary(t, testutil.SaveCookiesScript)
	testutil.UseYouTubeCookies(t)
	const url = "https://www.youtube.com/watch?v=withCookies"
	t.Cleanup(func() { youtube.InvalidateStreamURL(url, false, 128000) })

	if _, err := youtube.GetStreamURLContext(context.Background(), url, false, 128000); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	testutil.WantPassedCookies(t)
}

func TestGetStreamPipeRemovesCookies(t *testing.T) {
	resetAvailability(t)
	useVersionManager(t)
	writeFakeBinary(t, testutil.SaveCookiesScript+"\nexec sleep 5")
	testutil.UseYouTubeCookies(t)

	pipe, err := youtube.GetStreamPipe("https://www.youtube.com/watch?v=withCookies", false, 128000, 0, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, _ = pipe.Read(make([]byte, 64))
	_ = pipe.Close()

	testutil.WantPassedCookies(t)
}

func TestGetStreamPipeFailedStart(t *testing.T) {
	resetAvailability(t)
	useVersionManager(t)
	writeFakeBinary(t, "exit 0")
	if err := os.Chmod(filepath.Join("lib", "yt-dlp-2026.08.19", "yt-dlp"), 0600); err != nil {
		t.Fatal(err)
	}
	testutil.UseYouTubeCookies(t)
	tempDir := t.TempDir()
	t.Setenv("TMPDIR", tempDir)

	pipe, err := youtube.GetStreamPipe("https://www.youtube.com/watch?v=withCookies", false, 128000, 0, nil)
	if err == nil {
		_ = pipe.Close()
		t.Fatal("Expected error but got none")
	}

	copies, _ := filepath.Glob(filepath.Join(tempDir, "*"))
	for _, path := range copies {
		t.Errorf("the cookies copy %s was not removed", path)
	}
}

func TestGetVideoInfoBotCheck(t *testing.T) {
	resetAvailability(t)
	useVersionManager(t)
	writeFakeBinary(t, `echo run >> runs.txt
echo "ERROR: [youtube] abc: `+botCheckReason+`" >&2
exit 1`)
	if err := messages.LoadLocale("en"); err != nil {
		t.Fatalf("failed to load the %s locale: %v", "en", err)
	}
	stubInnertube(t, "LOGIN_REQUIRED", botCheckReason)

	_, err := youtube.GetVideoInfo("", restrictedVideoURL, "requester", "requesterID")

	var videoErr *youtube.VideoError
	if !errors.As(err, &videoErr) {
		t.Fatalf("err = %v, want a VideoError", err)
	}
	if want := messages.T().YouTube.ErrorBotCheck; videoErr.Message != want {
		t.Errorf("Message = %q, want %q", videoErr.Message, want)
	}
	runs, _ := os.ReadFile("runs.txt")
	if got := strings.Count(string(runs), "run"); got != 1 {
		t.Errorf("yt-dlp ran %d times, want %d", got, 1)
	}
}

func TestCheckVideoAvailabilityBotCheck(t *testing.T) {
	resetAvailability(t)
	stubInnertube(t, "LOGIN_REQUIRED", botCheckReason)
	*youtube.HookRunYtDlpAvailability = func(context.Context, string) (*ytdlp.Result, error) {
		return ytdlpResultFor(t, map[string]any{"_type": "video", "id": "abc", "title": "A Song"}), nil
	}

	got, err := youtube.CheckVideoAvailability("guild", restrictedVideoURL)
	if err != nil {
		t.Fatalf("CheckVideoAvailability returned %v, want nil", err)
	}
	if got == nil || !got.Available {
		t.Errorf("got %+v, want an available result from the yt-dlp fallback", got)
	}
}
