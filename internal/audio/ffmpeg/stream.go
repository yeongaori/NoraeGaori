package ffmpeg

import (
	"encoding/binary"
	"fmt"
	"io"
	"noraegaori/internal/audio/analysis"
	"noraegaori/internal/audio/dsp"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"noraegaori/internal/logger"
)

const (
	StallTimeout = 30 * time.Second

	BufSize             = 2000
	ShortBufSize        = 500
	tailSamplesPerFrame = 480
	TailWindowSeconds   = 90
	tailCapacitySamples = 24000 * TailWindowSeconds
	framesPerSecond     = dsp.FramesPerSecond
	stderrTailBytes     = 2048
)

type EndState struct {
	TotalFrames      int
	Analysis         *analysis.TrackAnalysis
	TailStartFrame   int
	SilentTailFrames int
}

type Stream struct {
	pcmChan  chan []int16
	errChan  chan error
	stopChan chan struct{}
	stopOnce sync.Once
	ffmpeg   *exec.Cmd
	stdin    io.Closer
	endState atomic.Pointer[EndState]
	diag     *stderrTail
	onExit   func()
	waited   bool
	waitErr  error
}

type stderrTail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *stderrTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.buf = append(t.buf, p...)
	if len(t.buf) > stderrTailBytes {
		t.buf = t.buf[len(t.buf)-stderrTailBytes:]
	}
	return len(p), nil
}

func (t *stderrTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()

	return strings.TrimSpace(string(t.buf))
}

type monoTail struct {
	buf      []int16
	capacity int
	count    int
	start    int
	produced int64
}

func newMonoTail(capacity int) *monoTail {
	return &monoTail{buf: make([]int16, capacity), capacity: capacity}
}

func (m *monoTail) append(s int16) {
	if m.count < m.capacity {
		m.buf[(m.start+m.count)%m.capacity] = s
		m.count++
	} else {
		m.buf[m.start] = s
		m.start = (m.start + 1) % m.capacity
	}
	m.produced++
}

func (m *monoTail) snapshot() ([]float32, int64) {
	samples := make([]float32, m.count)
	for i := range samples {
		samples[i] = float32(m.buf[(m.start+i)%m.capacity]) / 32768
	}
	return samples, m.produced - int64(m.count)
}

func Args(streamURL string, seekSeconds, endSeconds float64, normalization bool, tempo Tempo) []string {
	args := []string{
		"-hide_banner",
		"-nostats",
		"-loglevel", "error",
		"-reconnect", "1",
		"-reconnect_streamed", "1",
		"-reconnect_delay_max", "5",
	}

	if seekSeconds > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", seekSeconds))
	}
	if endSeconds > 0 {
		args = append(args, "-to", fmt.Sprintf("%.3f", endSeconds))
	}

	args = append(args, "-i", streamURL)
	args = append(args, audioFilters(normalization, tempo)...)

	args = append(args,
		"-f", "s16le",
		"-ar", "48000",
		"-ac", "2",
		"pipe:1",
	)
	return args
}

func PipeArgs(normalization bool) []string {
	args := []string{"-hide_banner", "-nostats", "-loglevel", "error", "-i", "pipe:0"} //nolint:prealloc
	args = append(args, audioFilters(normalization, Tempo{})...)

	args = append(args,
		"-f", "s16le",
		"-ar", "48000",
		"-ac", "2",
		"pipe:1",
	)
	return args
}

func StartPipe(binary string, args []string, stdin io.ReadCloser, collectTail bool, onExit func()) (*Stream, error) {
	return start(binary, args, stdin, collectTail, BufSize, onExit)
}

func Start(binary string, args []string, collectTail bool, bufSize int, onExit func()) (*Stream, error) {
	return start(binary, args, nil, collectTail, bufSize, onExit)
}

func start(binary string, args []string, stdin io.ReadCloser, collectTail bool, bufSize int, onExit func()) (*Stream, error) {
	ffmpeg := exec.Command(binary, args...) // #nosec G204
	closeStdin := func() {}
	if stdin != nil {
		ffmpeg.Stdin = stdin
		closeStdin = func() {
			_ = stdin.Close()
		}
	}

	diag := &stderrTail{}
	ffmpeg.Stderr = diag

	stdout, err := ffmpeg.StdoutPipe()
	if err != nil {
		closeStdin()
		return nil, fmt.Errorf("failed to create stdout pipe: %w", err)
	}

	if err := ffmpeg.Start(); err != nil {
		closeStdin()
		return nil, fmt.Errorf("failed to start ffmpeg: %w", err)
	}

	s := &Stream{
		pcmChan:  make(chan []int16, bufSize),
		errChan:  make(chan error, 1),
		stopChan: make(chan struct{}),
		ffmpeg:   ffmpeg,
		stdin:    stdin,
		diag:     diag,
		onExit:   onExit,
	}

	go s.produce(stdout, collectTail)
	return s, nil
}

func (s *Stream) PCM() <-chan []int16 {
	return s.pcmChan
}

func (s *Stream) Errs() <-chan error {
	return s.errChan
}

