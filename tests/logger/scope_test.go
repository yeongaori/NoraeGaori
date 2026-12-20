package logger_test

import (
	"bytes"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"noraegaori/internal/logger"
	"noraegaori/tests/testutil"
	"noraegaori/tests/testutil/logtest"
)

func captureOutput(t *testing.T) *bytes.Buffer {
	t.Helper()

	buffer := &bytes.Buffer{}

	logger.HookOutMu.Lock()
	previous := *logger.HookOutput
	*logger.HookOutput = buffer
	logger.HookOutMu.Unlock()

	t.Cleanup(func() {
		logger.HookOutMu.Lock()
		*logger.HookOutput = previous
		logger.HookOutMu.Unlock()
	})

	return buffer
}

func resetLogFileState(t *testing.T) {
	t.Helper()

	logger.HookOutMu.Lock()
	previousOutput := *logger.HookOutput
	previousFile := *logger.HookLogFile
	previousPath := *logger.HookLogFilePath
	previousBuf := *logger.HookEarlyBuf
	*logger.HookLogFile = nil
	*logger.HookLogFilePath = ""
	*logger.HookEarlyBuf = nil
	logger.HookOutMu.Unlock()

	t.Cleanup(func() {
		logger.HookOutMu.Lock()
		if *logger.HookLogFile != nil && *logger.HookLogFile != previousFile {
			(*logger.HookLogFile).Close()
		}
		*logger.HookOutput = previousOutput
		*logger.HookLogFile = previousFile
		*logger.HookLogFilePath = previousPath
		*logger.HookEarlyBuf = previousBuf
		logger.HookOutMu.Unlock()
	})
}

func TestDeriveTag(t *testing.T) {
	cases := map[string]string{
		"noraegaori/internal/youtube.(*AvailabilityPool).worker":        "worker",
		"noraegaori/internal/youtube.(*AvailabilityPool).start.gowrap1": "start",
		"noraegaori/internal/player.playAudio.func1":                    "playAudio",
		"noraegaori/internal/queue.Save-fm":                             "Save",
		"noraegaori/internal/rpc.UpdateRPC.deferwrap1":                  "UpdateRPC",
		"noraegaori/internal/database.runMigrations":                    "runMigrations",
		"main.main": "main",
		"":          "?",
	}

	for fullName, want := range cases {
		if got := logger.HookDeriveTag(fullName); got != want {
			t.Errorf("deriveTag(%q) = %q, want %q", fullName, got, want)
		}
	}
}

func TestDeriveTagPackageFallback(t *testing.T) {
	if got := logger.HookDeriveTag("noraegaori/internal/player.func1"); got != "player" {
		t.Errorf("got %q, want the package name when every part is generated", got)
	}
}

func TestIsDigits(t *testing.T) {
	cases := map[string]bool{
		"":    false,
		"1":   true,
		"42":  true,
		"12a": false,
		"a12": false,
		"-1":  false,
	}

	for input, want := range cases {
		if got := logger.HookIsDigits(input); got != want {
			t.Errorf("isDigits(%q) = %v, want %v", input, got, want)
		}
	}
}

func TestIsGeneratedPart(t *testing.T) {
	cases := map[string]bool{
		"func1":      true,
		"gowrap1":    true,
		"deferwrap1": true,
		"3":          true,
		"func":       false,
		"gowrap":     false,
		"playAudio":  false,
		"funcName":   false,
	}

	for input, want := range cases {
		if got := logger.HookIsGeneratedPart(input); got != want {
			t.Errorf("isGeneratedPart(%q) = %v, want %v", input, got, want)
		}
	}
}

func TestScopeUsesGivenTag(t *testing.T) {
	buffer := captureOutput(t)

	scope := logger.Scope("Worker 7")
	if scope.Tag() != "Worker 7" {
		t.Errorf("got tag %q, want %q", scope.Tag(), "Worker 7")
	}

	scope.Info("hello")
	if strings.Contains(buffer.String(), "[Worker 7] hello") == false {
		t.Errorf("got %q, want it to carry the scope tag", buffer.String())
	}
}

func TestScopefFormatsTag(t *testing.T) {
	buffer := captureOutput(t)

	logger.Scopef("Worker %d", 3).Warn("busy")
	if strings.Contains(buffer.String(), "[Worker 3] busy") == false {
		t.Errorf("got %q, want the formatted tag", buffer.String())
	}
}

