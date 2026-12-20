package youtube

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"noraegaori/internal/recovery"
)

const (
	streamURLSafetyMargin = 30 * time.Minute
	streamURLCacheTTL     = time.Hour
)

type streamURLCacheEntry struct {
	streamURL  string
	validUntil time.Time
}

type pendingStreamURL struct {
	done      chan struct{}
	streamURL string
	err       error
}

var (
	streamURLCacheEntries = make(map[string]streamURLCacheEntry)
	pendingStreamURLs     = make(map[string]*pendingStreamURL)
	streamURLCacheMutex   sync.Mutex

	streamURLTimeout  = 30 * time.Second
	runYtDlpStreamURL = fetchStreamURLWithYtDlp
)

func GetStreamURLContext(ctx context.Context, url string, sponsorBlock bool, bitrate int) (string, error) {
	key := streamURLCacheKey(url, sponsorBlock, bitrate)
	fetch := func() (string, error) {
		return runYtDlpStreamURL(url, sponsorBlock, bitrate)
	}

	var release func()
	var pending *pendingStreamURL
	for pending == nil {
		streamURLCacheMutex.Lock()
		if entry, exists := streamURLCacheEntries[key]; exists == true && time.Now().Before(entry.validUntil) == true {
			streamURLCacheMutex.Unlock()
			if release != nil {
				release()
			}
			return entry.streamURL, nil
		}
		pending = pendingStreamURLs[key]
		if pending == nil && (release != nil || hasPlaybackPriority(ctx) == true) {
			pending = &pendingStreamURL{done: make(chan struct{})}
			pendingStreamURLs[key] = pending
			go fetchPendingStreamURL(key, pending, release, fetch)
			release = nil
		}
		streamURLCacheMutex.Unlock()

		if pending == nil {
			var err error
			release, err = acquireYtDlpSlot(ctx)
			if err != nil {
				return "", err
			}
		}
	}
	if release != nil {
		release()
	}

	select {
	case <-pending.done:
		return pending.streamURL, pending.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func fetchPendingStreamURL(key string, pending *pendingStreamURL, release func(), fetch func() (string, error)) {
	defer close(pending.done)

	pending.err = recovery.Run("stream URL fetch", func() error {
		if release == nil {
			var err error
			release, err = acquireYtDlpSlot(WithPlaybackPriority(context.Background()))
			if err != nil {
				return err
			}
		}
		defer release()

		var err error
		pending.streamURL, err = fetch()
		return err
	})

	streamURLCacheMutex.Lock()
	defer streamURLCacheMutex.Unlock()

	delete(pendingStreamURLs, key)
	if pending.err != nil {
		return
	}
	now := time.Now()
	for cachedKey, entry := range streamURLCacheEntries {
		if now.Before(entry.validUntil) == false {
			delete(streamURLCacheEntries, cachedKey)
		}
	}
	streamURLCacheEntries[key] = streamURLCacheEntry{streamURL: pending.streamURL, validUntil: streamURLValidUntil(pending.streamURL, now)}
}

func InvalidateStreamURL(url string, sponsorBlock bool, bitrate int) {
	streamURLCacheMutex.Lock()
	defer streamURLCacheMutex.Unlock()
	delete(streamURLCacheEntries, streamURLCacheKey(url, sponsorBlock, bitrate))
}

func streamURLCacheKey(url string, sponsorBlock bool, bitrate int) string {
	video := extractVideoID(url)
	if video == "" {
		video = url
	}
	return fmt.Sprintf("%s|%s|%t", video, GetAudioFormat(bitrate), sponsorBlock)
}

func streamURLValidUntil(streamURL string, now time.Time) time.Time {
	parsed, err := url.Parse(strings.TrimSpace(streamURL))
	if err != nil {
		return now.Add(streamURLCacheTTL)
	}
	expire, err := strconv.ParseInt(parsed.Query().Get("expire"), 10, 64)
	if err != nil {
		return now.Add(streamURLCacheTTL)
	}
	return time.Unix(expire, 0).Add(-streamURLSafetyMargin)
}
