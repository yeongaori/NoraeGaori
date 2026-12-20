package ffmpeg_test

import (
	"slices"
	"testing"

	"noraegaori/internal/audio/ffmpeg"
)

func TestMonoTailKeepsRecent(t *testing.T) {
	cases := []struct {
		capacity int
		appends  int
	}{
		{capacity: 1, appends: 0},
		{capacity: 1, appends: 1},
		{capacity: 1, appends: 5},
		{capacity: 7, appends: 6},
		{capacity: 7, appends: 7},
		{capacity: 7, appends: 8},
		{capacity: 7, appends: 23},
		{capacity: 64, appends: 200},
	}

	for i := range cases {
		tc := &cases[i]
		tail := ffmpeg.HookNewMonoTail(tc.capacity)
		for i := 0; i < tc.appends; i++ {
			tail.HookAppend(int16(i))
		}

		kept := tc.appends
		if kept > tc.capacity {
			kept = tc.capacity
		}
		wantStart := int64(tc.appends - kept)

		samples, startSample := tail.HookSnapshot()

		if startSample != wantStart {
			t.Errorf("capacity %d after %d appends: startSample = %d, want %d",
				tc.capacity, tc.appends, startSample, wantStart)
		}
		if len(samples) != kept {
			t.Fatalf("capacity %d after %d appends: len = %d, want %d",
				tc.capacity, tc.appends, len(samples), kept)
		}
		for i, sample := range samples {
			if want := float32(wantStart+int64(i)) / 32768; sample != want {
				t.Fatalf("capacity %d after %d appends: sample[%d] = %v, want %v",
					tc.capacity, tc.appends, i, sample, want)
			}
		}
	}
}

func TestAppendTailMixesChannels(t *testing.T) {
	cases := []struct {
		pcm  []int16
		want []float32
	}{
		{pcm: []int16{16384, 0}, want: []float32{0.25}},
		{pcm: []int16{0, 16384}, want: []float32{0.25}},
		{pcm: []int16{24576, 24576}, want: []float32{0.75}},
		{pcm: []int16{-32768, -32768}, want: []float32{-1}},
		{pcm: []int16{8192, 8192, 1, 1, -8192, -8192, 1, 1}, want: []float32{0.25, -0.25}},
	}

	for i := range cases {
		tc := &cases[i]
		tail := ffmpeg.HookNewMonoTail(8)

		ffmpeg.HookAppendTail(tail, tc.pcm)

		if got, _ := tail.HookSnapshot(); slices.Equal(got, tc.want) == false {
			t.Errorf("tail samples of %v = %v, want %v", tc.pcm, got, tc.want)
		}
	}
}

func TestMonoTailSnapshotIsRepeatable(t *testing.T) {
	tail := ffmpeg.HookNewMonoTail(8)
	for i := 0; i < 21; i++ {
		tail.HookAppend(int16(i))
	}

	first, firstStart := tail.HookSnapshot()
	captured := append([]float32(nil), first...)

	second, secondStart := tail.HookSnapshot()

	if secondStart != firstStart {
		t.Errorf("startSample changed between snapshots: %d then %d", firstStart, secondStart)
	}
	if len(second) != len(captured) {
		t.Fatalf("length changed between snapshots: %d then %d", len(captured), len(second))
	}
	for i := range captured {
		if second[i] != captured[i] {
			t.Fatalf("sample[%d] changed between snapshots: %v then %v", i, captured[i], second[i])
		}
	}
}
