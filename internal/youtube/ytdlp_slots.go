package youtube

import (
	"context"
	"time"
)

const (
	sharedYtDlpSlotCount   = 2
	playbackYtDlpSlotCount = 1
)

type playbackPriorityKey struct{}

var (
	sharedYtDlpSlots   = make(chan struct{}, sharedYtDlpSlotCount)
	playbackYtDlpSlots = make(chan struct{}, playbackYtDlpSlotCount)
)

func WithPlaybackPriority(ctx context.Context) context.Context {
	return context.WithValue(ctx, playbackPriorityKey{}, true)
}

func hasPlaybackPriority(ctx context.Context) bool {
	hasPriority, _ := ctx.Value(playbackPriorityKey{}).(bool)
	return hasPriority
}

func acquireYtDlpSlot(ctx context.Context) (func(), error) {
	var prioritySlots chan struct{}
	if hasPlaybackPriority(ctx) == true {
		prioritySlots = playbackYtDlpSlots
	}

	select {
	case sharedYtDlpSlots <- struct{}{}:
		return func() { <-sharedYtDlpSlots }, nil
	case prioritySlots <- struct{}{}:
		return func() { <-playbackYtDlpSlots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func createYtDlpContext(timeout time.Duration) (context.Context, func()) {
	sharedYtDlpSlots <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)

	return ctx, func() {
		cancel()
		<-sharedYtDlpSlots
	}
}