func (s *Stream) EndState() *EndState {
	return s.endState.Load()
}

func (s *Stream) Buffered() int {
	return len(s.pcmChan)
}

func (s *Stream) Diagnostics() string {
	if s.diag == nil {
		return ""
	}

	if detail := s.diag.String(); detail != "" {
		return ": " + detail
	}
	return ""
}

func (s *Stream) killFFmpeg() {
	if s.ffmpeg != nil && s.ffmpeg.Process != nil {
		if err := s.ffmpeg.Process.Kill(); err != nil {
			logger.Debugf("Failed to kill ffmpeg: %v", err)
		}
	}
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
}

func (s *Stream) Stop() {
	s.stopOnce.Do(func() {
		close(s.stopChan)
		s.killFFmpeg()
	})
}

func (s *Stream) wait() error {
	if s.waited == false {
		s.waited = true
		s.waitErr = s.ffmpeg.Wait()
	}
	return s.waitErr
}

func (s *Stream) reap() {
	if err := s.wait(); err != nil {
		logger.Debugf("ffmpeg exited: %v", err)
	}
	if s.onExit != nil {
		s.onExit()
	}
}

func (s *Stream) produce(stdout io.Reader, collectTail bool) {
	defer close(s.pcmChan)
	defer s.reap()
	defer func() {
		if s.stdin != nil {
			_ = s.stdin.Close()
		}
	}()

	var tail *monoTail
	if collectTail == true {
		tail = newMonoTail(tailCapacitySamples)
	}

	readBuf := make([]byte, dsp.FrameSize*dsp.Channels*2)
	readErr := make(chan error, 1)
	stallTimer := time.NewTimer(StallTimeout)
	defer stallTimer.Stop()

	frameCount := 0
	for {
		pcmBuf := make([]int16, dsp.FrameSize*dsp.Channels)

		go func() {
			_, err := io.ReadFull(stdout, readBuf)
			readErr <- err
		}()

		err, isRead := s.awaitRead(readErr, stallTimer, frameCount)
		if isRead == false || s.finishRead(err, frameCount, tail) == true {
			return
		}

		decodeFrame(pcmBuf, readBuf)

		if tail != nil {
			appendTail(tail, pcmBuf)
		}

		select {
		case s.pcmChan <- pcmBuf:
		case <-s.stopChan:
			s.killFFmpeg()
			s.errChan <- fmt.Errorf("playback stopped by user")
			return
		}

		frameCount++
	}
}

func (s *Stream) awaitRead(readErr <-chan error, stallTimer *time.Timer, frameCount int) (error, bool) {
	if stallTimer.Stop() == false {
		select {
		case <-stallTimer.C:
		default:
		}
	}
	stallTimer.Reset(StallTimeout)

	select {
	case err := <-readErr:
		return err, true
	case <-stallTimer.C:
		s.killFFmpeg()
		s.errChan <- fmt.Errorf("stream stalled: no data received for %v (after %d frames)", StallTimeout, frameCount)
		return nil, false
	case <-s.stopChan:
		s.killFFmpeg()
		s.errChan <- fmt.Errorf("playback stopped by user")
		return nil, false
	}
}

func (s *Stream) finishRead(err error, frameCount int, tail *monoTail) bool {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		waitErr := s.wait()
		if waitErr != nil && frameCount == 0 {
			s.errChan <- fmt.Errorf("ffmpeg produced no audio: %w%s", waitErr, s.Diagnostics())
			return true
		}
		s.finishEndState(frameCount, tail)
		return true
	}
	if err != nil {
		s.killFFmpeg()
		s.errChan <- fmt.Errorf("pcm read error: %w", err)
		return true
	}
	return false
}

func decodeFrame(pcmBuf []int16, readBuf []byte) {
	for i := range pcmBuf {
		pcmBuf[i] = int16(binary.LittleEndian.Uint16(readBuf[i*2:])) // #nosec G115
	}
}

func (s *Stream) finishEndState(totalFrames int, tail *monoTail) {
	es := &EndState{TotalFrames: totalFrames}
	if tail != nil {
		samples, startSample := tail.snapshot()
		lead, trail := dsp.SilentEdges(samples)
		es.SilentTailFrames = trail / tailSamplesPerFrame
		if es.SilentTailFrames > 0 {
			logger.Debugf("trailing silence detected: %d frames (%.1fs)", es.SilentTailFrames, float64(es.SilentTailFrames)/framesPerSecond)
		}

		if tail, err := analysis.AnalyzeAfterLead(samples[:len(samples)-trail], lead, analysis.SampleRate); err == nil {
			es.Analysis = tail
		} else {
			logger.Debugf("tail analysis failed: %v", err)
		}
		es.TailStartFrame = int(startSample / tailSamplesPerFrame)
	}
	s.endState.Store(es)
}

func appendTail(tail *monoTail, pcmBuf []int16) {
	for i := 0; i+1 < len(pcmBuf); i += 4 {
		l := int32(pcmBuf[i])
		r := int32(pcmBuf[i+1])
		tail.append(int16((l + r) / 2)) // #nosec G115
	}
}
