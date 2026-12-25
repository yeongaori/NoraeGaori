package player

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"noraegaori/internal/audio/analysis"
	"noraegaori/internal/audio/dsp"
	"noraegaori/internal/audio/ffmpeg"
	"noraegaori/internal/logger"
	"noraegaori/internal/messages"
	"noraegaori/internal/queue"
	"noraegaori/internal/youtube"

	"github.com/bwmarrin/discordgo"
)

const skipEdgeSec = 1.0

var (
	fetchSkipSegments = youtube.GetSkipSegments

	errSkipSegmentsMissing = errors.New("skip segments were not loaded before the crossfade")
)

type songPart struct {
	startSec float64
	endSec   float64
	hasNext  bool
}

func (part songPart) startMs() int {
	return int(math.Round(part.startSec * 1000))
}

func (part songPart) lengthSec(songSec float64) float64 {
	endSec := part.endSec
	if endSec == 0 {
		endSec = songSec
	}
	return max(0, endSec-part.startSec)
}

func (part songPart) isHeadCut() bool {
	return part.startSec > 0 || (part.endSec > 0 && part.endSec < analysisHeadSecs)
}

func findNextPart(segments []youtube.SkipSegment, positionSec, songSec float64) (songPart, bool) {
	part := songPart{startSec: positionSec}
	for _, segment := range segments {
		if segment.End <= part.startSec {
			continue
		}
		if segment.Start > part.startSec+skipEdgeSec {
			part.endSec = segment.Start
			_, part.hasNext = findNextPart(segments, part.endSec, songSec)
			return part, true
		}
		part.startSec = segment.End
	}

	if songSec > 0 && part.startSec >= songSec-skipEdgeSec {
		return songPart{startSec: positionSec}, false
	}
	return part, true
}

func lookupSkipSegments(ctx context.Context, guildID string, song *queue.Song) ([]youtube.SkipSegment, bool) {
	if isEnabled, err := queue.GetSponsorBlock(guildID); err != nil || isEnabled == false {
		return nil, false
	}

	segments, err := fetchSkipSegments(ctx, song.URL())
	if err != nil {
		logger.Debugf("Failed to get skip segments for %s: %v", song.Title(), err)
		return nil, false
	}
	return segments, true
}

func getCachedSkipSegments(guildID string, song *queue.Song) ([]youtube.SkipSegment, error) {
	if isEnabled, err := queue.GetSponsorBlock(guildID); err != nil || isEnabled == false {
		return nil, nil
	}

	preCacheStoreMu.RLock()
	defer preCacheStoreMu.RUnlock()

	cached := lookupPreCacheLocked(guildID, song.ID())
	if cached == nil || cached.HasSkipSegments == false {
		return nil, errSkipSegmentsMissing
	}
	return cached.SkipSegments, nil
}

func lookupNextHead(guildID string, song *queue.Song, part songPart) *analysis.TrackAnalysis {
	if part.isHeadCut() == false {
		return LookupAnalysis(guildID, song, analysis.SegmentHead)
	}

	cached := GetCachedAnalysis(guildID, song.ID())
	if cached == nil {
		return nil
	}
	head := *cached
	head.Offset -= part.startSec
	return &head
}

func resolveSkipSegments(player *GuildPlayer, song *queue.Song, isSkipping bool) ([]youtube.SkipSegment, error) {
	player.mu.Lock()
	pending := player.PendingStream
	segments := player.skipSegments
	isKnown := player.skipSegmentsSongID == song.ID()
	player.mu.Unlock()
	if pending != nil && pending.SongID == song.ID() && song.SeekTime() == 0 {
		return pending.SkipSegments, pending.SkipSegmentsErr
	}
	if isSkipping == false {
		return nil, nil
	}
	if isKnown == true {
		return segments, nil
	}

	if cached, err := getCachedSkipSegments(player.GuildID, song); err == nil {
		return cached, nil
	}
	return fetchSkipSegments(context.Background(), song.URL())
}

