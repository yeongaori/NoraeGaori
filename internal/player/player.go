package player

import (
	"context"
	"errors"
	"io"
	"noraegaori/internal/audio/analysis"
	"noraegaori/internal/audio/dsp"
	"sync"
	"sync/atomic"
	"time"

	"noraegaori/internal/dependency"
	"noraegaori/internal/lockmap"
	"noraegaori/internal/logger"
	"noraegaori/internal/queue"
	"noraegaori/internal/youtube"

	"github.com/bwmarrin/discordgo"
)

var (
	ErrQueueEmpty            = errors.New("queue is empty after skip")
	ErrPlaybackAlreadyActive = errors.New("playback is already active for this guild")
	ErrCommandQueueFull      = errors.New("command queue is full")
	ErrCommandTimeout        = errors.New("command timed out")
	ErrNotPlaying            = errors.New("not playing")
	ErrSongChanged           = errors.New("song changed before the seek")
	errSessionHalted         = errors.New("playback session was halted")
)

var (
	playLockWait         = 2 * time.Second
	resumeCommandTimeout = 30 * time.Second
	leaveCommandTimeout  = 15 * time.Second
	voiceRejoinDelay     = 3 * time.Second
	sessionExitWait      = 5 * time.Second
	recentCommandWindow  = 10 * time.Second
)

const (
	channels   = dsp.Channels
	frameRate  = dsp.SampleRate
	frameSize  = dsp.FrameSize
	maxRetries = 3

	voiceRejoinAttempts = 10

	commandBufferSize = 10

	healthyPlaybackFrames  = 500
	preCacheIntervalFrames = 250
	maxOpusFrameBytes      = 1500
	framePacingWarnDelay   = 100 * time.Millisecond
)

type Command struct {
	Type    string
	Session *discordgo.Session
	GuildID string
	Done    chan error
}

type GuildPlayer struct {
	GuildID          string
	VoiceConn        voiceConnection
	VoiceChannelID   string
	Playing          bool
	Paused           bool
	Loading          bool
	TogglingNorm     bool
	Seeking          bool
	Volume           float64
	stopChan         chan struct{}
	PlaybackDone     chan struct{}
	CommandChan      chan Command
	QuitChan         chan struct{}
	PlaybackStart    time.Time
	mu               sync.Mutex
	voiceMu          sync.Mutex
	processorRunning atomic.Bool
	dispatch         func(Command) error
	PendingStream    *PendingStream
	FadingOut        bool
	FadingIn         bool
	stopFade         *stopFade
	AutoMixAdvanced  bool
	FadeInNext       bool
	SeekTargetMs     int
	TrimStartMs      int
	TrimEndMs        int
	transitionArmed  atomic.Bool
	halted           bool
	sessionDone      chan struct{}
	lastCommand      string
	lastCommandAt    time.Time
	ffmpeg           ffmpegPin

	skipSegments       []youtube.SkipSegment
	skipSegmentsSongID int
}

type fadeSettings struct {
	fadeIn         bool
	fadeOut        bool
	autoMix        bool
	crossfade      bool
	trimSilence    bool
	fadeInSec      float64
	fadeOutSec     float64
	crossfadeSec   float64
	autoMixBeats   int
	repeatMode     int
	styleOverrides queue.Overrides
}

var (
	players   = make(map[string]*GuildPlayer)
	playersMu sync.RWMutex

	playLocks lockmap.Map

	loadingMessages   = make(map[string]*discordgo.Message)
	loadingMessagesMu sync.RWMutex

	reconnectNotices guildMessages
	rateLimitNotices guildMessages

	preCacheStore   = make(map[string]*PreCache)
	preCacheStoreMu sync.RWMutex

	playbackRetries   = make(map[string]int)
	playbackRetriesMu sync.Mutex

	announcedSongs   = make(map[string]int)
	announcedSongsMu sync.Mutex

	onSongStartCallback     func(guildID string)
	onPlaybackEndedCallback func(guildID string)
	callbackMu              sync.RWMutex

	resumePlayback func(*discordgo.Session, string) error

	playCurrentSong func(*discordgo.Session, string) playResult

	getLiveStreamPipe = func(url string, bitrate, seekTime int, ffmpeg *dependency.Binary) (io.ReadCloser, error) {
		return youtube.GetStreamPipe(url, bitrate, seekTime, ffmpeg)
	}

	fetchStreamURL = youtube.GetStreamURLContext

	retryDelay = 2 * time.Second

	joinVoiceChannel func(session *discordgo.Session, guildID, channelID string) (voiceConnection, error)

	announceNowPlaying        func(session *discordgo.Session, guildID string, song *queue.Song, q *queue.Queue)
	announcePlaybackEnd       func(session *discordgo.Session, guildID, reason string, isLeaving bool)
	announceReconnect         func(session *discordgo.Session, guildID string, song *queue.Song)
	announceRateLimit         func(session *discordgo.Session, guildID string, song *queue.Song)
	announceSkipFailure       func(session *discordgo.Session, guildID string, song *queue.Song)
	rateLimitCooldown         = youtube.RateLimitCooldown
	dismissLoadingMessage     func(session *discordgo.Session, guildID string)
	lookupVoiceChannelBitrate func(session *discordgo.Session, channelID string) int
	announceSongError         func(session *discordgo.Session, guildID string, song *queue.Song, reason string)
	announceAutoPause         func(session *discordgo.Session, guildID, voiceChannelID string)
	announcePlaybackCrash     func(session *discordgo.Session, guildID string, song *queue.Song)
	resumeAutoPaused          func(session *discordgo.Session, guildID string)
)

