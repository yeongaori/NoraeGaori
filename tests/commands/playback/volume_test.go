package playback_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/commands/playback"
	"noraegaori/internal/commands/settings"
	"noraegaori/internal/messages"
	"noraegaori/internal/queue"
	"noraegaori/tests/testutil/commandtest"
	"noraegaori/tests/testutil/dbtest"
)

func levelOption(value any, optionType discordgo.ApplicationCommandOptionType) []*discordgo.ApplicationCommandInteractionDataOption {
	return []*discordgo.ApplicationCommandInteractionDataOption{{Name: "level", Type: optionType, Value: value}}
}

func wantVolume(want float64) func(t *testing.T, reply map[string]any) {
	return func(t *testing.T, _ map[string]any) {
		t.Helper()

		if stored, err := queue.GetVolume(commandtest.GuildID); err != nil || stored != want {
			t.Errorf("stored volume = (%v, %v), want %v", stored, err, want)
		}
	}
}

func closeDatabase(t *testing.T) {
	t.Helper()

	queue.InvalidateCache(commandtest.GuildID)
	dbtest.CloseUntilCleanup(t)
}

func seedVolume(volume float64) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()

		if err := queue.SetVolume(commandtest.GuildID, volume); err != nil {
			t.Fatalf("failed to seed the volume: %v", err)
		}
	}
}

func integer(volume float64) []*discordgo.ApplicationCommandInteractionDataOption {
	return levelOption(volume, discordgo.ApplicationCommandOptionInteger)
}

func TestVolume(t *testing.T) {
	commandtest.Run(t, "volume", playback.HandleVolume, slices.Concat(
		volumeAcceptedCases(),
		volumeRejectedCases(),
		volumePermissionCases(),
	))
}

func volumeAcceptedCases() []commandtest.Case {
	volumeSetTo := func(volume float64) func(*messages.Locale) string {
		return func(locale *messages.Locale) string { return fmt.Sprintf(locale.Music.VolumeSetDesc, volume) }
	}

	inVoice := []string{commandtest.CallerID}

	return []commandtest.Case{
		{
			Name:     "the current volume",
			Prepare:  seedVolume(70),
			WantText: func(locale *messages.Locale) string { return fmt.Sprintf(locale.Music.CurrentVolumeDesc, 70.0) },
		},
		{
			Name:       "a whole number",
			VoiceUsers: inVoice,
			Options:    integer(50),
			WantText:   volumeSetTo(50),
			Check:      wantVolume(50),
		},
		{
			Name:       "silence",
			VoiceUsers: inVoice,
			Options:    integer(0),
			WantText:   volumeSetTo(0),
			Check:      wantVolume(0),
		},
		{
			Name:       "the upper limit",
			VoiceUsers: inVoice,
			Options:    integer(1000),
			WantText:   volumeSetTo(1000),
			Check:      wantVolume(1000),
		},
		{
			Name:       "a fraction written as text",
			VoiceUsers: inVoice,
			Options:    levelOption("40.5", discordgo.ApplicationCommandOptionString),
			WantText:   volumeSetTo(40.5),
			Check:      wantVolume(40.5),
		},
	}
}

func volumeRejectedCases() []commandtest.Case {
	notNumber := func(locale *messages.Locale) string { return locale.Music.VolumeNotNumber }
	outOfRange := func(locale *messages.Locale) string { return locale.Music.VolumeOutOfRange }

	return []commandtest.Case{
		{
			Name:     "a number past the limit",
			Options:  integer(1001),
			Prepare:  seedVolume(70),
			WantText: outOfRange,
			Check:    wantVolume(70),
		},
		{
			Name:     "a negative number",
			Options:  integer(-1),
			Prepare:  seedVolume(70),
			WantText: outOfRange,
			Check:    wantVolume(70),
		},
		{
			Name:     "a word",
			Options:  levelOption("loud", discordgo.ApplicationCommandOptionString),
			Prepare:  seedVolume(70),
			WantText: notNumber,
			Check:    wantVolume(70),
		},
		{
			Name:     "NaN written as text",
			Options:  levelOption("NaN", discordgo.ApplicationCommandOptionString),
			Prepare:  seedVolume(70),
			WantText: notNumber,
			Check:    wantVolume(70),
		},
		{
			Name:     "a value of another type",
			Options:  levelOption(true, discordgo.ApplicationCommandOptionBoolean),
			Prepare:  seedVolume(70),
			WantText: notNumber,
			Check:    wantVolume(70),
		},
		{
			Name:     "a closed database when reading",
			Prepare:  closeDatabase,
			WantErr:  true,
			WantText: func(locale *messages.Locale) string { return commandtest.FormatPrefix(locale.Music.VolumeQueryFailed) },
		},
		{
			Name:       "a closed database when saving",
			VoiceUsers: []string{commandtest.CallerID},
			Options:    integer(50),
			Prepare:    closeDatabase,
			WantErr:    true,
			WantText:   func(locale *messages.Locale) string { return commandtest.FormatPrefix(locale.Music.VolumeSetFailed) },
		},
	}
}

func volumePermissionCases() []commandtest.Case {
	return []commandtest.Case{
		{
			Name:     "a caller outside voice",
			Options:  integer(50),
			Prepare:  seedVolume(70),
			WantText: func(locale *messages.Locale) string { return locale.Errors.NotInVoiceChannel },
			Check:    wantVolume(70),
		},
	}
}

func TestRegisterPlaybackCommands(t *testing.T) {
	commandStrings := func(string) messages.CommandStrings { return messages.CommandStrings{} }
	settings.Register(commandStrings)
	playback.Register(commandStrings)

	commandtest.WantRegistered(t, map[string]commandtest.Registration{
		"nowplaying": {Handler: playback.HandleNowPlaying},
		"volume":     {Handler: playback.HandleVolume},
		"repeat":     {SettingKey: "repeat"},
		"pause":      {Handler: playback.HandlePause},
		"resume":     {Handler: playback.HandleResume},
		"skip":       {Handler: playback.HandleSkip},
		"seek":       {Handler: playback.HandleSeek},
		"stop":       {Handler: playback.HandleStop},
	})
}
