package playback

import (
	"fmt"
	"noraegaori/internal/discord"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/messages"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
)

func HandleNowPlaying(s *discordgo.Session, i *discordgo.InteractionCreate) error {
	q, err := queue.GetQueue(i.GuildID, false)
	if err != nil || q == nil || q.SongCount() == 0 {
		discord.RespondEmbed(s, i, messages.CreateErrorEmbed(messages.T(i.GuildID).Titles.NoSong, messages.T(i.GuildID).Errors.EmptyQueue))
		return nil
	}

	song := q.SongAt(0)

	var title string
	var color int
	if q.IsLoading() == true {
		title = messages.T(i.GuildID).Music.NowPlayingLoading
		color = messages.ColorWarning
	} else if q.IsPlaying() == true {
		title = messages.T(i.GuildID).Music.NowPlayingPlaying
		color = messages.ColorSuccess
	} else {
		title = messages.T(i.GuildID).Music.NowPlayingPaused
		color = messages.ColorPaused
	}

	progressText := song.Duration()
	if q.IsPlaying() == true && song.IsLive() == false {
		position := player.GetCurrentPosition(i.GuildID)
		positionStr := messages.FormatDuration(position / 1000)
		progressText = fmt.Sprintf("%s / %s", positionStr, song.Duration())
	}
	if song.IsLive() == false {
		trimStart, trimEnd := player.GetTrimRange(i.GuildID)
		if trimStart > 0 || trimEnd > 0 {
			endStr := song.Duration()
			if trimEnd > 0 {
				endStr = messages.FormatDuration(trimEnd / 1000)
			}
			progressText = fmt.Sprintf("%s (%s - %s)", progressText, messages.FormatDuration(trimStart/1000), endStr)
		}
	}

	embed := &discordgo.MessageEmbed{
		Color:       color,
		Title:       title,
		Description: messages.FormatBoldMaskedLink(song.Title(), song.URL()),
		Fields: []*discordgo.MessageEmbedField{
			{Name: messages.T(i.GuildID).Fields.Uploader, Value: messages.EscapeMarkdown(song.Uploader()), Inline: true},
			{Name: messages.T(i.GuildID).Fields.Duration, Value: progressText, Inline: true},
			{Name: messages.T(i.GuildID).Fields.Requester, Value: messages.EscapeMarkdown(song.RequestedByTag()), Inline: true},
		},
		Thumbnail: &discordgo.MessageEmbedThumbnail{URL: song.Thumbnail()},
	}

	if q.SongCount() > 1 {
		messages.AddField(embed, messages.T(i.GuildID).Fields.NextSong, fmt.Sprintf("**%s**", messages.EscapeMarkdown(q.SongAt(1).Title())), false)
	}

	discord.RespondEmbed(s, i, embed)
	return nil
}