func (p *songPlayback) resolveStream() error {
	isSkipping := p.queue.Settings().SponsorBlock == true && p.song.IsLive() == false

	var segments []youtube.SkipSegment
	var lookupErr error
	var lookup sync.WaitGroup
	lookup.Go(func() {
		segments, lookupErr = resolveSkipSegments(p.player, p.song, isSkipping)
	})

	streamURL, hasPending, err := resolveSongStreamURL(p.player, p.song, p.guildID, p.bitrate)
	if err != nil {
		return err
	}
	p.streamURL = streamURL
	p.hasPending = hasPending

	lookup.Wait()
	if isSkipping == false && len(segments) == 0 {
		return nil
	}
	p.skipSegments = segments
	p.player.mu.Lock()
	p.player.skipSegments = segments
	p.player.skipSegmentsSongID = p.song.ID()
	p.player.mu.Unlock()

	if lookupErr != nil {
		logger.Warnf("Failed to get skip segments for %s: %v", p.song.Title(), lookupErr)
		go announceSkipFailure(p.session, p.guildID, p.song)
	}
	return nil
}

func sendSkipFailureMessage(session *discordgo.Session, guildID string, song *queue.Song) {
	textChannelID, ok := textChannelOf(guildID)
	if ok == false {
		return
	}

	player := &messages.T(guildID).Player
	embed := songEmbed(guildID, messages.ColorWarning, player.SkipSegmentsFailedTitle, player.SkipSegmentsFailedDesc, song)
	_, _ = session.ChannelMessageSendEmbed(textChannelID, embed)
}

func (s *playbackSession) enterPart(part songPart) {
	s.part = part
	s.crossfade.aEndSec = part.endSec
	s.hasTriedNextPart = false
	if part.hasNext == true {
		s.nextPart, _ = findNextPart(s.skipSegments, part.endSec, songSeconds(s.song))
	}
}

func (s *playbackSession) planPartEnd(es *ffmpeg.EndState) {
	s.partEndFrame = es.TotalFrames - s.frameOffset
	if s.fade.fadeOut == true {
		s.fadeOutStartFrame, s.fadeOutFrames = planFadeOutWindow(s.partEndFrame, s.sentFrames, s.fade.fadeOutSec)
	}
}

func (s *playbackSession) openNextPart() error {
	if s.nextPartStream != nil {
		return nil
	}

	s.hasTriedNextPart = true
	if s.streamURL == "" {
		streamURL, err := fetchStreamURL(youtube.WithPlaybackPriority(context.Background()), s.song.URL(), s.bitrate)
		if err != nil {
			return err
		}
		s.streamURL = streamURL
	}
	stream, err := openPlaybackStream(s.player, s.song, s.streamURL, s.nextPart, s.bitrate, s.normalization, &s.fade)
	if err != nil {
		return err
	}
	s.nextPartStream = stream
	return nil
}

func (s *playbackSession) prepareNextPart() {
	if s.part.hasNext == false || s.endPlanned == false || s.hasTriedNextPart == true || s.sentFrames < s.partEndFrame-nextStreamLeadFrames {
		return
	}
	if err := s.openNextPart(); err != nil {
		logger.Debugf("Failed to start the next part for guild %s: %v", s.guildID, err)
	}
}

func (s *playbackSession) switchToNextPart() (bool, error) {
	if s.part.hasNext == false {
		return false, nil
	}

	select {
	case err := <-s.stream.Errs():
		return false, err
	default:
	}

	if err := s.openNextPart(); err != nil {
		return false, fmt.Errorf("failed to start the next part: %w", err)
	}

	skippedSec := s.nextPart.startSec - s.part.endSec
	logger.Debugf("Skipping from %.1fs to %.1fs for guild: %s", s.part.endSec, s.nextPart.startSec, s.guildID)

	s.stream = s.nextPartStream
	s.nextPartStream = nil
	s.baseOffsetMs = s.nextPart.startMs()
	s.frameOffset = -s.sentFrames
	s.endPlanned = false
	s.fadeOutStartFrame = 0
	s.fadeOutFrames = 0
	s.fadingOutSet = false
	s.fadeInStartFrame = s.sentFrames
	s.fadeInFrames = 0
	if s.fade.fadeIn == true {
		s.fadeInFrames = int(s.fade.fadeInSec * dsp.FramesPerSecond)
	}
	s.enterPart(s.nextPart)

	s.player.mu.Lock()
	s.player.FadingOut = false
	s.player.PlaybackStart = s.player.PlaybackStart.Add(-time.Duration(skippedSec * float64(time.Second)))
	s.player.mu.Unlock()
	return true, nil
}
