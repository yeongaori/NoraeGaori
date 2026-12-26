package ytdlp

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"noraegaori/internal/config"
	"noraegaori/internal/logger"
)

var (
	warnedCookiesHash  [sha256.Size]byte
	warnedCookiesMutex sync.Mutex
)

func WarnInvalidYouTubeCookies(stderr string) {
	if strings.Contains(stderr, "cookies are no longer valid") == false {
		return
	}
	contents, err := ReadYouTubeCookies()
	if err != nil || contents == nil {
		return
	}

	hash := sha256.Sum256(contents)
	warnedCookiesMutex.Lock()
	defer warnedCookiesMutex.Unlock()
	if hash == warnedCookiesHash {
		return
	}
	warnedCookiesHash = hash
	logger.Warnf("The YouTube cookies are no longer valid, export them again")
}

func AddYouTubeCookies(args []string) ([]string, func()) {
	path, remove := CopyYouTubeCookies()
	if path == "" {
		return args, remove
	}
	return append([]string{"--cookies", path}, args...), remove
}

func resolveYouTubeCookiesPath() string {
	cfg := config.GetConfig()
	if cfg == nil {
		return ""
	}

	source := cfg.YouTubeCookiesFile
	if homePath, isInHome := strings.CutPrefix(source, "~/"); isInHome == true {
		if home, err := os.UserHomeDir(); err == nil {
			source = filepath.Join(home, homePath)
		}
	}
	return source
}

func ReadYouTubeCookies() ([]byte, error) {
	source := resolveYouTubeCookiesPath()
	if source == "" {
		return nil, nil
	}
	return os.ReadFile(source) // #nosec G304
}

func SaveYouTubeCookies(previous, contents []byte) error {
	path, err := filepath.EvalSymlinks(resolveYouTubeCookiesPath())
	if err != nil {
		return err
	}

	temp, err := os.CreateTemp(filepath.Dir(path), "*."+filepath.Base(path))
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())

	_, writeErr := temp.Write(contents)
	if err := errors.Join(writeErr, temp.Sync(), temp.Close()); err != nil {
		return err
	}

	current, err := os.ReadFile(path) // #nosec G304
	if err != nil {
		return err
	}
	if bytes.Equal(current, previous) == false {
		return nil
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return err
	}

	warnedCookiesMutex.Lock()
	defer warnedCookiesMutex.Unlock()
	if warnedCookiesHash == sha256.Sum256(previous) {
		warnedCookiesHash = sha256.Sum256(contents)
	}
	return nil
}

func CopyYouTubeCookies() (string, func()) {
	contents, err := ReadYouTubeCookies()
	if err != nil {
		logger.Warnf("Failed to copy the YouTube cookies: %v", err)
		return "", func() {}
	}
	if contents == nil {
		return "", func() {}
	}

	temp, err := os.CreateTemp("", "www.youtube.com_cookies.txt")
	if err != nil {
		logger.Warnf("Failed to copy the YouTube cookies: %v", err)
		return "", func() {}
	}
	remove := func() {
		_ = os.Remove(temp.Name())
	}

	_, writeErr := temp.Write(contents)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		remove()
		logger.Warnf("Failed to copy the YouTube cookies: %v", err)
		return "", func() {}
	}
	return temp.Name(), remove
}
