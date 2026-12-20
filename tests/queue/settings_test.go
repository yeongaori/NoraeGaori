package queue_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"noraegaori/internal/queue"
	"noraegaori/tests/testutil/queuetest"
)

func TestBoolSettingsRoundTrip(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"

	cases := []struct {
		name  string
		set   func(string, bool) error
		get   func(string) (bool, error)
		field func(*queue.Queue) bool
	}{
		{"SponsorBlock", queue.SetSponsorBlock, queue.GetSponsorBlock, func(q *queue.Queue) bool { return q.Settings().SponsorBlock }},
		{"ShowStartedTrack", queue.SetShowStartedTrack, queue.GetShowStartedTrack, func(q *queue.Queue) bool { return q.Settings().ShowStartedTrack }},
		{"Normalization", queue.SetNormalization, queue.GetNormalization, func(q *queue.Queue) bool { return q.Settings().Normalization }},
		{"FadeIn", queue.SetFadeIn, queue.GetFadeIn, func(q *queue.Queue) bool { return q.Settings().FadeIn }},
		{"FadeOut", queue.SetFadeOut, queue.GetFadeOut, func(q *queue.Queue) bool { return q.Settings().FadeOut }},
		{"AutoMix", queue.SetAutoMix, queue.GetAutoMix, func(q *queue.Queue) bool { return q.Settings().AutoMix }},
		{"FadeOnStop", queue.SetFadeOnStop, queue.GetFadeOnStop, func(q *queue.Queue) bool { return q.Settings().FadeOnStop }},
		{"Crossfade", queue.SetCrossfade, queue.GetCrossfade, func(q *queue.Queue) bool { return q.Settings().Crossfade }},
		{"TrimSilence", queue.SetTrimSilence, queue.GetTrimSilence, func(q *queue.Queue) bool { return q.Settings().TrimSilence }},
	}

	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			for _, want := range []bool{true, false} {
				if err := tc.set(guildID, want); err != nil {
					t.Fatalf("set %v: %v", want, err)
				}
				got, err := tc.get(guildID)
				if err != nil {
					t.Fatalf("get: %v", err)
				}
				if got != want {
					t.Errorf("getter: want %v, got %v", want, got)
				}
				q, err := queue.GetQueue(guildID, true)
				if err != nil || q == nil {
					t.Fatalf("GetQueue: %v", err)
				}
				if tc.field(q) != want {
					t.Errorf("queue field: want %v, got %v", want, tc.field(q))
				}
			}
		})
	}
}

var voicePolicySettings = []struct {
	name string
	set  func(string, bool) error
	get  func(string) (bool, error)
}{
	{"AutoLeave", queue.SetAutoLeave, queue.GetAutoLeave},
	{"AutoPause", queue.SetAutoPause, queue.GetAutoPause},
	{"AutoResume", queue.SetAutoResume, queue.GetAutoResume},
}

func wantVoicePolicy(t *testing.T, guildID, off string) {
	t.Helper()

	for i := range voicePolicySettings {
		setting := &voicePolicySettings[i]
		got, err := setting.get(guildID)
		if err != nil {
			t.Fatalf("get %s: %v", setting.name, err)
		}
		if want := setting.name != off; got != want {
			t.Errorf("%s = %v with %q off, want %v", setting.name, got, off, want)
		}
	}
}

func TestVoicePolicyDefaultsOn(t *testing.T) {
	setupTestDB(t)

	wantVoicePolicy(t, "no-settings-row", "")

	if err := queue.SetSponsorBlock("guild1", true); err != nil {
		t.Fatalf("failed to create the settings row: %v", err)
	}
	wantVoicePolicy(t, "guild1", "")
}

func TestVoicePolicyRoundTrip(t *testing.T) {
	setupTestDB(t)

	for i := range voicePolicySettings {
		setting := &voicePolicySettings[i]
		t.Run(setting.name, func(t *testing.T) {
			if err := setting.set("guild1", false); err != nil {
				t.Fatalf("set off: %v", err)
			}
			wantVoicePolicy(t, "guild1", setting.name)

			if err := setting.set("guild1", true); err != nil {
				t.Fatalf("set on: %v", err)
			}
			wantVoicePolicy(t, "guild1", "")
		})
	}
}

