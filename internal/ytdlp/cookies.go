package ytdlp

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"noraegaori/internal/config"
	"noraegaori/internal/logger"
)

func AddYouTubeCookies(args []string) ([]string, func()) {
	path, remove := CopyYouTubeCookies()
	if path == "" {
		return args, remove
	}
	return append([]string{"--cookies", path}, args...), remove
}

func ReadYouTubeCookies() ([]byte, error) {
	cfg := config.GetConfig()
	if cfg == nil || cfg.YouTubeCookiesFile == "" {
		return nil, nil
	}

	source := cfg.YouTubeCookiesFile
	if homePath, isInHome := strings.CutPrefix(source, "~/"); isInHome {
		if home, err := os.UserHomeDir(); err == nil {
			source = filepath.Join(home, homePath)
		}
	}

	return os.ReadFile(source) // #nosec G304
}

func CopyYouTubeCookies() (string, func()) {
	contents, err := ReadYouTubeCookies()
	if err != nil {
		logger.Warnf("Failed to copy the YouTube cookies file, running yt-dlp without cookies: %v", err)
		return "", func() {}
	}
	if contents == nil {
		return "", func() {}
	}

	temp, err := os.CreateTemp("", "www.youtube.com_cookies.txt")
	if err != nil {
		logger.Warnf("Failed to copy the YouTube cookies file, running yt-dlp without cookies: %v", err)
		return "", func() {}
	}
	remove := func() {
		_ = os.Remove(temp.Name())
	}

	_, writeErr := temp.Write(contents)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		remove()
		logger.Warnf("Failed to copy the YouTube cookies file, running yt-dlp without cookies: %v", err)
		return "", func() {}
	}
	return temp.Name(), remove
}
