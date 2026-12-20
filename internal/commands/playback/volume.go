package playback

import (
	"fmt"
	"math"
	"noraegaori/internal/discord"
	"strconv"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/messages"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
)

func HandleVolume(s *discordgo.Session, i *discordgo.InteractionCreate) error {
	options := i.ApplicationCommandData().Options

	if len(options) == 0 {
		volume, err := queue.GetVolume(i.GuildID)
		if err != nil {
			discord.RespondErrorEmbed(s, i, fmt.Sprintf(messages.T(i.GuildID).Music.VolumeQueryFailed, err))
			return err
		}
		discord.RespondEmbed(s, i, messages.CreateInfoEmbed(messages.T(i.GuildID).Music.CurrentVolumeTitle, fmt.Sprintf(messages.T(i.GuildID).Music.CurrentVolumeDesc, volume)))
		return nil
	}

	var volume float64
	switch v := options[0].Value.(type) {
	case float64:
		volume = v
	case string:
		var err error
		volume, err = strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(volume) == true {
			discord.RespondErrorEmbed(s, i, messages.T(i.GuildID).Music.VolumeNotNumber)
			return nil
		}
	default:
		discord.RespondErrorEmbed(s, i, messages.T(i.GuildID).Music.VolumeNotNumber)
		return nil
	}

	if volume < 0 || volume > 1000 {
		discord.RespondErrorEmbed(s, i, messages.T(i.GuildID).Music.VolumeOutOfRange)
		return nil
	}

	if _, errEmbed := discord.RequireSameVoice(s, i); errEmbed != nil {
		discord.RespondEmbed(s, i, errEmbed)
		return nil
	}

	if err := player.SetVolume(i.GuildID, volume); err != nil {
		discord.RespondErrorEmbed(s, i, fmt.Sprintf(messages.T(i.GuildID).Music.VolumeSetFailed, err))
		return err
	}

	discord.RespondEmbed(s, i, messages.CreateSuccessEmbed(messages.T(i.GuildID).Music.VolumeSetTitle, fmt.Sprintf(messages.T(i.GuildID).Music.VolumeSetDesc, volume)))
	return nil
}