func TestFloatSettingsRoundTrip(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"

	cases := []struct {
		name  string
		set   func(string, float64) error
		get   func(string) (float64, error)
		field func(*queue.Queue) float64
		value float64
	}{
		{"Volume", queue.SetVolume, queue.GetVolume, func(q *queue.Queue) float64 { return q.Settings().Volume }, 75},
		{"FadeInDuration", queue.SetFadeInDuration, queue.GetFadeInDuration, func(q *queue.Queue) float64 { return q.Settings().FadeInDuration }, 2.5},
		{"FadeOutDuration", queue.SetFadeOutDuration, queue.GetFadeOutDuration, func(q *queue.Queue) float64 { return q.Settings().FadeOutDuration }, 3.5},
		{"CrossfadeDuration", queue.SetCrossfadeDuration, queue.GetCrossfadeDuration, func(q *queue.Queue) float64 { return q.Settings().CrossfadeDuration }, 4.0},
	}

	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.set(guildID, tc.value); err != nil {
				t.Fatalf("set: %v", err)
			}
			got, err := tc.get(guildID)
			if err != nil {
				t.Fatalf("get: %v", err)
			}
			if got != tc.value {
				t.Errorf("getter: want %g, got %g", tc.value, got)
			}
			q, err := queue.GetQueue(guildID, true)
			if err != nil || q == nil {
				t.Fatalf("GetQueue: %v", err)
			}
			if tc.field(q) != tc.value {
				t.Errorf("queue field: want %g, got %g", tc.value, tc.field(q))
			}
		})
	}
}

func TestVolumeValidation(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"
	for _, v := range []float64{-1, 1001} {
		if err := queue.SetVolume(guildID, v); err == nil {
			t.Errorf("SetVolume(%g) should error", v)
		}
	}
	for _, v := range []float64{0, 100, 1000} {
		if err := queue.SetVolume(guildID, v); err != nil {
			t.Errorf("SetVolume(%g) should succeed: %v", v, err)
		}
	}
}

func TestRepeatModeValidation(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"
	for _, m := range []int{-1, 3, 100} {
		if err := queue.SetRepeatMode(guildID, m); err == nil {
			t.Errorf("SetRepeatMode(%d) should error", m)
		}
	}
	for _, m := range []int{queue.RepeatOff, queue.RepeatAll, queue.RepeatSingle} {
		if err := queue.SetRepeatMode(guildID, m); err != nil {
			t.Errorf("SetRepeatMode(%d) should succeed: %v", m, err)
		}
		got, err := queue.GetRepeatMode(guildID)
		if err != nil || got != m {
			t.Errorf("GetRepeatMode: want %d got %d (err %v)", m, got, err)
		}
	}
}

func TestAutoMixBeatsRoundTrip(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"
	if err := queue.SetAutoMixBeats(guildID, 8); err != nil {
		t.Fatalf("set: %v", err)
	}
	got, err := queue.GetAutoMixBeats(guildID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got != 8 {
		t.Errorf("want 8, got %d", got)
	}
}

func TestStateFlagsRoundTrip(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"

	if err := queue.SetPaused(guildID, true); err != nil {
		t.Fatalf("SetPaused: %v", err)
	}
	if err := queue.SetPlaying(guildID, true); err != nil {
		t.Fatalf("SetPlaying: %v", err)
	}
	if err := queue.SetLoading(guildID, true); err != nil {
		t.Fatalf("SetLoading: %v", err)
	}

	q, err := queue.GetQueue(guildID, true)
	if err != nil || q == nil {
		t.Fatalf("GetQueue: %v", err)
	}
	if q.IsPaused() == false || q.IsPlaying() == false || q.IsLoading() == false {
		t.Errorf("state flags: paused=%v playing=%v loading=%v, want all true", q.IsPaused(), q.IsPlaying(), q.IsLoading())
	}
}

func TestAddSongsBatch(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"

	if _, err := queue.AddSongsBatch(guildID, nil, -1); err != nil {
		t.Errorf("empty batch should be nil, got %v", err)
	}

	songs := make([]*queue.Song, 3)
	for i := range songs {
		songs[i] = queue.CreateSong(&queue.SongFields{
			URL:            fmt.Sprintf("https://youtube.com/watch?v=batch%d", i),
			Title:          fmt.Sprintf("Batch %d", i),
			Duration:       "3:00",
			RequestedByID:  "user1",
			RequestedByTag: "User#1234",
		})
	}
	if _, err := queue.AddSongsBatch(guildID, songs, -1); err != nil {
		t.Fatalf("AddSongsBatch: %v", err)
	}

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("GetQueue: %v", err)
	}
	if q.SongCount() != 3 {
		t.Errorf("want 3 songs, got %d", q.SongCount())
	}
}

