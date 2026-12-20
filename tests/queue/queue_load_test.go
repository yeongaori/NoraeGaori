package queue_test

import (
	"maps"
	"testing"

	"noraegaori/internal/config"
	"noraegaori/internal/database"
	"noraegaori/internal/queue"
)

type fieldCheck struct {
	field string
	got   any
	want  any
}

func wantFields(t *testing.T, checks []fieldCheck) {
	t.Helper()

	for i := range checks {
		check := &checks[i]
		if check.got != check.want {
			t.Errorf("%s = %v, want %v", check.field, check.got, check.want)
		}
	}
}

func TestLoadQueueFromDBDefaults(t *testing.T) {
	setupTestDB(t)

	q, err := queue.HookLoadQueueFromDB("guild1")
	if err != nil {
		t.Fatalf("loadQueueFromDB returned %v, want nil", err)
	}
	if q == nil {
		t.Fatal("loadQueueFromDB returned no queue")
	}

	if q.GuildID() != "guild1" {
		t.Errorf("GuildID = %q, want %q", q.GuildID(), "guild1")
	}
	if q.TextChannelID() != "text_channel_test" {
		t.Errorf("TextChannelID = %q, want %q", q.TextChannelID(), "text_channel_test")
	}
	if q.VoiceChannelID() != "voice_channel_test" {
		t.Errorf("VoiceChannelID = %q, want %q", q.VoiceChannelID(), "voice_channel_test")
	}

	if q.Settings().Volume != config.DefaultVolume() {
		t.Errorf("Volume = %g, want the configured default %g", q.Settings().Volume, config.DefaultVolume())
	}
	wantFields(t, []fieldCheck{
		{"AutoMixBeats", q.Settings().AutoMixBeats, 64},
		{"FadeInDuration", q.Settings().FadeInDuration, 3.0},
		{"FadeOutDuration", q.Settings().FadeOutDuration, 3.0},
		{"CrossfadeDuration", q.Settings().CrossfadeDuration, 8.0},
		{"RepeatMode", q.Settings().RepeatMode, 0},
	})

	if got := maps.Collect(q.AutoMixOverrides().All()); len(got) != 0 {
		t.Errorf("AutoMixOverrides = %v, want none so every style stays auto", got)
	}

	flags := map[string]bool{
		"SponsorBlock":  q.Settings().SponsorBlock,
		"Normalization": q.Settings().Normalization,
		"Paused":        q.IsPaused(),
		"Playing":       q.IsPlaying(),
		"Loading":       q.IsLoading(),
		"FadeIn":        q.Settings().FadeIn,
		"FadeOut":       q.Settings().FadeOut,
		"AutoMix":       q.Settings().AutoMix,
		"FadeOnStop":    q.Settings().FadeOnStop,
		"Crossfade":     q.Settings().Crossfade,
		"TrimSilence":   q.Settings().TrimSilence,
	}
	for name, value := range flags {
		if value == true {
			t.Errorf("%s = true, want false by default", name)
		}
	}

	if q.Settings().ShowStartedTrack == false {
		t.Error("ShowStartedTrack = false, want true by default")
	}
	if q.SongCount() != 0 {
		t.Errorf("Songs has %d entries, want 0", q.SongCount())
	}
}

func TestLoadQueueFromDBColumns(t *testing.T) {
	setupTestDB(t)

	_, err := database.DB.Exec(`INSERT INTO guild_settings (
		guild_id, volume, repeat, sponsorblock, show_started_track, normalization,
		fadein, fadeout, automix, fade_on_stop,
		fadein_duration, fadeout_duration, automix_beats,
		crossfade, crossfade_duration, trim_silence, automix_overrides
	) VALUES (?, 42, 2, 1, 0, 1, 1, 0, 1, 1, 1.5, 2.5, 32, 1, 9.5, 1, 'eq_out=hi_fast,fx_in=phaser')`, "guild1")
	if err != nil {
		t.Fatalf("failed to seed distinct settings: %v", err)
	}

	if _, err = database.DB.Exec(`UPDATE queues SET paused = 1, playing = 1, loading = 1 WHERE guild_id = ?`, "guild1"); err != nil {
		t.Fatalf("failed to seed queue state: %v", err)
	}

	queue.InvalidateCache("guild1")

	q, err := queue.HookLoadQueueFromDB("guild1")
	if err != nil {
		t.Fatalf("loadQueueFromDB returned %v, want nil", err)
	}

	wantFields(t, []fieldCheck{
		{"Volume", q.Settings().Volume, 42.0},
		{"RepeatMode", q.Settings().RepeatMode, 2},
		{"SponsorBlock", q.Settings().SponsorBlock, true},
		{"ShowStartedTrack", q.Settings().ShowStartedTrack, false},
		{"Normalization", q.Settings().Normalization, true},
		{"FadeIn", q.Settings().FadeIn, true},
		{"FadeOut", q.Settings().FadeOut, false},
		{"AutoMix", q.Settings().AutoMix, true},
		{"FadeOnStop", q.Settings().FadeOnStop, true},
		{"FadeInDuration", q.Settings().FadeInDuration, 1.5},
		{"FadeOutDuration", q.Settings().FadeOutDuration, 2.5},
		{"AutoMixBeats", q.Settings().AutoMixBeats, 32},
		{"Crossfade", q.Settings().Crossfade, true},
		{"CrossfadeDuration", q.Settings().CrossfadeDuration, 9.5},
		{"TrimSilence", q.Settings().TrimSilence, true},
	})
	if q.IsPaused() == false || q.IsPlaying() == false || q.IsLoading() == false {
		t.Errorf("Paused/Playing/Loading = %v/%v/%v, want all true", q.IsPaused(), q.IsPlaying(), q.IsLoading())
	}

	if got := maps.Collect(q.AutoMixOverrides().All()); len(got) != 2 || got["eq_out"] != "hi_fast" || got["fx_in"] != "phaser" {
		t.Errorf("AutoMixOverrides = %v, want eq_out=hi_fast and fx_in=phaser", got)
	}
}

func TestLoadQueueFromDBUnknown(t *testing.T) {
	setupTestDB(t)

	q, err := queue.HookLoadQueueFromDB("no-such-guild")
	if err != nil {
		t.Fatalf("loadQueueFromDB returned %v, want nil", err)
	}
	if q != nil {
		t.Errorf("got a queue for an unknown guild: %+v", q)
	}
}

func TestLoadQueueFromDBOrder(t *testing.T) {
	setupTestDB(t)

	for i := 0; i < 4; i++ {
		song := queue.CreateSong(&queue.SongFields{
			URL:            "https://example.invalid/" + string(rune('a'+i)),
			Title:          "Song " + string(rune('a'+i)),
			RequestedByID:  "user",
			RequestedByTag: "user#0001",
		})
		if err := queue.AddSong("guild1", song, -1); err != nil {
			t.Fatalf("failed to seed song %d: %v", i, err)
		}
	}

	queue.InvalidateCache("guild1")

	q, err := queue.HookLoadQueueFromDB("guild1")
	if err != nil {
		t.Fatalf("loadQueueFromDB returned %v, want nil", err)
	}
	if q.SongCount() != 4 {
		t.Fatalf("got %d songs, want 4", q.SongCount())
	}
	for i, song := range q.Songs() {
		if song.Position() != i {
			t.Errorf("song %d has Position %d, want %d", i, song.Position(), i)
		}
	}
}
