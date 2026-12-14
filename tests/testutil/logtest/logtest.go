//go:build testhooks

package logtest

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"noraegaori/internal/logger"
)

func Capture(t *testing.T) func() string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "test.log")
	logger.SetLogFile(path)
	t.Cleanup(func() { logger.SetLogFile("") })

	return func() string {
		content, err := os.ReadFile(path) // #nosec G304
		if err != nil {
			t.Fatalf("failed to read the captured log: %v", err)
		}
		return string(content)
	}
}

func RunWithDebug(m *testing.M) {
	logger.HookDebugMode.Store(true)
	os.Exit(m.Run())
}

func SwapDebugMode(t *testing.T, isDebug bool) {
	t.Helper()

	previous := logger.HookDebugMode.Swap(isDebug)
	t.Cleanup(func() { logger.HookDebugMode.Store(previous) })
}

func CaptureConsole(t *testing.T) func() string {
	t.Helper()

	buffer := &bytes.Buffer{}

	logger.HookOutMu.Lock()
	previousOutput := *logger.HookOutput
	*logger.HookOutput = buffer
	logger.HookOutMu.Unlock()

	t.Cleanup(func() {
		logger.HookOutMu.Lock()
		*logger.HookOutput = previousOutput
		logger.HookOutMu.Unlock()
	})

	return func() string {
		logger.HookOutMu.Lock()
		defer logger.HookOutMu.Unlock()
		return buffer.String()
	}
}
