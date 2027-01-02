package youtube

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"noraegaori/internal/dependency"
	"noraegaori/internal/logger"
	"noraegaori/internal/messages"
	ytdlpUpdater "noraegaori/internal/ytdlp"

	"github.com/lrstanley/go-ytdlp"
	"github.com/ppalone/ytsearch"
)

const LiveDuration = "🔴 LIVE"

const streamURLTemplate = "%(urls)s %(available_at|0)d"

func applyJsRuntime(cmd *ytdlp.Command) *ytdlp.Command {
	if rt := dependency.JsRuntimeArg(); rt != "" {
		return cmd.JsRuntimes(rt)
	}
	return cmd
}

func ytdlpCommand() *ytdlp.Command {
	return ytdlp.New().SetExecutable(ytdlpUpdater.GetBinaryPath())
}

func runYtDlp(ctx context.Context, cmd *ytdlp.Command, url string) (*ytdlp.Result, error) {
	cookiesPath, removeCookies := ytdlpUpdater.CopyYouTubeCookies()
	defer removeCookies()
	if cookiesPath != "" {
		cmd = cmd.Cookies(cookiesPath)
	}
	result, err := cmd.Run(ctx, url)
	if result != nil {
		ytdlpUpdater.WarnInvalidYouTubeCookies(result.Stderr)
	}
	return result, err
}

func videoInfoCommand() *ytdlp.Command {
	cmd := ytdlpCommand().
		DumpJSON().
		NoPlaylist()
	return applyJsRuntime(cmd).
		Format("bestaudio/best")
}

func isLiveOrUpcoming(info *ytdlp.ExtractedInfo) bool {
	return info.LiveStatus != nil && (*info.LiveStatus == ytdlp.ExtractedLiveStatusIsLive ||
		*info.LiveStatus == ytdlp.ExtractedLiveStatusIsUpcoming)
}

func durationLabel(info *ytdlp.ExtractedInfo) (string, bool) {
	if isLiveOrUpcoming(info) == true {
		return LiveDuration, true
	}
	if info.Duration != nil && *info.Duration > 0 {
		return messages.FormatDuration(int(*info.Duration)), false
	}
	return "Unknown", false
}

func lastThumbnail(info *ytdlp.ExtractedInfo) string {
	if len(info.Thumbnails) == 0 {
		return ""
	}
	return info.Thumbnails[len(info.Thumbnails)-1].URL
}

func SaveStreamFailure(url string, err error) {
	saveVersionResult(url, err)
	ytdlpUpdater.RequestUpdateCheck()
}

func saveVersionResult(url string, err error) {
	versionmanager := ytdlpUpdater.GetVersionManager()
	if versionmanager == nil {
		return
	}
	version := versionmanager.GetActiveVersion()
	if version == "" {
		return
	}
	videoID := extractVideoID(url)
	if err == nil {
		versionmanager.SaveSuccess(version, videoID)
	} else {
		versionmanager.SaveError(version, videoID, err.Error())
	}
}

type Song struct {
	URL           string
	Title         string
	Duration      string
	Thumbnail     string
	Uploader      string
	IsLive        bool
	RequestedBy   string
	RequestedByID string
}

var (
	searchClient *ytsearch.Client

	ytCircuitBreaker = &circuitBreaker{
		state: circuitClosed,
	}
	circuitOpenThreshold  = 5
	circuitCooldownPeriod = 60 * time.Second
)

func Initialize() error {

	searchClient = ytsearch.NewClient(nil)

	return nil
}

