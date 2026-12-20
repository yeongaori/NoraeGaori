//go:build testhooks

package testutil

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"noraegaori/internal/youtube"
)

func FillYtDlpSlots(t *testing.T) func() {
	t.Helper()

	started := make(chan struct{}, youtube.HookSharedYtDlpSlotCount)
	blocked := make(chan struct{})
	previous := *youtube.HookRunYtDlpStreamURL
	Swap(t, youtube.HookRunYtDlpStreamURL, func(url string, sponsorBlock bool, bitrate int) (string, error) {
		if strings.Contains(url, "fillSlots") == false {
			return previous(url, sponsorBlock, bitrate)
		}
		started <- struct{}{}
		<-blocked
		return "", context.Canceled
	})

	var fills sync.WaitGroup
	for i := range youtube.HookSharedYtDlpSlotCount {
		fills.Go(func() {
			_, _ = youtube.GetStreamURLContext(context.Background(), fmt.Sprintf("https://www.youtube.com/watch?v=fillSlots%02d", i), false, 128000)
		})
	}
	release := sync.OnceFunc(func() {
		close(blocked)
		fills.Wait()
	})
	t.Cleanup(release)

	for i := range youtube.HookSharedYtDlpSlotCount {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatalf("yt-dlp ran %d times, want %d", i, youtube.HookSharedYtDlpSlotCount)
		}
	}
	return release
}
