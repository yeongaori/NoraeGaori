package ytdlp_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"noraegaori/internal/config"
	"noraegaori/internal/ytdlp"
	"noraegaori/tests/testutil"
	"noraegaori/tests/testutil/logtest"
)

func TestCopyYouTubeCookies(t *testing.T) {
	source := testutil.UseYouTubeCookies(t)

	path, remove := ytdlp.CopyYouTubeCookies()
	t.Cleanup(remove)

	copied, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(copied) != testutil.Cookies {
		t.Errorf("copied cookies = %q, want %q", copied, testutil.Cookies)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); runtime.GOOS != "windows" && got != 0600 {
		t.Errorf("cookies copy mode = %v, want %v", got, os.FileMode(0600))
	}

	if err := os.WriteFile(path, []byte("rewritten"), 0600); err != nil {
		t.Fatal(err)
	}
	remove()
	if _, err := os.Stat(path); os.IsNotExist(err) == false {
		t.Errorf("the cookies copy %s was not removed", path)
	}
	if kept, _ := os.ReadFile(source); string(kept) != testutil.Cookies {
		t.Errorf("cookies file = %q, want %q", kept, testutil.Cookies)
	}
}

func TestCopyYouTubeCookiesHomePath(t *testing.T) {
	source := testutil.UseYouTubeCookies(t)
	t.Setenv("HOME", filepath.Dir(source))
	t.Setenv("USERPROFILE", filepath.Dir(source))
	config.HookConfig.Load().YouTubeCookiesFile = "~/" + filepath.Base(source)

	path, remove := ytdlp.CopyYouTubeCookies()
	t.Cleanup(remove)

	if copied, _ := os.ReadFile(path); string(copied) != testutil.Cookies {
		t.Errorf("copied cookies = %q, want %q", copied, testutil.Cookies)
	}
}

func TestCopyYouTubeCookiesSkips(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(t *testing.T, source string)
	}{
		{"no cookies file configured", func(t *testing.T, source string) {
			config.HookConfig.Load().YouTubeCookiesFile = ""
		}},
		{"a missing cookies file", func(t *testing.T, source string) {
			if err := os.Remove(source); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			tc.prepare(t, testutil.UseYouTubeCookies(t))

			path, remove := ytdlp.CopyYouTubeCookies()
			remove()
			if path != "" {
				t.Errorf("cookies copy path = %q, want %q", path, "")
			}
		})
	}
}

func TestSaveYouTubeCookies(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(t *testing.T, source string)
		want    string
	}{
		{"an unchanged file", func(t *testing.T, source string) {
			if err := os.Chmod(source, 0644); err != nil { // #nosec G302
				t.Fatal(err)
			}
		}, "refreshed"},
		{"a file replaced meanwhile", func(t *testing.T, source string) {
			if err := os.WriteFile(source, []byte("exported"), 0600); err != nil {
				t.Fatal(err)
			}
		}, "exported"},
		{"a linked file", func(t *testing.T, source string) {
			link := filepath.Join(t.TempDir(), "link.txt")
			if err := os.Symlink(source, link); err != nil {
				t.Skip(err)
			}
			config.HookConfig.Load().YouTubeCookiesFile = link
		}, "refreshed"},
	}
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			source := testutil.UseYouTubeCookies(t)
			tc.prepare(t, source)

			if err := ytdlp.SaveYouTubeCookies([]byte(testutil.Cookies), []byte("refreshed")); err != nil {
				t.Fatal(err)
			}

			if saved, _ := os.ReadFile(source); string(saved) != tc.want {
				t.Errorf("cookies file = %q, want %q", saved, tc.want)
			}
			info, err := os.Stat(source)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); runtime.GOOS != "windows" && got != 0600 {
				t.Errorf("cookies file mode = %v, want %v", got, os.FileMode(0600))
			}
			files, err := os.ReadDir(filepath.Dir(source))
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 1 {
				t.Errorf("a save left temp files behind: %v", files)
			}
		})
	}
}

func TestSaveYouTubeCookiesKeepsWarning(t *testing.T) {
	source := testutil.UseYouTubeCookies(t)
	readLog := logtest.Capture(t)
	wantWarnings := func(want int) {
		t.Helper()
		ytdlp.WarnInvalidYouTubeCookies("cookies are no longer valid")
		if got := strings.Count(readLog(), "The YouTube cookies are no longer valid"); got != want {
			t.Errorf("logged %d invalid cookie warnings, want %d", got, want)
		}
	}

	wantWarnings(1)
	if err := ytdlp.SaveYouTubeCookies([]byte(testutil.Cookies), []byte("refreshed")); err != nil {
		t.Fatal(err)
	}
	wantWarnings(1)

	if err := os.WriteFile(source, []byte("exported"), 0600); err != nil {
		t.Fatal(err)
	}
	wantWarnings(2)
	if err := os.WriteFile(source, []byte("exported again"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ytdlp.SaveYouTubeCookies([]byte("exported again"), []byte("refreshed again")); err != nil {
		t.Fatal(err)
	}
	wantWarnings(3)
}
