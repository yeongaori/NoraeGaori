package youtube

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"noraegaori/internal/logger"
	"noraegaori/internal/messages"

	"github.com/lrstanley/go-ytdlp"
)

type AvailabilityResult struct {
	Available bool
	Error     string
	IsLive    bool
}

var checkAvailabilityViaInnertube = func(guildID, url string) (*AvailabilityResult, error) {
	return getInnertubeClient().CheckVideoAvailability(guildID, url)
}

var runYtDlpAvailability = func(ctx context.Context, url string) (*ytdlp.Result, error) {
	cmd := applyJsRuntime(ytdlpCommand().
		DumpJSON().
		FlatPlaylist()).
		SkipDownload()

	return runYtDlp(ctx, cmd, url)
}

func handleYtDlpError(url, cacheKey string, startTime time.Time, err error) (*AvailabilityResult, error) {
	ytCircuitBreaker.recordFailure(err)
	saveVersionResult(url, err)
	checkTime := time.Since(startTime)
	logger.Debugf("yt-dlp error after %v: %v", checkTime, err)

	if isBlockedVideoError(err) == true {
		logger.Debugf("Video blocked by error: %v (%v)", err, checkTime)
		unavailResult := &AvailabilityResult{
			Available: false,
			Error:     err.Error(),
		}

		saveAvailability(cacheKey, unavailResult)
		return unavailResult, nil
	}

	return nil, fmt.Errorf("failed to check availability: %w", err)
}

func isBlockedVideoError(err error) bool {
	errorMsg := strings.ToLower(err.Error())
	return strings.Contains(errorMsg, "video unavailable") == true ||
		strings.Contains(errorMsg, "private video") == true ||
		strings.Contains(errorMsg, "deleted video") == true ||
		strings.Contains(errorMsg, "age-restricted") == true ||
		strings.Contains(errorMsg, "not available in your country") == true ||
		strings.Contains(errorMsg, "geo") == true
}

func collectReasons(guildID string, info *ytdlp.ExtractedInfo, unavailableReasons []string) []string {
	if info.Availability != nil {
		availability := strings.ToLower(string(*info.Availability))
		logger.Debugf("availability: %s", availability)

		if availability != "public" && availability != "unlisted" {
			unavailableReasons = append(unavailableReasons, messages.T(guildID).YouTube.ErrorRegionRestricted)
		}
	}

	if info.Title != nil {
		title := strings.ToLower(*info.Title)
		if strings.Contains(title, "[private video]") == true ||
			strings.Contains(title, "[deleted video]") == true ||
			strings.Contains(title, "private video") == true ||
			strings.Contains(title, "deleted video") == true {
			unavailableReasons = append(unavailableReasons, messages.T(guildID).YouTube.ErrorPrivateOrDeleted)
			logger.Debugf("title_indicates_unavailable: true")
		}
	}
	return unavailableReasons
}

