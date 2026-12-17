package logger

import (
	"bytes"
	"fmt"
	"io"
	"time"
)

const (
	consoleBufferSize   = 1024
	consoleFlushTimeout = time.Second
)

type queuedWriter struct {
	target  io.Writer
	tasks   chan func()
	skipped int
}

func createQueuedWriter(target io.Writer) *queuedWriter {
	writer := &queuedWriter{target: target, tasks: make(chan func(), consoleBufferSize)}
	go func() {
		for task := range writer.tasks {
			task()
		}
	}()
	return writer
}

func (writer *queuedWriter) Write(p []byte) (int, error) {
	var text []byte
	if writer.skipped > 0 {
		text = fmt.Appendf(text, "Skipped %d console lines\n", writer.skipped)
	}
	text = append(text, p...)

	select {
	case writer.tasks <- func() { _, _ = writer.target.Write(text) }:
		writer.skipped = 0
	default:
		writer.skipped += bytes.Count(p, []byte("\n"))
	}
	return len(p), nil
}

func (writer *queuedWriter) flush() {
	deadline := time.After(consoleFlushTimeout)
	written := make(chan struct{})

	select {
	case writer.tasks <- func() { close(written) }:
	case <-deadline:
		return
	}
	select {
	case <-written:
	case <-deadline:
	}
}
