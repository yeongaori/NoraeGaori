package config_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"noraegaori/internal/config"
)

func writeWatchedFile(t *testing.T, path, contents string) os.FileInfo {
	t.Helper()

	if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
		t.Fatalf("failed to write %s: %v", path, err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("failed to stat %s: %v", path, err)
	}
	return info
}

func TestIsDuplicateWritePerPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")

	if config.HookIsDuplicateWrite(path, []byte("{}")) == true {
		t.Error("the first event for a path was reported as a duplicate")
	}
	if config.HookIsDuplicateWrite(path, []byte("{}")) == false {
		t.Error("a repeat event with the same content was not reported as a duplicate")
	}

	other := filepath.Join(t.TempDir(), "admins.json")
	if config.HookIsDuplicateWrite(other, []byte("{}")) == true {
		t.Error("a different path was reported as a duplicate")
	}
}

func TestIsDuplicateWriteNewContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")

	if config.HookIsDuplicateWrite(path, []byte("{}")) == true {
		t.Fatal("the first event was reported as a duplicate")
	}
	if config.HookIsDuplicateWrite(path, []byte(`{"prefix":"?"}`)) == true {
		t.Error("a genuinely modified file was skipped as a duplicate")
	}
}

func TestIsDuplicateWriteMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gone.json")
	for range 2 {
		if config.HookIsDuplicateWrite(path, nil) == true {
			t.Error("an event with no file contents was reported as a duplicate, which would drop the reload")
		}
	}
}

func isolateReloads(t *testing.T) {
	t.Helper()

	config.HookOnReloadMux.Lock()
	previous := *config.HookOnReloadCallbacks
	*config.HookOnReloadCallbacks = nil
	config.HookOnReloadMux.Unlock()

	t.Cleanup(func() {
		if config.HookOnReloadMux.TryLock() == true {
			*config.HookOnReloadCallbacks = previous
			config.HookOnReloadMux.Unlock()
		}
	})
}

func TestNotifyReloadOutsideLock(t *testing.T) {
	isolateReloads(t)

	called := 0
	config.OnReload(func() {
		called++
		config.OnReload(func() {})
	})

	done := make(chan struct{})
	go func() {
		config.HookNotifyReload()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("notifyReload deadlocked, so a callback cannot register another")
	}

	if called != 1 {
		t.Errorf("the callback ran %d times, want 1", called)
	}
}

func TestReloadWatchedFileNotifies(t *testing.T) {
	t.Chdir(t.TempDir())
	setupTestConfig(t)
	defer teardownTestConfig(t)

	if err := config.HookLoadConfig(); err != nil {
		t.Fatalf("failed to seed the config: %v", err)
	}

	writeWatchedFile(t, *config.HookConfigPath, `{"prefix":"?","language":"en","default_volume":50}`)

	isolateReloads(t)

	notified := false
	config.OnReload(func() { notified = true })

	absPath, err := filepath.Abs(*config.HookConfigPath)
	if err != nil {
		t.Fatalf("failed to resolve the config path: %v", err)
	}
	config.HookReloadWatchedFile(absPath)

	if got := config.GetConfig().Prefix; got != "?" {
		t.Errorf("got prefix %q, want %q", got, "?")
	}
	if notified == false {
		t.Error("the reload callbacks were not run")
	}
}

func TestReloadWatchedFileIgnores(t *testing.T) {
	t.Chdir(t.TempDir())
	setupTestConfig(t)
	defer teardownTestConfig(t)

	if err := config.HookLoadConfig(); err != nil {
		t.Fatalf("failed to seed the config: %v", err)
	}
	before := config.GetConfig().Prefix

	writeWatchedFile(t, *config.HookConfigPath, `{"prefix":"?","language":"en","default_volume":50}`)
	config.HookReloadWatchedFile(filepath.Join(t.TempDir(), "unrelated.json"))

	if got := config.GetConfig().Prefix; got != before {
		t.Errorf("got prefix %q, want it unchanged at %q", got, before)
	}
}

func waitForWatcherToStop(t *testing.T, fileWatcher *fsnotify.Watcher, stop func()) {
	t.Helper()

	done := make(chan struct{})
	go func() {
		config.HookWatchFiles(fileWatcher)
		close(done)
	}()

	stop()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("watchFiles kept running after its watcher closed")
	}
}

