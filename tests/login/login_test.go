package login_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"noraegaori/internal/login"
	"noraegaori/tests/testutil/logtest"
)

func useFakeBrowser(t *testing.T, behavior, defaultBrowser string, commands ...string) string {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("the fake browser is a shell script")
	}
	t.Chdir(t.TempDir())
	folder := t.TempDir()
	scripts := map[string]string{"xdg-mime": "echo " + defaultBrowser}
	for _, command := range commands {
		scripts[command] = fmt.Sprintf(`exec "%s" "$@"`, os.Args[0])
	}
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil { // #nosec G306
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", folder)
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("TEST_FAKE_BROWSER", behavior)
	return folder
}

func TestRun(t *testing.T) {
	const wantFile = "# Netscape HTTP Cookie File\n" +
		"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t1900000000\t__Secure-1PSID\tyoutube-session\n" +
		".google.com\tTRUE\t/\tFALSE\t1900000000\tSID\tgoogle-session\n" +
		"accounts.google.com\tFALSE\t/signin\tTRUE\t0\tHOST\taccounts\n" +
		"youtube.com\tFALSE\t/\tTRUE\t1900000000\tAPEX\thost-only\n"
	refused := errors.New("the browser refused to list its cookies: not allowed")
	cases := []struct {
		name       string
		behavior   string
		commands   []string
		wantErr    error
		wantOutput string
		wantFile   string
	}{
		{"signed in", "signed in", []string{"helium"}, nil, "Saved the YouTube login to config/youtube_cookies.txt.", wantFile},
		{"signed out", "signed out", []string{"helium"}, login.HookErrNotSignedIn, "No YouTube login was found.", ""},
		{"refused", "refused", []string{"helium"}, refused, "Failed to save the YouTube login: the browser refused", ""},
		{"no window", "no window", []string{"helium"}, login.HookErrNoBrowser, "cookies.txt file in Netscape format", ""},
		{"no browser", "signed in", nil, login.HookErrNoBrowser, "cookies.txt file in Netscape format", ""},
	}
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			useFakeBrowser(t, tc.behavior, "helium.desktop", tc.commands...)
			readLog := logtest.Capture(t)

			if err := login.Run(context.Background()); fmt.Sprint(err) != fmt.Sprint(tc.wantErr) {
				t.Errorf("Run returned %v, want %v", err, tc.wantErr)
			}

			if output := readLog(); strings.Contains(output, tc.wantOutput) == false {
				t.Errorf("output = %q, want it to contain %q", output, tc.wantOutput)
			}
			saved, _ := os.ReadFile("config/youtube_cookies.txt")
			if string(saved) != tc.wantFile {
				t.Errorf("cookies file = %q, want %q", saved, tc.wantFile)
			}
			if profiles, _ := filepath.Glob(filepath.Join(os.TempDir(), "noraegaori-login-*")); len(profiles) != 0 {
				t.Errorf("the browser profile %s was not removed", profiles)
			}
			if tc.wantFile == "" {
				return
			}
			info, err := os.Stat("config/youtube_cookies.txt")
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != 0600 {
				t.Errorf("cookies file mode = %v, want %v", got, os.FileMode(0600))
			}
			if saved, _ := os.ReadFile("config/config.json"); strings.Contains(string(saved), `"youtube_cookies_file": "config/youtube_cookies.txt"`) == false {
				t.Errorf("youtube_cookies_file = %q, want %q", saved, "config/youtube_cookies.txt")
			}
		})
	}
}

func TestFindBrowser(t *testing.T) {
	cases := []struct {
		name           string
		defaultBrowser string
		commands       []string
		want           string
	}{
		{"the default browser first", "helium.desktop", []string{"google-chrome-stable", "helium"}, "helium"},
		{"an uppercase default browser", "com.Vivaldi.desktop", []string{"google-chrome-stable", "vivaldi"}, "vivaldi"},
		{"an unsupported default browser", "firefox.desktop", []string{"brave-browser", "microsoft-edge"}, "microsoft-edge"},
		{"a missing default browser", "helium.desktop", []string{"chromium"}, "chromium"},
		{"no supported browser", "firefox.desktop", []string{"firefox"}, ""},
	}
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			folder := useFakeBrowser(t, "signed in", tc.defaultBrowser, tc.commands...)
			want := ""
			if tc.want != "" {
				want = filepath.Join(folder, tc.want)
			}

			if got := login.HookFindBrowser(); got != want {
				t.Errorf("findBrowser returned %q, want %q", got, want)
			}
		})
	}
}