func checkWithYtDlp(guildID, url, cacheKey string, startTime time.Time) (*AvailabilityResult, bool, error) {
	var availResult *AvailabilityResult

	ctx, finish := createYtDlpContext(30 * time.Second)
	defer finish()

	result, err := runYtDlpAvailability(ctx, url)
	if err != nil {
		blocked, wrapped := handleYtDlpError(url, cacheKey, startTime, err)
		return blocked, true, wrapped
	}

	infos, err := result.GetExtractedInfo()
	if err != nil {
		return nil, true, fmt.Errorf("failed to parse video info: %w", err)
	}

	if len(infos) == 0 {
		return &AvailabilityResult{
			Available: false,
			Error:     "no video info returned",
		}, true, nil
	}

	info := infos[0]
	checkTime := time.Since(startTime)
	logger.Debugf("yt-dlp info fetched in %v for: %s", checkTime, getStringValue(info.Title))

	unavailableReasons := []string{}

	if info.AgeLimit != nil && *info.AgeLimit > 0 {
		unavailableReasons = append(unavailableReasons, messages.T(guildID).YouTube.ErrorAgeVerification)
		logger.Debugf("age_limit: %g", *info.AgeLimit)
	}

	isLive := info.IsLive != nil && *info.IsLive == true || isLiveOrUpcoming(info) == true
	if isLive == true {
		logger.Debugf("\"%s\" is a LIVE stream", getStringValue(info.Title))
	}

	unavailableReasons = collectReasons(guildID, info, unavailableReasons)

	if len(unavailableReasons) > 0 {
		errorMsg := strings.Join(unavailableReasons, ", ")
		logger.Debugf("\"%s\" unavailable: %s (%v)", getStringValue(info.Title), errorMsg, checkTime)
		availResult = &AvailabilityResult{
			Available: false,
			Error:     errorMsg,
			IsLive:    isLive,
		}
	} else {
		logger.Debugf("\"%s\" is available (%v)", getStringValue(info.Title), checkTime)
		availResult = &AvailabilityResult{
			Available: true,
			IsLive:    isLive,
		}
	}

	return availResult, false, nil
}

func CheckVideoAvailability(guildID, url string) (*AvailabilityResult, error) {
	cacheKey := guildID + "|" + url

	if cached, ok := loadAvailability(cacheKey); ok == true {
		logger.Debugf("Cache hit for: %s", url)
		return cached, nil
	}

	if err := ytCircuitBreaker.canAttempt(); err != nil {
		logger.Warnf("Circuit breaker open: %v", err)
		return nil, err
	}

	startTime := time.Now()
	logger.Debugf("Starting check for: %s", url)

	availResult, innertubeErr := checkAvailabilityViaInnertube(guildID, url)

	if innertubeErr != nil {

		logger.Warnf("Innertube failed, falling back to yt-dlp: %v", innertubeErr)

		fallbackResult, done, fallbackErr := checkWithYtDlp(guildID, url, cacheKey, startTime)
		if done == true {
			return fallbackResult, fallbackErr
		}
		availResult = fallbackResult
	}

	saveAvailability(cacheKey, availResult)
	logger.Debugf("Cached result for: %s", url)

	ytCircuitBreaker.recordSuccess()
	saveVersionResult(url, nil)

	return availResult, nil
}

func IsLiveStreamActive(url string) (bool, error) {
	logger.Debugf("Checking if live stream is active: %s", url)

	client := getInnertubeClient()
	available, isLive, err := client.CheckAvailability(url)

	if err == nil {

		if available == false {
			logger.Debugf("Live stream is not available: %s", url)
			return false, nil
		}
		if isLive == true {
			logger.Debugf("Live stream is active: %s", url)
			return true, nil
		}
		logger.Debugf("Live stream is not active (not live): %s", url)
		return false, nil
	}

	logger.Warnf("Innertube failed, falling back to yt-dlp: %v", err)

	ctx, finish := createYtDlpContext(30 * time.Second)
	defer finish()

	cmd := videoInfoCommand()

	result, ytdlpErr := runYtDlp(ctx, cmd, url)
	if ytdlpErr != nil {
		return false, fmt.Errorf("failed to get video info: %w", ytdlpErr)
	}

	infos, parseErr := result.GetExtractedInfo()
	if parseErr != nil {
		return false, fmt.Errorf("failed to parse video info: %w", parseErr)
	}

	if len(infos) == 0 {
		return false, fmt.Errorf("no video info returned")
	}

	info := infos[0]

	if info.LiveStatus != nil && *info.LiveStatus == ytdlp.ExtractedLiveStatusIsLive {
		logger.Debugf("Live stream is active: %s", url)
		return true, nil
	}

	logger.Debugf("Live stream is not active: %s", url)
	return false, nil
}

func CheckIfLive(url string) (bool, error) {
	return IsLiveStreamActive(url)
}