func TestWatchFilesStopsOnClose(t *testing.T) {
	eventsClosing := &fsnotify.Watcher{Events: make(chan fsnotify.Event), Errors: make(chan error)}
	waitForWatcherToStop(t, eventsClosing, func() {
		eventsClosing.Errors <- errors.New("watch failed")
		close(eventsClosing.Events)
	})

	errorsClosing := &fsnotify.Watcher{Events: make(chan fsnotify.Event), Errors: make(chan error)}
	waitForWatcherToStop(t, errorsClosing, func() {
		close(errorsClosing.Errors)
	})
}

func TestInitializeReloadsOnChange(t *testing.T) {
	t.Chdir(t.TempDir())
	setupTestConfig(t)
	defer teardownTestConfig(t)
	isolateReloads(t)

	reloaded := make(chan struct{}, 1)
	config.OnReload(func() {
		select {
		case reloaded <- struct{}{}:
		default:
		}
	})

	if err := config.Initialize(); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	defer config.Close()

	writeWatchedFile(t, *config.HookConfigPath, `{"prefix":"?","language":"en","default_volume":50}`)

	select {
	case <-reloaded:
	case <-time.After(5 * time.Second):
		t.Fatal("the file watcher did not reload the changed config")
	}
	if got := config.GetConfig().Prefix; got != "?" {
		t.Errorf("got prefix %q after the watched reload, want %q", got, "?")
	}
}

func startWatchedConfig(t *testing.T) *atomic.Int32 {
	t.Helper()

	t.Chdir(t.TempDir())
	setupTestConfig(t)
	t.Cleanup(func() { teardownTestConfig(t) })
	isolateReloads(t)

	reloads := &atomic.Int32{}
	config.OnReload(func() { reloads.Add(1) })

	if err := config.Initialize(); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	t.Cleanup(func() { config.Close() })
	return reloads
}

func TestInitializeReloadsOnRename(t *testing.T) {
	reloads := startWatchedConfig(t)

	staged := filepath.Join(filepath.Dir(*config.HookConfigPath), "staged.json")
	writeWatchedFile(t, staged, `{"prefix":"?","language":"en","default_volume":50}`)
	if err := os.Rename(staged, *config.HookConfigPath); err != nil {
		t.Fatalf("failed to write %s: %v", *config.HookConfigPath, err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for reloads.Load() == 0 {
		if time.Now().After(deadline) == true {
			t.Fatal("the file watcher did not reload the changed config")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := config.GetConfig().Prefix; got != "?" {
		t.Errorf("got prefix %q after the watched reload, want %q", got, "?")
	}
}

func TestHandleWatchEventIgnoresOtherFiles(t *testing.T) {
	reloads := startWatchedConfig(t)

	writeWatchedFile(t, filepath.Join(filepath.Dir(*config.HookConfigPath), "other.json"), "{}")
	time.Sleep(300 * time.Millisecond)

	if reloads.Load() != 0 {
		t.Error("a change to another file reloaded the config")
	}
}

func TestReloadWaitsForLastWrite(t *testing.T) {
	reloads := startWatchedConfig(t)

	for _, prefix := range []string{"a", "b", "c", "d", "?"} {
		writeWatchedFile(t, *config.HookConfigPath, fmt.Sprintf(`{"prefix":%q,"language":"en","default_volume":50}`, prefix))
		time.Sleep(40 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)

	if got := reloads.Load(); got != 1 {
		t.Errorf("the config reloaded %d times, want %d", got, 1)
	}
	if got := config.GetConfig().Prefix; got != "?" {
		t.Errorf("got prefix %q after the watched reload, want %q", got, "?")
	}
}

func TestReloadSkipsSameContent(t *testing.T) {
	reloads := startWatchedConfig(t)

	for range 2 {
		writeWatchedFile(t, *config.HookConfigPath, `{"prefix":"?","language":"en","default_volume":50}`)
		time.Sleep(300 * time.Millisecond)
	}

	if got := reloads.Load(); got != 1 {
		t.Errorf("the config reloaded %d times, want %d", got, 1)
	}
}

func TestCloseStopsPendingReload(t *testing.T) {
	reloads := startWatchedConfig(t)

	writeWatchedFile(t, *config.HookConfigPath, `{"prefix":"?","language":"en","default_volume":50}`)
	time.Sleep(30 * time.Millisecond)
	config.Close()
	time.Sleep(300 * time.Millisecond)

	if got := reloads.Load(); got != 0 {
		t.Errorf("the config reloaded %d times after Close, want %d", got, 0)
	}
}