func TestCallerTagNamesCaller(t *testing.T) {
	buffer := captureOutput(t)

	logger.Info("first")
	logger.Info("second")

	out := buffer.String()
	if count := strings.Count(out, "[TestCallerTagNamesCaller]"); count != 2 {
		t.Errorf("got %d tagged lines in %q, want 2 naming the calling function", count, out)
	}
}

func TestScopedDebugRespectsDebugMode(t *testing.T) {
	buffer := captureOutput(t)

	logtest.SwapDebugMode(t, false)
	logger.Scope("x").Debug("hidden")
	logger.Scope("x").Debugf("hidden")
	logger.Debugf("also hidden")
	if buffer.Len() != 0 {
		t.Errorf("got %q, want nothing while debug mode is off", buffer.String())
	}

	logger.HookDebugMode.Store(true)
	logger.Scope("x").Debug("shown")
	if strings.Contains(buffer.String(), "shown") == false {
		t.Error("debug output was suppressed while debug mode is on")
	}
}

func TestSetLogFileWrites(t *testing.T) {
	resetLogFileState(t)
	path := filepath.Join(t.TempDir(), "bot.log")

	logger.SetLogFile(path)
	logger.Info("written to file")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the log file was not created: %v", err)
	}
	if strings.Contains(string(data), "written to file") == false {
		t.Errorf("got %q, want the log line in the file", data)
	}
}

func TestSetLogFileFlushesEarlyBuffer(t *testing.T) {
	resetLogFileState(t)
	path := filepath.Join(t.TempDir(), "bot.log")

	logger.HookOutMu.Lock()
	*logger.HookEarlyBuf = bytes.NewBufferString("buffered before the file existed\n")
	logger.HookOutMu.Unlock()

	logger.SetLogFile(path)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the log file was not created: %v", err)
	}
	if strings.Contains(string(data), "buffered before the file existed") == false {
		t.Errorf("got %q, want the early buffer flushed into the file", data)
	}

	logger.HookOutMu.Lock()
	defer logger.HookOutMu.Unlock()
	if *logger.HookEarlyBuf != nil {
		t.Error("earlyBuf was not cleared after being flushed")
	}
}

func restoreLogger(t *testing.T) {
	t.Helper()

	t.Chdir(t.TempDir())
	testutil.Swap(t, logger.HookErrorLogFile, *logger.HookErrorLogFile)
	testutil.Swap(t, logger.HookOutput, *logger.HookOutput)
	testutil.Swap(t, logger.HookConsole, *logger.HookConsole)
	testutil.Swap(t, logger.HookConsoleIsTerminal, *logger.HookConsoleIsTerminal)
	testutil.Swap(t, logger.HookEarlyBuf, *logger.HookEarlyBuf)
	logtest.SwapDebugMode(t, logger.HookDebugMode.Load())
	previousWriter, previousFlags := log.Writer(), log.Flags()
	t.Cleanup(func() {
		log.SetOutput(previousWriter)
		log.SetFlags(previousFlags)
	})
}

func TestInitializeSetsDebugMode(t *testing.T) {
	for _, isDebug := range []bool{true, false} {
		t.Run("debug "+strconv.FormatBool(isDebug), func(t *testing.T) {
			restoreLogger(t)
			logtest.SwapDebugMode(t, isDebug == false)

			logger.Initialize(isDebug)
			t.Cleanup(logger.Close)
			logger.Debugf("shown")

			logger.HookOutMu.Lock()
			out := (*logger.HookEarlyBuf).String()
			logger.HookOutMu.Unlock()
			if isDebug == true && strings.Contains(out, "shown") == false {
				t.Error("debug output was suppressed while debug mode is on")
			}
			if isDebug == false && out != "" {
				t.Errorf("got %q, want nothing while debug mode is off", out)
			}
		})
	}
}

