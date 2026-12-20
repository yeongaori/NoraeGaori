//go:build testhooks

package testutil

import (
	"os"
	"path/filepath"
	"testing"

	"noraegaori/internal/config"
)

const (
	Cookies = "# Netscape HTTP Cookie File\n.youtube.com\tTRUE\t/\tTRUE\t1900000000\tPROBE\tvalue\n"

	SaveCookiesScript = `for arg; do
	if [ "$previous" = --cookies ]; then
		cp "$arg" cookies.txt
		printf %s "$arg" > path.txt
	fi
	previous=$arg
done
echo https://example.invalid/stream`
)

func UseYouTubeCookies(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "cookies.txt")
	if err := os.WriteFile(path, []byte(Cookies), 0600); err != nil {
		t.Fatal(err)
	}

	previous := config.HookConfig.Load()
	cfg := config.Config{}
	if previous != nil {
		cfg = *previous
	}
	cfg.YouTubeCookiesFile = path
	config.HookConfig.Store(&cfg)
	t.Cleanup(func() { config.HookConfig.Store(previous) })

	return path
}

func WantPassedCookies(t *testing.T) {
	t.Helper()

	passed, err := os.ReadFile("cookies.txt")
	if err != nil {
		t.Fatal("yt-dlp ran without --cookies")
	}
	if string(passed) != Cookies {
		t.Errorf("copied cookies = %q, want %q", passed, Cookies)
	}
	path, err := os.ReadFile("path.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(string(path)); os.IsNotExist(err) == false { // #nosec G703
		t.Errorf("the cookies copy %s was not removed", path)
	}
}