func HasLiveStreamEnded(url string) (bool, error) {
	logger.Debugf("Checking if live stream has ended: %s", url)

	ctx, finish := createYtDlpContext(30 * time.Second)
	defer finish()

	var info *ytdlp.ExtractedInfo
	var infos []*ytdlp.ExtractedInfo

	retryErr := retryWithBackoff(ctx, func() error {

		cmd := ytdlpCommand().
			DumpJSON().
			FlatPlaylist()
		cmd = applyJsRuntime(cmd).
			NoPlaylist()

		result, err := runYtDlp(ctx, cmd, url)
		if err != nil {
			return fmt.Errorf("failed to get video info: %w", err)
		}

		infos, err = result.GetExtractedInfo()
		if err != nil {
			return fmt.Errorf("failed to parse video info: %w", err)
		}

		if len(infos) == 0 {
			return fmt.Errorf("no video info returned")
		}

		info = infos[0]
		return nil
	}, "HasLiveStreamEnded")

	if retryErr != nil {
		return false, retryErr
	}

	isStillLive := info.IsLive != nil && *info.IsLive == true ||
		(info.LiveStatus != nil && *info.LiveStatus == ytdlp.ExtractedLiveStatusIsLive)

	if isStillLive == false {
		logger.Debugf("Live stream has ended: %s", url)
		return true, nil
	}

	logger.Debugf("Live stream is still active: %s", url)
	return false, nil
}

func checkFallback(url string, startTime time.Time) (bool, bool, error) {
	ctx, finish := createYtDlpContext(10 * time.Second)
	defer finish()

	cmd := ytdlpCommand().
		DumpJSON().
		NoPlaylist()
	cmd = applyJsRuntime(cmd).
		SkipDownload()

	result, ytdlpErr := runYtDlp(ctx, cmd, url)
	if ytdlpErr != nil {
		ytCircuitBreaker.recordFailure(ytdlpErr)
		saveVersionResult(url, ytdlpErr)
		checkTime := time.Since(startTime)
		logger.Debugf("yt-dlp also failed after %v: %v", checkTime, ytdlpErr)
		return false, false, ytdlpErr
	}

	infos, parseErr := result.GetExtractedInfo()
	if parseErr != nil {
		return false, false, parseErr
	}

	if len(infos) == 0 {
		return false, false, fmt.Errorf("video not available")
	}

	info := infos[0]

	isLive := isLiveOrUpcoming(info)

	checkTime := time.Since(startTime)
	logger.Debugf("yt-dlp fallback succeeded in %v", checkTime)
	return true, isLive, nil
}

func CheckAvailability(url string) (available bool, isLive bool, err error) {

	if cached, ok := loadAvailability(url); ok == true {
		logger.Debugf("Cache hit for: %s", url)
		return cached.Available, cached.IsLive, nil
	}

	if err = ytCircuitBreaker.canAttempt(); err != nil {
		logger.Warnf("Circuit breaker open: %v", err)
		return false, false, err
	}

	startTime := time.Now()

	client := getInnertubeClient()
	available, isLive, err = client.CheckAvailability(url)

	if err != nil {
		var videoErr *VideoError
		if errors.As(err, &videoErr) == true && videoErr.Restriction.IsDefinitive() == true {
			return false, false, videoErr
		}

		logger.Warnf("Innertube failed, falling back to yt-dlp: %v", err)

		available, isLive, err = checkFallback(url, startTime)
		if err != nil {
			return false, false, err
		}
	}

	checkTime := time.Since(startTime)
	logger.Debugf("Check completed in %v for: %s (available: %v, isLive: %v)", checkTime, url, available, isLive)

	if available == true {
		saveAvailability(url, &AvailabilityResult{
			Available: true,
			IsLive:    isLive,
		})
	}

	ytCircuitBreaker.recordSuccess()
	saveVersionResult(url, nil)

	return available, isLive, nil
}