func init() {
	playCurrentSong = playSingleSong
	resumePlayback = startPlaybackSession
	joinVoiceChannel = JoinVoice
	announceNowPlaying = sendNowPlaying
	announcePlaybackEnd = sendEndMessage
	announceReconnect = sendReconnectMessage
	announceRateLimit = sendRateLimitMessage
	announceSkipFailure = sendSkipFailureMessage
	dismissLoadingMessage = deleteLoadingMessage
	lookupVoiceChannelBitrate = readChannelBitrate
	announceSongError = sendSongErrorMessage
	announceAutoPause = sendAutoPauseNotice
	announcePlaybackCrash = sendCrashMessage
	resumeAutoPaused = ResumeOrStart
}

func readChannelBitrate(session *discordgo.Session, channelID string) int {
	if channelID == "" {
		return 0
	}

	channel, err := session.Channel(channelID)
	if err != nil || channel == nil {
		logger.Warnf("Could not get voice channel info for bitrate: %v", err)
		return 0
	}

	logger.Debugf("Voice channel bitrate: %d bps (%d kbps)", channel.Bitrate, channel.Bitrate/1000)
	return channel.Bitrate
}

func deleteLoadingMessage(session *discordgo.Session, guildID string) {
	lm := GetLoadingMessage(guildID)
	if lm == nil {
		return
	}

	_ = session.ChannelMessageDelete(lm.ChannelID, lm.ID)
	DeleteLoadingMessage(guildID)
}

type PreCache struct {
	StreamURL  string
	SongID     int
	Timestamp  time.Time
	CancelFunc context.CancelFunc
	Analysis   *analysis.TrackAnalysis
	FailedAt   time.Time

	SkipSegments    []youtube.SkipSegment
	HasSkipSegments bool
}

func IsPlaybackActive(guildID string) bool {
	player := registeredPlayer(guildID)
	if player == nil {
		return false
	}

	player.mu.Lock()
	defer player.mu.Unlock()

	return player.Playing == true || player.Loading == true
}

func GetPlayer(guildID string) *GuildPlayer {
	playersMu.Lock()
	defer playersMu.Unlock()

	return ensurePlayerLocked(guildID)
}

func ensurePlayerLocked(guildID string) *GuildPlayer {
	if player, exists := players[guildID]; exists == true {
		if player.processorRunning.CompareAndSwap(false, true) == true {
			logger.Warnf("Processor not running for guild %s, restarting", guildID)

			player.CommandChan = make(chan Command, commandBufferSize)
			player.QuitChan = make(chan struct{})

			go player.processCommands()
		}

		return player
	}

	player := &GuildPlayer{
		GuildID:      guildID,
		Playing:      false,
		Paused:       false,
		Loading:      false,
		Volume:       1.0,
		stopChan:     make(chan struct{}),
		PlaybackDone: make(chan struct{}, 1),
		CommandChan:  make(chan Command, commandBufferSize),
		QuitChan:     make(chan struct{}),
	}
	player.processorRunning.Store(true)
	players[guildID] = player

	go player.processCommands()

	return player
}

func sendCommandToPlayer(guildID string, cmd Command) error {
	playersMu.Lock()
	defer playersMu.Unlock()

	player := ensurePlayerLocked(guildID)

	select {
	case player.CommandChan <- cmd:
		return nil
	default:
		logger.Warnf("Command queue full for guild %s", guildID)
		return ErrCommandQueueFull
	}
}

func DeletePlayer(guildID string) {
	playersMu.Lock()
	player, exists := players[guildID]
	if exists == false {
		playersMu.Unlock()
		return
	}
	delete(players, guildID)
	close(player.QuitChan)
	playersMu.Unlock()

	clearRetryCounts(guildID)
	forgetAwaiting(guildID)

	logger.Debugf("Stopped command processor for guild: %s", guildID)
}

func SetOnSongStart(callback func(guildID string)) {
	setGuildCallback(&onSongStartCallback, callback)
}

func callOnSongStart(guildID string) {
	callGuildCallback(&onSongStartCallback, guildID)
}

func SetOnPlaybackEnded(callback func(guildID string)) {
	setGuildCallback(&onPlaybackEndedCallback, callback)
}

func callOnPlaybackEnded(guildID string) {
	callGuildCallback(&onPlaybackEndedCallback, guildID)
}

func setGuildCallback(target *func(guildID string), callback func(guildID string)) {
	callbackMu.Lock()
	defer callbackMu.Unlock()
	*target = callback
}

func callGuildCallback(callback *func(guildID string), guildID string) {
	callbackMu.RLock()
	fn := *callback
	callbackMu.RUnlock()

	if fn != nil {
		fn(guildID)
	}
}
