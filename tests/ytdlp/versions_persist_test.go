package ytdlp_test

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"noraegaori/internal/ytdlp"
)

func blockStateWrite(t *testing.T) func() {
	t.Helper()

	tempFile := ytdlp.HookVersionDataFile + ".tmp"
	if err := os.MkdirAll(filepath.Dir(tempFile), 0750); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("mkfifo", tempFile).Run(); err != nil {
		t.Skipf("mkfifo is not available: %v", err)
	}

	release := sync.OnceFunc(func() {
		reader, err := os.OpenFile(tempFile, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			t.Errorf("failed to open the state file pipe: %v", err)
			return
		}
		_, _ = io.Copy(io.Discard, reader)
		_ = reader.Close()
	})
	t.Cleanup(release)
	return release
}

func TestStateWriteSkipsLock(t *testing.T) {
	versionmanager := createVersionManager(t)
	active := writeFakeBinary(t, filepath.Join("lib", "yt-dlp-2026.07.04"), "exit 0")
	addVersion(versionmanager, "2026.07.04", &ytdlp.VersionEntry{Path: active, State: ytdlp.StateActive})
	versionmanager.HookState().ActiveVersion = "2026.07.04"
	release := blockStateWrite(t)

	saved := make(chan struct{})
	go func() {
		defer close(saved)
		versionmanager.SaveSuccess("2026.07.04", "")
	}()
	time.Sleep(100 * time.Millisecond)

	lookups := []struct {
		name   string
		lookup func()
	}{
		{"GetActiveVersion", func() { versionmanager.GetActiveVersion() }},
		{"ActiveBinaryPath", func() { versionmanager.ActiveBinaryPath() }},
	}
	for _, lookup := range lookups {
		done := make(chan struct{})
		go func() {
			defer close(done)
			lookup.lookup()
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Errorf("%s waited for the state file write", lookup.name)
		}
	}

	release()
	<-saved
}

func TestConcurrentSaveSuccessPersistsAll(t *testing.T) {
	versionmanager := createVersionManager(t)
	addVersion(versionmanager, "2026.07.04", &ytdlp.VersionEntry{Path: "lib/a/yt-dlp", State: ytdlp.StateVerified})

	const saves = 50
	var wg sync.WaitGroup
	for range saves {
		wg.Go(func() {
			versionmanager.SaveSuccess("2026.07.04", "")
		})
	}
	wg.Wait()

	reloaded := &ytdlp.VersionManager{}
	if err := reloaded.HookLoad(); err != nil {
		t.Fatalf("load returned %v, want nil", err)
	}
	if got := reloaded.HookState().Versions["2026.07.04"].Successes; got != saves {
		t.Errorf("saved successes = %d, want %d", got, saves)
	}
}

func TestPersistAndLoadRoundTrip(t *testing.T) {
	versionmanager := createVersionManager(t)

	addVersion(versionmanager, "2026.07.04", &ytdlp.VersionEntry{Path: "lib/a/yt-dlp", State: ytdlp.StateActive, Successes: 4})
	versionmanager.HookState().ActiveVersion = "2026.07.04"
	versionmanager.HookAddRecentCanaryID("video1")
	checkedAt := time.Now().Truncate(time.Second)
	versionmanager.SetLastGitHubCheck(checkedAt)

	reloaded := &ytdlp.VersionManager{}
	if err := reloaded.HookLoad(); err != nil {
		t.Fatalf("load returned %v, want nil", err)
	}

	if reloaded.GetActiveVersion() != "2026.07.04" {
		t.Errorf("got active %q, want %q", reloaded.GetActiveVersion(), "2026.07.04")
	}
	if entry := reloaded.HookState().Versions["2026.07.04"]; entry == nil || entry.Successes != 4 {
		t.Error("the version entry did not survive the round trip")
	}
	if len(reloaded.HookState().RecentCanaryIDs) != 1 {
		t.Errorf("got %d canary entries, want 1", len(reloaded.HookState().RecentCanaryIDs))
	}
	if reloaded.GetLastGitHubCheck().Equal(checkedAt) == false {
		t.Errorf("got check time %v, want %v", reloaded.GetLastGitHubCheck(), checkedAt)
	}
}

func TestLoadNormalizesEmpty(t *testing.T) {
	createVersionManager(t)

	if err := os.MkdirAll(filepath.Dir(ytdlp.HookVersionDataFile), 0755); err != nil {
		t.Fatalf("failed to create the data directory: %v", err)
	}
	if err := os.WriteFile(ytdlp.HookVersionDataFile, []byte(`{"active_version":"2026.07.04"}`), 0644); err != nil {
		t.Fatalf("failed to write the state file: %v", err)
	}

	versionmanager := &ytdlp.VersionManager{}
	if err := versionmanager.HookLoad(); err != nil {
		t.Fatalf("load returned %v, want nil", err)
	}

	if versionmanager.HookState().Versions == nil {
		t.Error("Versions was left nil, so registration would panic")
	}
	if versionmanager.HookState().RecentCanaryIDs == nil {
		t.Error("RecentCanaryIDs was left nil")
	}
}

func TestLoadRejectsCorruptState(t *testing.T) {
	createVersionManager(t)

	if err := os.MkdirAll(filepath.Dir(ytdlp.HookVersionDataFile), 0755); err != nil {
		t.Fatalf("failed to create the data directory: %v", err)
	}
	if err := os.WriteFile(ytdlp.HookVersionDataFile, []byte("not json"), 0644); err != nil {
		t.Fatalf("failed to write the state file: %v", err)
	}

	versionmanager := &ytdlp.VersionManager{}
	if err := versionmanager.HookLoad(); err == nil {
		t.Error("load returned nil, want an error for corrupt state")
	}
}

func TestInitVersionManagerFresh(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Cleanup(func() { *ytdlp.HookVersionMgr = nil })

	if err := ytdlp.InitVersionManager(); err != nil {
		t.Fatalf("InitVersionManager returned %v, want nil", err)
	}

	versionmanager := ytdlp.GetVersionManager()
	if versionmanager == nil {
		t.Fatal("GetVersionManager returned nil after initialization")
	}
	if len(versionmanager.HookState().Versions) != 0 {
		t.Errorf("got %d tracked versions, want a fresh state", len(versionmanager.HookState().Versions))
	}
}

func TestPersistWritesReadableJSON(t *testing.T) {
	versionmanager := createVersionManager(t)
	versionmanager.RegisterVersion("2026.07.04", "lib/a/yt-dlp")

	data, err := os.ReadFile(ytdlp.HookVersionDataFile)
	if err != nil {
		t.Fatalf("the state file was not written: %v", err)
	}

	var state ytdlp.HookPersistedState
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("the state file is not valid JSON: %v", err)
	}
	if _, ok := state.Versions["2026.07.04"]; ok == false {
		t.Error("the registered version is missing from the persisted state")
	}

	if _, err := os.Stat(ytdlp.HookVersionDataFile + ".tmp"); os.IsNotExist(err) == false {
		t.Error("the temporary state file was left behind")
	}
}
