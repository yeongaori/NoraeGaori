package youtube

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"noraegaori/internal/logger"
	"noraegaori/internal/messages"
	ytdlpUpdater "noraegaori/internal/ytdlp"
)

type VideoError struct {
	Message     string
	Reason      string
	Restriction Restriction
}

func (e *VideoError) Error() string {
	return e.Message
}

func parseYtDlpError(guildID string, err error) error {
	if err == nil {
		return nil
	}

	if message := findErrorMessage(guildID, err); message != "" {
		return &VideoError{
			Message: message,
			Reason:  err.Error(),
		}
	}

	return err
}

func findErrorMessage(guildID string, err error) string {
	errorLower := strings.ToLower(err.Error())

	yt := &messages.T(guildID).YouTube
	errorMappings := []struct {
		patterns []string
		message  string
	}{
		{
			patterns: []string{"not a bot"},
			message:  yt.ErrorBotCheck,
		},
		{
			patterns: []string{"sign in to confirm your age", "age-restricted", "age restricted"},
			message:  yt.ErrorAgeRestricted,
		},
		{
			patterns: []string{"not available in your country", "video is not available", "this video is not available"},
			message:  yt.ErrorGeoRestricted,
		},
		{
			patterns: []string{"private video", "[private video]"},
			message:  yt.ErrorPrivateVideo,
		},
		{
			patterns: []string{"deleted video", "[deleted video]"},
			message:  yt.ErrorDeletedVideo,
		},
		{
			patterns: []string{"video unavailable"},
			message:  yt.ErrorUnavailable,
		},
		{
			patterns: []string{"members-only", "members only", "join this channel"},
			message:  yt.ErrorMembersOnly,
		},
		{
			patterns: []string{"premium"},
			message:  yt.ErrorPremiumOnly,
		},
		{
			patterns: []string{"copyright"},
			message:  yt.ErrorCopyright,
		},
	}

	for i := range errorMappings {
		mapping := &errorMappings[i]
		for _, pattern := range mapping.patterns {
			if strings.Contains(errorLower, pattern) == true {
				return mapping.message
			}
		}
	}

	return ""
}

type circuitState int

const (
	circuitClosed circuitState = iota
	circuitOpen
	circuitHalfOpen
)

type circuitBreaker struct {
	state            circuitState
	failureCount     int
	lastFailureTime  time.Time
	consecutiveFails int
	mu               sync.RWMutex
}

var ErrRateLimited = errors.New("YouTube rate limit exceeded")

func IsRateLimitError(err error) bool {
	return err != nil && (errors.Is(err, ErrRateLimited) == true || ytdlpUpdater.IsRateLimitError(err.Error()) == true)
}

func RateLimitCooldown() time.Duration {
	return ytCircuitBreaker.remainingCooldown()
}

func (cb *circuitBreaker) remainingCooldown() time.Duration {
	cb.mu.RLock()
	defer cb.mu.RUnlock()

	if cb.state != circuitOpen {
		return 0
	}
	return max(circuitCooldownPeriod-time.Since(cb.lastFailureTime), 0)
}

func (cb *circuitBreaker) recordSuccess() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if cb.state == circuitHalfOpen {
		logger.Info("Test request succeeded, closing circuit")
		cb.state = circuitClosed
	}
	cb.consecutiveFails = 0
}

func (cb *circuitBreaker) recordFailure(err error) {
	if IsRateLimitError(err) == false {
		return
	}

	cb.mu.Lock()
	defer cb.mu.Unlock()

	cb.consecutiveFails++
	cb.failureCount++
	cb.lastFailureTime = time.Now()

	if cb.state == circuitHalfOpen {
		logger.Warn("Test request was rate limited, reopening circuit")
		cb.state = circuitOpen
		return
	}
	if cb.consecutiveFails >= circuitOpenThreshold && cb.state == circuitClosed {
		logger.Warnf("Opening circuit after %d consecutive rate limit errors", cb.consecutiveFails)
		cb.state = circuitOpen
	}
}

func (cb *circuitBreaker) canAttempt() error {
	cb.mu.RLock()
	state := cb.state
	lastFailure := cb.lastFailureTime
	cb.mu.RUnlock()

	switch state {
	case circuitClosed:
		return nil
	case circuitOpen:

		if time.Since(lastFailure) > circuitCooldownPeriod {
			cb.mu.Lock()
			cb.state = circuitHalfOpen
			cb.mu.Unlock()
			logger.Debug("Cooldown complete, entering half-open state (testing)")
			return nil
		}
		return fmt.Errorf("%w, please wait %v before trying again",
			ErrRateLimited, circuitCooldownPeriod-time.Since(lastFailure))
	case circuitHalfOpen:
		return nil
	}
	return nil
}