func TestErrorLogFileMode(t *testing.T) {
	restoreLogger(t)

	logger.Initialize(false)
	t.Cleanup(logger.Close)

	info, err := os.Stat("error.log")
	if err != nil {
		t.Fatalf("error.log was not created: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("error.log mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestErrorLogRotates(t *testing.T) {
	cases := []struct {
		name          string
		size          int64
		isOldBlocked  bool
		wantLog       string
		wantOldErrors string
	}{
		{name: "a full log", size: logger.HookMaxErrorLogBytes - 1, wantLog: "new newer", wantOldErrors: "previous"},
		{name: "a log below the limit", size: logger.HookMaxErrorLogBytes - 300, wantLog: "previous new newer", wantOldErrors: "older"},
		{name: "a failed rename", size: logger.HookMaxErrorLogBytes - 1, isOldBlocked: true, wantLog: "previous new newer"},
	}

	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			restoreLogger(t)
			oldPath := "error.log.1"
			if testCase.isOldBlocked == true {
				oldPath = filepath.Join(oldPath, "blocker")
				if err := os.Mkdir("error.log.1", 0750); err != nil {
					t.Fatalf("failed to create the blocking directory: %v", err)
				}
			}
			for path, content := range map[string]string{"error.log": "previous\n", oldPath: "older\n"} {
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatalf("failed to write %s: %v", path, err)
				}
			}
			if err := os.Truncate("error.log", testCase.size); err != nil {
				t.Fatalf("failed to write %s: %v", "error.log", err)
			}

			logger.Initialize(false)
			t.Cleanup(logger.Close)
			logger.Warn("new")
			logger.Warn("newer")

			if got := readErrorLogMessages(t, "error.log"); got != testCase.wantLog {
				t.Errorf("%s = %q, want %q", "error.log", got, testCase.wantLog)
			}
			if testCase.isOldBlocked == true {
				return
			}
			if got := readErrorLogMessages(t, "error.log.1"); got != testCase.wantOldErrors {
				t.Errorf("%s = %q, want %q", "error.log.1", got, testCase.wantOldErrors)
			}
		})
	}
}

func TestErrorLogKeepsPanics(t *testing.T) {
	cases := map[string]func(){
		"at start": func() {},
		"after a rotation": func() {
			_ = os.Truncate("error.log", logger.HookMaxErrorLogBytes)
			logger.Warn("new")
		},
		"after Close": logger.Close,
	}
	if prepare, isChild := cases[os.Getenv("TEST_PANIC_CASE")]; isChild == true {
		logger.Initialize(false)
		prepare()
		go func() { panic("boom") }()
		select {}
	}

	for name := range cases {
		t.Run(name, func(t *testing.T) {
			child := exec.Command(os.Args[0], "-test.run=^TestErrorLogKeepsPanics$")
			child.Dir = t.TempDir()
			child.Env = append(os.Environ(), "TEST_PANIC_CASE="+name)
			_ = child.Run()

			content, err := os.ReadFile(filepath.Join(child.Dir, "error.log"))
			if err != nil {
				t.Fatalf("failed to read %s: %v", "error.log", err)
			}
			if want := "panic: boom"; strings.Contains(string(content), want) == false {
				t.Errorf("error.log = %q, want it to contain %q", content, want)
			}
		})
	}
}

func readErrorLogMessages(t *testing.T, path string) string {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read %s: %v", path, err)
	}

	var found []string
	for line := range strings.Lines(strings.ReplaceAll(string(content), "\x00", "")) {
		found = append(found, strings.TrimSpace(line[strings.LastIndex(line, "]")+1:]))
	}
	return strings.Join(found, " ")
}

func TestSetLogFileDisablesFileOutput(t *testing.T) {
	for _, path := range []string{"", "off", "none"} {
		t.Run("path "+path, func(t *testing.T) {
			resetLogFileState(t)

			real := filepath.Join(t.TempDir(), "bot.log")
			logger.SetLogFile(real)
			logger.SetLogFile(path)

			logger.HookOutMu.Lock()
			defer logger.HookOutMu.Unlock()
			if *logger.HookLogFile != nil {
				t.Error("the log file was left open")
			}
			if *logger.HookOutput != io.Writer(os.Stdout) {
				t.Error("output was not reverted to stdout")
			}
		})
	}
}

func TestSetLogFileRepeatedPath(t *testing.T) {
	resetLogFileState(t)
	path := filepath.Join(t.TempDir(), "bot.log")

	logger.SetLogFile(path)

	logger.HookOutMu.Lock()
	first := *logger.HookLogFile
	logger.HookOutMu.Unlock()

	logger.SetLogFile(path)

	logger.HookOutMu.Lock()
	defer logger.HookOutMu.Unlock()
	if *logger.HookLogFile != first {
		t.Error("setting the same path reopened the file")
	}
}

func TestSetLogFileUnopenable(t *testing.T) {
	resetLogFileState(t)
	path := filepath.Join(t.TempDir(), "missing-dir", "bot.log")

	logger.SetLogFile(path)

	logger.HookOutMu.Lock()
	defer logger.HookOutMu.Unlock()
	if *logger.HookLogFile != nil {
		t.Error("a log file was opened despite the directory not existing")
	}
	if *logger.HookOutput != io.Writer(os.Stdout) {
		t.Error("output did not fall back to stdout")
	}
}