func TestAddSongsBatchShift(t *testing.T) {
	guildID := "guild1"
	queuetest.Seed(t, guildID, queuetest.SongsBy("user1", 2)...)

	batch := []*queue.Song{queuetest.Song("Batch 1", "user1"), queuetest.Song("Batch 2", "user1")}
	if _, err := queue.AddSongsBatch(guildID, batch, 1); err != nil {
		t.Fatalf("AddSongsBatch returned %v, want nil", err)
	}

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("failed to read the queue: %v", err)
	}
	got := make([]string, 0, q.SongCount())
	for _, song := range q.Songs() {
		got = append(got, song.Title())
	}
	if want := []string{"Song 1", "Batch 1", "Batch 2", "Song 2"}; slices.Equal(got, want) == false {
		t.Errorf("queue = %v, want %v", got, want)
	}
}

func TestAddSongsBatchNoQueue(t *testing.T) {
	setupTestDB(t)

	if err := queue.DeleteQueue("guild1"); err != nil {
		t.Fatalf("DeleteQueue: %v", err)
	}
	songs := []*queue.Song{queue.CreateSong(&queue.SongFields{URL: "https://youtube.com/watch?v=x", Title: "X", Duration: "1:00"})}
	if _, err := queue.AddSongsBatch("guild1", songs, -1); err == nil {
		t.Error("AddSongsBatch on missing queue should error")
	}
}

func TestAddSongsBatchSkipsDuplicates(t *testing.T) {
	guildID := "guild1"
	queuetest.Seed(t, guildID, queuetest.SongsBy("user1", 2)...)

	batch := []*queue.Song{
		queuetest.Song("Song 2", "user1"),
		queuetest.Song("Batch 1", "user1"),
		queuetest.Song("Batch 1", "user1"),
		queuetest.Song("Batch 2", "user1"),
	}
	added, err := queue.AddSongsBatch(guildID, batch, -1)
	if err != nil {
		t.Fatalf("AddSongsBatch returned %v, want nil", err)
	}

	if added != 2 {
		t.Errorf("added: got %d, want %d", added, 2)
	}
	if got, want := queueTitles(t, guildID), []string{"Song 1", "Song 2", "Batch 1", "Batch 2"}; slices.Equal(got, want) == false {
		t.Errorf("queue = %v, want %v", got, want)
	}
}

func TestAddSongsBatchLargePlaylist(t *testing.T) {
	guildID := "guild1"
	queuetest.Seed(t, guildID)

	added, err := queue.AddSongsBatch(guildID, queuetest.SongsBy("user1", 70), -1)
	if err != nil {
		t.Fatalf("AddSongsBatch returned %v, want nil", err)
	}
	if added != 70 {
		t.Errorf("added: got %d, want %d", added, 70)
	}

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("failed to read the queue: %v", err)
	}
	for position, song := range q.Songs() {
		if song.Position() != position {
			t.Errorf("position corruption at %d: %d", position, song.Position())
		}
	}
}

func TestAddSongDuplicateKeepsPositions(t *testing.T) {
	guildID := "guild1"
	queuetest.Seed(t, guildID, queuetest.SongsBy("user1", 3)...)

	if err := queue.AddSong(guildID, queuetest.Song("Song 3", "user1"), 0); errors.Is(err, queue.ErrSongInQueue) == false {
		t.Fatalf("AddSong returned %v, want %v", err, queue.ErrSongInQueue)
	}

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("failed to read the queue: %v", err)
	}
	for position, song := range q.Songs() {
		if song.Position() != position {
			t.Errorf("position corruption at %d: %d", position, song.Position())
		}
	}
}

