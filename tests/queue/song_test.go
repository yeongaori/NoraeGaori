package queue_test

import (
	"fmt"
	"maps"
	"testing"

	"noraegaori/internal/queue"
)

func TestCreateSongKeepsFields(t *testing.T) {
	overrides := queue.CreateOverrides(map[string]string{"fx_out": "phaser"})
	fields := &queue.SongFields{
		ID:               7,
		URL:              "https://example.invalid/watch?v=song",
		Title:            "Song",
		Duration:         "3:00",
		Thumbnail:        "https://example.invalid/thumbnail.jpg",
		RequestedByID:    "user1",
		RequestedByTag:   "user1#0001",
		Position:         2,
		SeekTime:         5000,
		Uploader:         "Uploader",
		IsLive:           true,
		AutoMixOverrides: overrides,
	}
	song := queue.CreateSong(fields)

	checks := []struct {
		name string
		got  any
		want any
	}{
		{"ID", song.ID(), fields.ID},
		{"URL", song.URL(), fields.URL},
		{"Title", song.Title(), fields.Title},
		{"Duration", song.Duration(), fields.Duration},
		{"Thumbnail", song.Thumbnail(), fields.Thumbnail},
		{"RequestedByID", song.RequestedByID(), fields.RequestedByID},
		{"RequestedByTag", song.RequestedByTag(), fields.RequestedByTag},
		{"Position", song.Position(), fields.Position},
		{"SeekTime", song.SeekTime(), fields.SeekTime},
		{"Uploader", song.Uploader(), fields.Uploader},
		{"IsLive", song.IsLive(), fields.IsLive},
		{"AutoMixOverrides", fmt.Sprint(maps.Collect(song.AutoMixOverrides().All())), fmt.Sprint(maps.Collect(overrides.All()))},
	}
	for i := range checks {
		check := &checks[i]
		if check.got != check.want {
			t.Errorf("song %s = %v, want %v", check.name, check.got, check.want)
		}
	}
}
