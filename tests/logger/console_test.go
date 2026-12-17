package logger_test

import (
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"noraegaori/internal/logger"
	"noraegaori/tests/testutil"
	"noraegaori/tests/testutil/logtest"
)

func replaceStdout(t *testing.T) (reader, writer *os.File) {
	t.Helper()

	restoreLogger(t)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create a pipe: %v", err)
	}
	t.Cleanup(func() {
		_ = reader.Close()
		_ = writer.Close()
	})
	testutil.Swap(t, &os.Stdout, writer)
	logger.Initialize(false)
	return reader, writer
}

func TestStuckConsoleSkipsLines(t *testing.T) {
	reader, writer := replaceStdout(t)
	readLog := logtest.Capture(t)
	wantLines := 3000

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for range wantLines {
			logger.Info("line")
		}
	}()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Error("logging waited for the console")
	}

	console := make(chan string, 1)
	go func() {
		content, _ := io.ReadAll(reader)
		console <- string(content)
	}()
	<-finished
	if got := strings.Count(readLog(), "] line\n"); got != wantLines {
		t.Errorf("got %d file lines, want %d", got, wantLines)
	}

	logger.Close()
	logger.Info("end")
	logger.Close()
	_ = writer.Close()

	content := <-console
	got := strings.Count(content, "] line\n")
	for _, match := range regexp.MustCompile(`Skipped (\d+) console lines`).FindAllStringSubmatch(content, -1) {
		skipped, _ := strconv.Atoi(match[1])
		got += skipped
	}
	if got != wantLines {
		t.Errorf("got %d console lines, want %d", got, wantLines)
	}
}

func TestCloseFlushesConsole(t *testing.T) {
	reader, writer := replaceStdout(t)
	wantLines := 1000
	line := "line " + strings.Repeat("-", 200)

	console := make(chan string, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		content, _ := io.ReadAll(reader)
		console <- string(content)
	}()
	for range wantLines {
		logger.Info(line)
	}
	logger.Close()
	_ = writer.Close()

	if got := strings.Count(<-console, "] "+line+"\n"); got != wantLines {
		t.Errorf("got %d console lines, want %d", got, wantLines)
	}
}

func TestCloseSkipsStuckConsole(t *testing.T) {
	reader, _ := replaceStdout(t)

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for range 1500 {
			logger.Info("line")
		}
		logger.Close()
	}()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Error("Close waited for the console")
	}

	_ = reader.Close()
	<-finished
}