func TestReorderNoQueue(t *testing.T) {
	setupTestDB(t)

	if err := queue.DeleteQueue("guild1"); err != nil {
		t.Fatalf("DeleteQueue: %v", err)
	}
	if err := queue.SwapSongsByIDs("guild1", 1, 2); err == nil {
		t.Error("SwapSongsByIDs on missing queue should error")
	}
	if err := queue.MoveSong("guild1", 0, 1); err == nil {
		t.Error("MoveSong on missing queue should error")
	}
}

func TestRemoveSongsByIDs(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"
	seedSongs(t, guildID, 5)

	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("GetQueue: %v", err)
	}
	remove := []int{q.SongAt(1).ID(), q.SongAt(3).ID()}
	if err = queue.RemoveSongsByIDs(guildID, remove); err != nil {
		t.Fatalf("RemoveSongsByIDs: %v", err)
	}

	q, err = queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("GetQueue: %v", err)
	}
	if q.SongCount() != 3 {
		t.Errorf("want 3 remaining, got %d", q.SongCount())
	}
	for i, s := range q.Songs() {
		if s.Position() != i {
			t.Errorf("position corruption at %d: %d", i, s.Position())
		}
	}
}

func TestSkipToSong(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"
	seedSongs(t, guildID, 5)
	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("GetQueue: %v", err)
	}

	if err := queue.SkipToSong(guildID, 0); errors.Is(err, queue.ErrSongNotInQueue) == false {
		t.Errorf("SkipToSong returned %v, want %v", err, queue.ErrSongNotInQueue)
	}
	if err := queue.SkipToSong(guildID, q.SongAt(0).ID()); errors.Is(err, queue.ErrSongIsCurrent) == false {
		t.Errorf("SkipToSong returned %v, want %v", err, queue.ErrSongIsCurrent)
	}
	unchanged, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("GetQueue: %v", err)
	}
	if unchanged.SongCount() != 5 {
		t.Errorf("got %d songs for %s, want %d", unchanged.SongCount(), guildID, 5)
	}

	if err := queue.SkipToSong(guildID, q.SongAt(2).ID()); err != nil {
		t.Fatalf("SkipToSong returned %v, want %v", err, nil)
	}

	q, err = queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("GetQueue: %v", err)
	}
	if q.SongCount() != 3 {
		t.Errorf("want 3 after skipping 2, got %d", q.SongCount())
	}
	for i, s := range q.Songs() {
		if s.Position() != i {
			t.Errorf("position corruption at %d: %d", i, s.Position())
		}
	}
}

func TestSeekTimePersists(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"
	seedSongs(t, guildID, 1)
	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("GetQueue: %v", err)
	}
	songID := q.SongAt(0).ID()

	if err := queue.UpdateSongSeekTime(guildID, songID, 42000); err != nil {
		t.Fatalf("UpdateSongSeekTime: %v", err)
	}
	q, _ = queue.GetQueue(guildID, true)
	if q.SongAt(0).SeekTime() != 42000 {
		t.Errorf("want seek 42000, got %d", q.SongAt(0).SeekTime())
	}

	if _, err := queue.SaveSeekTime(guildID, songID, 99000); err != nil {
		t.Fatalf("SaveSeekTime: %v", err)
	}
	q, _ = queue.GetQueue(guildID, true)
	if q.SongAt(0).SeekTime() != 99000 {
		t.Errorf("want seek 99000, got %d", q.SongAt(0).SeekTime())
	}
}

func TestDeleteQueueRemovesEverything(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"
	seedSongs(t, guildID, 3)

	if err := queue.DeleteQueue(guildID); err != nil {
		t.Fatalf("DeleteQueue: %v", err)
	}
	q, err := queue.GetQueue(guildID, true)
	if err != nil {
		t.Fatalf("GetQueue: %v", err)
	}
	if q != nil {
		t.Errorf("queue should be nil after delete, got %+v", q)
	}
}

func TestAddDuplicateSong(t *testing.T) {
	setupTestDB(t)

	guildID := "guild1"
	song := queue.CreateSong(&queue.SongFields{
		URL:            "https://youtube.com/watch?v=dup",
		Title:          "Dup",
		Duration:       "3:00",
		RequestedByID:  "user1",
		RequestedByTag: "User#1234",
	})
	if err := queue.AddSong(guildID, song, -1); err != nil {
		t.Fatalf("first add: %v", err)
	}
	if err := queue.AddSong(guildID, song, -1); err == nil {
		t.Error("duplicate URL add should error")
	}
}
