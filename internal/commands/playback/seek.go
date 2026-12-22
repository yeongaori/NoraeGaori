package playback

import (
	"errors"
	"fmt"
	"math"
	"noraegaori/internal/discord"
	"strconv"
	"strings"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/messages"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
	"noraegaori/internal/youtube"
)

func parseSeekPosition(input string) (int, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return 0, fmt.Errorf("empty position")
	}
	parts := strings.Split(input, ":")
	if len(parts) > 3 {
		return 0, fmt.Errorf("invalid format")
	}
	values := make([]float64, len(parts))
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if i < len(parts)-1 {
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 {
				return 0, fmt.Errorf("invalid number %q", p)
			}
			if i > 0 && n >= 60 {
				return 0, fmt.Errorf("component out of range %q", p)
			}
			values[i] = float64(n)
		} else {
			f, err := strconv.ParseFloat(p, 64)
			if err != nil || f < 0 || math.IsNaN(f) == true || math.IsInf(f, 0) == true {
				return 0, fmt.Errorf("invalid number %q", p)
			}
			if len(parts) > 1 && f >= 60 {
				return 0, fmt.Errorf("component out of range %q", p)
			}
			values[i] = f
		}
	}
	var totalSeconds float64
	switch len(values) {
	case 1:
		totalSeconds = values[0]
	case 2:
		totalSeconds = values[0]*60 + values[1]
	case 3:
		totalSeconds = values[0]*3600 + values[1]*60 + values[2]
	}
	return int(math.Round(totalSeconds * 1000)), nil
}

func HandleSeek(s *discordgo.Session, i *discordgo.InteractionCreate) error {
	if _, errEmbed := discord.RequireSameVoice(s, i); errEmbed != nil {
		discord.RespondEmbed(s, i, errEmbed)
		return nil
	}

	options := i.ApplicationCommandData().Options
	if len(options) == 0 {
		discord.RespondErrorEmbed(s, i, messages.T(i.GuildID).Music.SeekInvalidFormat)
		return nil
	}
	posStr, ok := options[0].Value.(string)
	if ok == false || posStr == "" {
		discord.RespondErrorEmbed(s, i, messages.T(i.GuildID).Music.SeekInvalidFormat)
		return nil
	}
	posMs, err := parseSeekPosition(posStr)
	if err != nil {
		discord.RespondErrorEmbed(s, i, messages.T(i.GuildID).Music.SeekInvalidFormat)
		return nil
	}

	q, err := queue.GetQueue(i.GuildID, true)
	if err != nil || q == nil || q.SongCount() == 0 {
		discord.RespondErrorEmbed(s, i, messages.T(i.GuildID).Errors.EmptyQueue)
		return nil
	}
	currentSong := q.SongAt(0)
	if currentSong.IsLive() == true {
		discord.RespondErrorEmbed(s, i, messages.T(i.GuildID).Music.SeekLiveStream)
		return nil
	}
	durationMs := youtube.ParseDuration(currentSong.Duration()) * 1000
	if durationMs > 0 && posMs > durationMs {
		discord.RespondErrorEmbed(s, i, messages.T(i.GuildID).Music.SeekOutOfBounds)
		return nil
	}

	discord.DeferResponse(s, i)

	if err := player.Seek(i.GuildID, posMs); errors.Is(err, player.ErrNotPlaying) == true {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Music.NotPlayingOrLoading)
		return nil
	} else if errors.Is(err, player.ErrSongChanged) == true {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Music.SeekSongChanged)
		return nil
	} else if err != nil {
		discord.UpdateErrorEmbed(s, i, fmt.Sprintf(messages.T(i.GuildID).Music.SeekFailed, err))
		return err
	}

	embed := messages.CreateSuccessEmbed(
		messages.T(i.GuildID).Music.SeekedTitle,
		fmt.Sprintf(messages.T(i.GuildID).Music.SeekedDesc,
			messages.FormatMaskedLink(currentSong.Title(), currentSong.URL()),
			messages.FormatDuration(posMs/1000),
			currentSong.Duration()),
	)
	_ = discord.UpdateResponseEmbed(s, i, embed)
	return nil
}
