package youtube_test

import (
	"path/filepath"
	"strings"
	"testing"

	"noraegaori/internal/dependency"
	"noraegaori/internal/youtube"
)

func argValue(args []string, flag string) (string, bool) {
	for i, arg := range args {
		if arg == flag && i+1 < len(args) {
			return args[i+1], true
		}
	}
	return "", false
}

func hasArg(args []string, flag string) bool {
	for _, arg := range args {
		if arg == flag {
			return true
		}
	}
	return false
}

func TestStreamPipeArgsEndsWithURL(t *testing.T) {
	args := youtube.HookStreamPipeArgs("https://example.invalid/watch?v=abc", false, 128000, 0, nil)

	if len(args) == 0 || args[len(args)-1] != "https://example.invalid/watch?v=abc" {
		t.Errorf("got args %v, want the URL last so yt-dlp treats it as the target", args)
	}
	if hasArg(args, "--no-playlist") == false {
		t.Error("--no-playlist is missing, so a URL with a list parameter would pull the whole playlist")
	}
	if output, ok := argValue(args, "--output"); ok == false || output != "-" {
		t.Errorf("got --output %q, want %q so the audio reaches the pipe", output, "-")
	}
}

func TestStreamPipeArgsDefaults(t *testing.T) {
	args := youtube.HookStreamPipeArgs("https://example.invalid/watch?v=abc", false, 128000, 0, nil)

	for _, flag := range []string{"--sponsorblock-mark", "--sponsorblock-remove", "--download-sections", "--ffmpeg-location"} {
		if hasArg(args, flag) == true {
			t.Errorf("%s was passed even though it was not requested", flag)
		}
	}
}

func TestStreamPipeArgsFFmpegPath(t *testing.T) {
	ffmpeg := &dependency.Binary{Tool: "ffmpeg", Version: "2026.09.25.1845", Path: filepath.Join("/app", "lib", "ffmpeg-2026.09.25.1845", "ffmpeg")}
	args := youtube.HookStreamPipeArgs("https://example.invalid/watch?v=abc", true, 128000, 0, ffmpeg)

	if location, ok := argValue(args, "--ffmpeg-location"); ok == false || location != filepath.Join("/app", "lib", "ffmpeg-2026.09.25.1845") {
		t.Errorf("got --ffmpeg-location %q, want the guild's ffmpeg directory", location)
	}
	if args[len(args)-1] != "https://example.invalid/watch?v=abc" {
		t.Errorf("got args %v, want the URL still last", args)
	}
}

func TestStreamPipeArgsSponsorBlock(t *testing.T) {
	args := youtube.HookStreamPipeArgs("https://example.invalid/watch?v=abc", true, 128000, 0, nil)

	if mark, ok := argValue(args, "--sponsorblock-mark"); ok == false || mark != "all" {
		t.Errorf("got --sponsorblock-mark %q, want %q", mark, "all")
	}
	remove, ok := argValue(args, "--sponsorblock-remove")
	if ok == false {
		t.Fatal("--sponsorblock-remove is missing")
	}
	for _, category := range []string{"sponsor", "selfpromo", "interaction", "intro", "outro"} {
		if strings.Contains(remove, category) == false {
			t.Errorf("--sponsorblock-remove %q does not cover %q", remove, category)
		}
	}
}

func TestStreamPipeArgsSeekSection(t *testing.T) {
	args := youtube.HookStreamPipeArgs("https://example.invalid/watch?v=abc", false, 128000, 90500, nil)

	section, ok := argValue(args, "--download-sections")
	if ok == false {
		t.Fatal("--download-sections is missing for a seek request")
	}
	if section != "*90.5-inf" {
		t.Errorf("got %q, want %q for a 90500ms seek", section, "*90.5-inf")
	}
}

func TestStreamPipeArgsBitrate(t *testing.T) {
	low := youtube.HookStreamPipeArgs("https://example.invalid/watch?v=abc", false, 64000, 0, nil)
	high := youtube.HookStreamPipeArgs("https://example.invalid/watch?v=abc", false, 384000, 0, nil)

	lowFormat, lowOK := argValue(low, "--format")
	highFormat, highOK := argValue(high, "--format")
	if lowOK == false || highOK == false {
		t.Fatal("--format is missing")
	}
	if lowFormat == "" || highFormat == "" {
		t.Error("an empty format would let yt-dlp pick an arbitrary stream")
	}
	if lowFormat == highFormat {
		t.Errorf("both bitrates produced format %q, so the channel bitrate is not influencing selection", lowFormat)
	}
}
