package app_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"noraegaori/internal/app"
	"noraegaori/internal/database"
	"noraegaori/tests/testutil"
	"noraegaori/tests/testutil/logtest"
)

func blockDatabase(t *testing.T) {
	t.Helper()

	t.Chdir(t.TempDir())
	if err := os.MkdirAll(filepath.Join("data", "database.sqlite"), 0750); err != nil {
		t.Fatal(err)
	}
	testutil.Swap(t, &database.DB, database.DB)
}

func TestRunRefusesSecondInstance(t *testing.T) {
	blockDatabase(t)
	first, err := app.HookLockInstance()
	if err != nil {
		t.Fatalf("lockInstance returned %v, want %v", err, nil)
	}
	defer func() { _ = first.Close() }()

	if err := app.Run("token"); errors.Is(err, app.HookErrAlreadyRunning) == false {
		t.Errorf("Run returned %v, want %v", err, app.HookErrAlreadyRunning)
	}
}

func TestLockInstanceReleases(t *testing.T) {
	blockDatabase(t)
	if err := app.Run("token"); err == nil || errors.Is(err, app.HookErrAlreadyRunning) == true {
		t.Fatalf("Run returned %v, want a database error", err)
	}

	first, err := app.HookLockInstance()
	if err != nil {
		t.Fatalf("lockInstance returned %v, want %v", err, nil)
	}
	if _, err := app.HookLockInstance(); errors.Is(err, app.HookErrAlreadyRunning) == false {
		t.Errorf("lockInstance returned %v, want %v", err, app.HookErrAlreadyRunning)
	}

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := app.HookLockInstance()
	if err != nil {
		t.Fatalf("lockInstance returned %v, want %v", err, nil)
	}
	_ = second.Close()
}

func TestLockInstanceEmptyFolder(t *testing.T) {
	t.Chdir(t.TempDir())

	first, err := app.HookLockInstance()
	if err != nil {
		t.Fatalf("lockInstance returned %v, want %v", err, nil)
	}
	defer func() { _ = first.Close() }()

	if _, err := app.HookLockInstance(); errors.Is(err, app.HookErrAlreadyRunning) == false {
		t.Errorf("lockInstance returned %v, want %v", err, app.HookErrAlreadyRunning)
	}
}

func TestLockInstanceUnlockable(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(filepath.Join("data", "noraegaori.lock"), 0750); err != nil {
		t.Fatal(err)
	}
	readLog := logtest.Capture(t)

	if _, err := app.HookLockInstance(); err != nil {
		t.Errorf("lockInstance returned %v, want %v", err, nil)
	}
	if log := readLog(); strings.Contains(log, "Failed to lock") == false {
		t.Errorf("got log %q, want %q", log, "Failed to lock")
	}
}
