package logger

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

const maxErrorLogBytes = 5 << 20

var (
	debugMode atomic.Bool

	errorLogFile *os.File
	errorLogMu   sync.Mutex

	outMu             sync.Mutex
	console           io.Writer = os.Stdout
	consoleIsTerminal bool
	output            io.Writer = os.Stdout
	earlyBuf          *bytes.Buffer
	logFile           *os.File
	logFilePath       string

	infoBadge = "\033[48;5;10m\x1b[37m INFO \033[0m"

	warnBadge = "\033[48;5;3m\x1b[37m WARN \033[0m"

	errorBadge = "\033[48;5;9m\x1b[37m ERRO \033[0m"

	debugBadge = "\033[48;5;202m\x1b[37m DEBG \033[0m"

	termBadge = "\033[48;5;6m\x1b[37m TERM \033[0m"
)

type lockedWriter struct{}

func (lockedWriter) Write(p []byte) (int, error) {
	outMu.Lock()
	defer outMu.Unlock()
	hideProgress()
	defer redrawProgress()
	return output.Write(p)
}

func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func Initialize(debug bool) {
	debugMode.Store(debug)

	outMu.Lock()
	console = createQueuedWriter(os.Stdout)
	consoleIsTerminal = isTerminal(os.Stdout)
	earlyBuf = &bytes.Buffer{}
	output = io.MultiWriter(earlyBuf, console)
	outMu.Unlock()

	log.SetOutput(lockedWriter{})
	log.SetFlags(0)

	openErrorLog()
}

func openErrorLog() {
	var err error
	errorLogFile, err = os.OpenFile("error.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		fmt.Printf("Warning: Failed to open error.log: %v\n", err)
		return
	}
	if err := debug.SetCrashOutput(errorLogFile, debug.CrashOptions{}); err != nil {
		fmt.Printf("Warning: Failed to save panics to error.log: %v\n", err)
	}
}

func rotateErrorLog() {
	_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
	_ = errorLogFile.Close()
	if err := os.Rename("error.log", "error.log.1"); err != nil {
		fmt.Printf("Warning: Failed to rotate error.log: %v\n", err)
	}
	openErrorLog()
}

func SetLogFile(path string) {
	outMu.Lock()
	defer outMu.Unlock()

	if path == logFilePath {
		return
	}

	hideProgress()
	progressLine = ""

	if logFile != nil {
		_ = logFile.Close()
		logFile = nil
	}
	logFilePath = path

	if path == "" || path == "off" || path == "none" {
		output = console
		earlyBuf = nil
		return
	}

	f, err := os.OpenFile(path, os.O_TRUNC|os.O_CREATE|os.O_WRONLY, 0600) // #nosec G304
	if err != nil {
		output = console
		earlyBuf = nil
		fmt.Printf("Warning: Failed to open log file %s: %v\n", path, err)
		return
	}

	if earlyBuf != nil {
		if _, err := f.Write(earlyBuf.Bytes()); err != nil {
			fmt.Printf("Warning: Failed to flush buffered logs to %s: %v\n", path, err)
		}
		earlyBuf = nil
	}
	logFile = f
	output = io.MultiWriter(f, console)
}

func Close() {
	outMu.Lock()
	if logFile != nil {
		_ = logFile.Close()
		logFile = nil
	}
	output = console
	queued, isQueued := console.(*queuedWriter)
	outMu.Unlock()

	if isQueued == true {
		queued.flush()
	}

	errorLogMu.Lock()
	defer errorLogMu.Unlock()
	if errorLogFile != nil {
		_ = errorLogFile.Close()
	}
}

func printLine(badge, tag, message string) {
	outMu.Lock()
	defer outMu.Unlock()
	hideProgress()
	_, _ = fmt.Fprintf(output, "%s [%s] %s\n", badge, tag, message)
	redrawProgress()
}

func logToFile(level, tag, message string) {
	errorLogMu.Lock()
	defer errorLogMu.Unlock()

	if errorLogFile == nil {
		return
	}

	timestamp := time.Now().Format("2006-01-02 15:04:05.000")
	line := fmt.Sprintf("[%s] [%s] [%s] %s\n", timestamp, level, tag, message)
	if info, err := errorLogFile.Stat(); err == nil && info.Size()+int64(len(line)) > maxErrorLogBytes {
		rotateErrorLog()
	}
	if _, err := errorLogFile.WriteString(line); err != nil {
		fmt.Printf("Warning: Failed to write to error log: %v\n", err)
	}
}

func emit(badge, fileLevel, tag, message string) {
	printLine(badge, tag, message)
	if fileLevel != "" {
		logToFile(fileLevel, tag, message)
	}
}

func Info(message string) {
	emit(infoBadge, "", callerTag(1), message)
}

func Warn(message string) {
	emit(warnBadge, "WARN", callerTag(1), message)
}

func Error(message string) {
	emit(errorBadge, "ERRO", callerTag(1), message)
}

func Debug(message string) {
	if debugMode.Load() == false {
		return
	}
	emit(debugBadge, "", callerTag(1), message)
}

func Term(message string) {
	emit(termBadge, "", callerTag(1), message)
}

func Infof(format string, args ...interface{}) {
	emit(infoBadge, "", callerTag(1), fmt.Sprintf(format, args...))
}

func Warnf(format string, args ...interface{}) {
	emit(warnBadge, "WARN", callerTag(1), fmt.Sprintf(format, args...))
}

func Errorf(format string, args ...interface{}) {
	emit(errorBadge, "ERRO", callerTag(1), fmt.Sprintf(format, args...))
}

func Debugf(format string, args ...interface{}) {
	if debugMode.Load() == false {
		return
	}
	emit(debugBadge, "", callerTag(1), fmt.Sprintf(format, args...))
}