func retryWithBackoff(ctx context.Context, operation func() error, operationName string) error {
	const maxRetries = 3
	const baseDelay = 1000 * time.Millisecond
	const maxDelay = 10 * time.Second

	var lastErr error
	for attempt := 0; attempt < maxRetries; attempt++ {
		err := operation()
		if err == nil {
			if attempt > 0 {
				logger.Debugf("%s succeeded after %d attempts", operationName, attempt+1)
			}
			return nil
		}

		lastErr = err

		errorMsg := strings.ToLower(err.Error())
		isRetryable := strings.Contains(errorMsg, "network") == true ||
			strings.Contains(errorMsg, "timeout") == true ||
			strings.Contains(errorMsg, "connection") == true ||
			strings.Contains(errorMsg, "temporary failure") == true

		if isRetryable == false {

			return err
		}

		if attempt < maxRetries-1 {

			delay := retryDelay(attempt, baseDelay, maxDelay)

			logger.Warnf("%s failed (attempt %d/%d): %v, retrying in %v",
				operationName, attempt+1, maxRetries, err, delay)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
	}

	logger.Errorf("%s failed after %d attempts: %v", operationName, maxRetries, lastErr)
	return fmt.Errorf("failed after %d retries: %w", maxRetries, lastErr)
}

func GetVideoInfo(guildID, url, requesterName, requesterID string) (*Song, error) {
	logger.Debugf("Fetching video info for: %s", url)

	if extractVideoID(url) == "" {
		return nil, ErrUnsupportedYouTubeURL
	}

	client := getInnertubeClient()
	song, innertubeErr := client.GetVideoInfo(guildID, url, requesterName, requesterID)

	if innertubeErr == nil {

		return song, nil
	}

	var videoErr *VideoError
	if errors.As(innertubeErr, &videoErr) == true && videoErr.Restriction.IsDefinitive() == true {
		return nil, videoErr
	}

	logger.Warnf("Innertube failed, falling back to yt-dlp: %v", innertubeErr)

	if videoErr == nil || videoErr.Restriction != RestrictionBotCheck {
		availability, err := CheckVideoAvailability(guildID, url)
		if err != nil {
			logger.Debugf("Failed to check video availability (continuing anyway): %v", err)
		} else if availability.Available == false {

			errMsg := fmt.Errorf("video is not available: %s", availability.Error)
			return nil, parseYtDlpError(guildID, errMsg)
		}
	}

	info, err := fetchInfoWithYtDlp(guildID, url)
	if err != nil {
		return nil, err
	}

	song = songFromInfo(url, info, requesterName, requesterID)

	logger.Debugf("Retrieved video: %s (%s)", song.Title, song.Duration)
	return song, nil
}

func fetchInfoWithYtDlp(guildID, url string) (*ytdlp.ExtractedInfo, error) {
	ctx, finish := createYtDlpContext(30 * time.Second)
	defer finish()

	var result *ytdlp.Result

	retryErr := retryWithBackoff(ctx, func() error {

		cmd := videoInfoCommand()

		var err error
		result, err = runYtDlp(ctx, cmd, url)
		if err != nil {
			return fmt.Errorf("failed to get video info: %w", err)
		}
		return nil
	}, "GetVideoInfo")

	if retryErr != nil {

		return nil, parseYtDlpError(guildID, retryErr)
	}

	infos, err := result.GetExtractedInfo()
	if err != nil {
		return nil, fmt.Errorf("failed to parse video info: %w", err)
	}

	if len(infos) == 0 {
		return nil, fmt.Errorf("no video info returned")
	}

	return infos[0], nil
}

func songFromInfo(url string, info *ytdlp.ExtractedInfo, requesterName, requesterID string) *Song {
	duration, isLive := durationLabel(info)
	thumbnail := lastThumbnail(info)

	uploader := "Unknown"
	if info.Uploader != nil && *info.Uploader != "" {
		uploader = *info.Uploader
	} else if info.Channel != nil && *info.Channel != "" {
		uploader = *info.Channel
	}

	title := "Unknown"
	if info.Title != nil {
		title = *info.Title
	}

	return &Song{
		URL:           url,
		Title:         title,
		Duration:      duration,
		Thumbnail:     thumbnail,
		Uploader:      uploader,
		IsLive:        isLive,
		RequestedBy:   requesterName,
		RequestedByID: requesterID,
	}
}

func GetAudioFormat(bitrate int) string {
	if bitrate <= 0 {

		logger.Debugf("Voice channel bitrate unknown, using bestaudio")
		return "bestaudio/best"
	}

	bitrateKbps := bitrate / 1000
	logger.Debugf("Voice channel bitrate: %d kbps", bitrateKbps)

	if bitrate <= 32000 {

		logger.Debugf("Using low quality audio (≤32k)")
		return "bestaudio[abr<=32]/bestaudio[abr<=48]/bestaudio[abr<=64]/bestaudio/best"
	} else if bitrate <= 64000 {

		logger.Debugf("Using medium quality audio (≤64k)")
		return "bestaudio[abr<=64]/bestaudio[abr<=96]/bestaudio/best"
	} else if bitrate <= 96000 {

		logger.Debugf("Using high quality audio (≤96k)")
		return "bestaudio[abr<=96]/bestaudio[abr<=128]/bestaudio/best"
	} else if bitrate <= 128000 {

		logger.Debugf("Using very high quality audio (≤128k)")
		return "bestaudio[abr<=128]/bestaudio[abr<=160]/bestaudio/best"
	} else {

		logger.Debugf("Using maximum quality audio")
		return "bestaudio/best"
	}
}

func fetchStreamURLWithYtDlp(url string, bitrate int) (string, error) {

	if err := ytCircuitBreaker.canAttempt(); err != nil {
		logger.Warnf("Circuit breaker open: %v", err)
		return "", err
	}

	audioFormat := GetAudioFormat(bitrate)
	logger.Debugf("Getting stream URL for: %s (Format: %s)", url, audioFormat)

	ctx, cancel := context.WithTimeout(context.Background(), streamURLTimeout)
	defer cancel()

	var streamURL, availableAt string

	retryErr := retryWithBackoff(ctx, func() error {

		cmd := ytdlpCommand().
			Print(streamURLTemplate).
			NoPlaylist()
		cmd = applyJsRuntime(cmd).
			Format(audioFormat)

		logger.Debugf("Running yt-dlp command for: %s", url)
		result, err := runYtDlp(ctx, cmd, url)
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			logger.Errorf("yt-dlp failed: %v", err)
			ytCircuitBreaker.recordFailure(err)
			saveVersionResult(url, err)
			return fmt.Errorf("failed to get stream URL: %w", err)
		}
		logger.Debugf("yt-dlp completed successfully")

		streamURL, availableAt, _ = strings.Cut(result.Stdout, " ")
		if streamURL == "" {
			logger.Errorf("Empty stream URL returned")
			return fmt.Errorf("empty stream URL returned")
		}

		logger.Debugf("Got stream URL (length: %d)", len(streamURL))
		return nil
	}, "GetStreamURL")

	if retryErr != nil {
		return "", retryErr
	}

	ytCircuitBreaker.recordSuccess()
	saveVersionResult(url, nil)

	if err := awaitStreamURL(ctx, availableAt); err != nil {
		return "", err
	}
	return streamURL, nil
}

func awaitStreamURL(ctx context.Context, availableAt string) error {
	seconds, _ := strconv.ParseInt(availableAt, 10, 64)
	wait := time.Until(time.Unix(seconds, 0))
	if wait <= 0 {
		return nil
	}

	logger.Debugf("Waiting %s until the stream URL opens", wait.Round(time.Millisecond))
	select {
	case <-time.After(wait):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func retryDelay(attempt int, base, limit time.Duration) time.Duration {
	delay := time.Duration(1<<uint(attempt)) * base
	if delay > limit {
		delay = limit
	}
	return delay
}

func ParseDuration(duration string) int {
	if duration == "" || duration == "Unknown" || duration == LiveDuration {
		return 0
	}

	var hours, minutes, seconds int
	if _, err := fmt.Sscanf(duration, "%d:%d:%d", &hours, &minutes, &seconds); err == nil {
		return hours*3600 + minutes*60 + seconds
	}
	if _, err := fmt.Sscanf(duration, "%d:%d", &minutes, &seconds); err == nil {
		return minutes*60 + seconds
	}

	return 0
}

func getStringValue(ptr *string) string {
	if ptr != nil {
		return *ptr
	}
	return ""
}

func UpdateYtDlp() error {

	return nil
}
