package player

import (
	"fmt"
	"math"
	"noraegaori/internal/audio/analysis"
	"noraegaori/internal/audio/dsp"
	"noraegaori/internal/audio/ffmpeg"
	"noraegaori/internal/audio/opus"
	"noraegaori/internal/audio/transition"

	"noraegaori/internal/logger"
	"noraegaori/internal/queue"
)

const outroMaxTailFrames = 200

type outroState struct {
	armed       bool
	committed   bool
	startFrame  int
	outroFrames int
	appliedNext int
	processor   *transition.Processor
	tail        *transition.Tail
	tailBuf     []int16
	opusScratch []byte
}

func newOutroState() *outroState {
	return &outroState{}
}

func planOutroWindow(es *ffmpeg.EndState, sentFrames int, fade *fadeSettings) (int, int, bool) {
	outroFrames, _ := transition.CrossfadeFrames(fade.autoMix, fade.autoMixBeats, fade.crossfadeSec, es.Analysis)
	if outroFrames < minUsableCrossfadeFrames {
		return 0, 0, false
	}

	effectiveEnd := es.TotalFrames - es.SilentTailFrames
	startFrame := effectiveEnd - outroFrames
	if startFrame < sentFrames+1 {
		return 0, 0, false
	}
	return startFrame, outroFrames, true
}

func (os *outroState) plan(player *GuildPlayer, es *ffmpeg.EndState, sentFrames int, fade *fadeSettings) bool {
	if os.armed == true || os.committed == true {
		return false
	}
	if fade.autoMix == false || fade.repeatMode == queue.RepeatSingle {
		return false
	}

	trackAnalysis := es.Analysis
	startFrame, outroFrames, ok := planOutroWindow(es, sentFrames, fade)
	if ok == false {
		return false
	}

	guildID := player.GuildID
	song := soleQueuedSong(guildID)
	if song == nil {
		return false
	}

	effectiveEnd := es.TotalFrames - es.SilentTailFrames

	resolved := transition.ResolveStyles(transition.OutroRecipe(), fade.styleOverrides, songOverrides(song))
	recipe := &resolved.Recipe
	if recipe.IsOutroDefault() == true {
		return false
	}

	periodSec := analysisPeriodSec(trackAnalysis)
	resolved.ClampRolls(periodSec, outroFrames)

	startFrame = snapOutroStart(startFrame, es, recipe)
	if startFrame < sentFrames+1 {
		startFrame = sentFrames + 1
	}
	if startFrame >= effectiveEnd {
		return false
	}

	os.armed = true
	os.startFrame = startFrame
	os.outroFrames = effectiveEnd - startFrame
	os.processor = transition.NewProcessor(recipe, &transition.Window{
		Frames:    os.outroFrames,
		PeriodSec: periodSec,
		Bars:      outroBars(os.outroFrames, periodSec),
	})
	os.appliedNext = 0

	logger.Debugf("planned at frame %d (%d frames) for guild: %s", startFrame, os.outroFrames, guildID)
	logger.Debugf("recipe %s (%s) [%s] for guild: %s", recipe,
		describeOutroInput(trackAnalysis), describeStyleSources(resolved.Sources), guildID)
	return true
}

func soleQueuedSong(guildID string) *queue.Song {
	q, err := queue.GetQueue(guildID, true)
	if err != nil || q == nil || q.SongCount() == 0 {
		return nil
	}
	if q.SongCount() > 1 {
		return nil
	}
	if q.SongAt(0).IsLive() == true {
		return nil
	}
	return q.SongAt(0)
}

func snapOutroStart(startFrame int, es *ffmpeg.EndState, recipe *transition.Recipe) int {
	trackAnalysis := es.Analysis
	if trackAnalysis == nil {
		return startFrame
	}
	if transition.LoopBeatCount(recipe.Loop) >= analysis.BarBeats {
		return snapTransitionToBar(startFrame, es.TailStartFrame, trackAnalysis)
	}
	return snapTransitionToGrid(startFrame, es.TailStartFrame, trackAnalysis)
}

func outroBars(frames int, periodSec float64) int {
	if periodSec <= 0 {
		return 0
	}
	return int(math.Round(float64(frames) / dsp.FramesPerSecond / (analysis.BarBeats * periodSec)))
}

func describeOutroInput(a *analysis.TrackAnalysis) string {
	if a == nil {
		return "analysis unavailable"
	}
	return fmt.Sprintf("bpm=%.1f key=%s period=%.4f", a.BPM, analysis.FifthsCode(a.Tonic, a.Minor), a.PeriodSec)
}

func (os *outroState) cancel() {
	if os.committed == true {
		return
	}
	if os.armed == true {
		os.armed = false
		os.processor = nil
		os.appliedNext = 0
	}
}

func (os *outroState) running(sentFrames int) bool {
	return os.armed == true && os.processor != nil && sentFrames >= os.startFrame
}

func (os *outroState) process(frame []int16, sentFrames int, volume float64) {
	if os.running(sentFrames) == false {
		return
	}
	if os.committed == false {
		os.committed = true
		logger.Debugf("started at frame %d", sentFrames)
	}

	progress := 0.0
	if os.outroFrames > 0 {
		progress = float64(os.appliedNext) / float64(os.outroFrames)
	}
	if progress > 1 {
		progress = 1
	}

	dsp.FloatToFrame(os.processor.Fade(frame, progress, volume), frame)
	os.appliedNext++
}

func (os *outroState) flush(player *GuildPlayer, conn voiceConnection, stopCh chan struct{}, enc *opus.Encoder, sentFrames *int) {
	if os.committed == false || os.processor == nil {
		return
	}
	if os.tail == nil {
		os.tail = os.processor.MakeTail()
	}
	if os.tail == nil {
		return
	}
	if os.tailBuf == nil {
		os.tailBuf = make([]int16, frameSize*channels)
	}
	if os.opusScratch == nil {
		os.opusScratch = make([]byte, maxOpusFrameBytes)
	}

	emitted := 0
	for emitted < outroMaxTailFrames {
		for i := range os.tailBuf {
			os.tailBuf[i] = 0
		}
		more := os.tail.Apply(os.tailBuf)

		opusLen, err := enc.Encode(os.tailBuf, os.opusScratch)
		if err != nil {
			logger.Errorf("opus encoding error: %v", err)
			return
		}

		packet := make([]byte, opusLen)
		copy(packet, os.opusScratch[:opusLen])

		if sendFrame(conn, packet, stopCh) != nil {
			return
		}

		*sentFrames++
		emitted++
		if more == false {
			break
		}
	}

	if emitted > 0 {
		logger.Debugf("flushed %d tail frames for guild: %s", emitted, player.GuildID)
	}
}
