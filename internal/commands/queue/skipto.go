package queue

import (
	"errors"
	"fmt"
	"noraegaori/internal/discord"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/messages"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
	"noraegaori/internal/vote"
)

func HandleSkipTo(s *discordgo.Session, i *discordgo.InteractionCreate) error {
	discord.DeferResponse(s, i)

	options := i.ApplicationCommandData().Options
	if len(options) == 0 {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Queue.SkipToEnterPosition)
		return nil
	}
	position := int(options[0].IntValue())

	voiceChannelID, ok := discord.CallerVoiceChannel(s, i)
	if ok == false {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Music.EnterVoiceChannel)
		return nil
	}

	q, err := queue.GetQueue(i.GuildID, false)
	if err != nil || q == nil || q.SongCount() == 0 {
		_ = discord.UpdateResponseEmbed(s, i, emptyQueueEmbed(i.GuildID))
		return nil
	}

	if position < 1 || position > q.SongCount() {
		discord.UpdateErrorEmbed(s, i, fmt.Sprintf(messages.T(i.GuildID).Queue.EnterValidRange, q.SongCount()))
		return nil
	}

	if position == 1 {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Queue.SkipToCurrent)
		return nil
	}

	targetSong := q.SongAt(position - 1)

	requiredVotes, err := vote.ResolveRequiredVotes(s, i, voiceChannelID)
	if err != nil {
		return err
	}

	if requiredVotes == 1 || discord.IsAdminMember(s, i.GuildID, i.Member) == true {
		return skipToImmediately(s, i, targetSong, vote.Target{Scope: vote.ScopeSongs, SongIDs: songIDsOf(q.Songs()[:position-1])})
	}
	return startSkipToVote(s, i, q, targetSong, position, voiceChannelID, requiredVotes)
}

func skipToImmediately(s *discordgo.Session, i *discordgo.InteractionCreate, targetSong *queue.Song, target vote.Target) error {
	vote.CancelOverlapping(i.GuildID, vote.KindSkipTo, target)

	embed, failure, err := skipToTarget(s, i.GuildID, targetSong)
	if failure != "" {
		discord.UpdateErrorEmbed(s, i, failure)
		return err
	}
	_ = discord.UpdateResponseEmbed(s, i, embed)
	return nil
}

func startSkipToVote(s *discordgo.Session, i *discordgo.InteractionCreate, q *queue.Queue, targetSong *queue.Song, position int, voiceChannelID string, requiredVotes int) error {
	return vote.Start(s, i, &vote.Request{
		Kind:                vote.KindSkipTo,
		Title:               messages.T(i.GuildID).Titles.SkipToVote,
		Description:         fmt.Sprintf(messages.T(i.GuildID).Queue.SkipToVoteDesc, messages.EscapeMarkdown(targetSong.Title()), position-1),
		Emoji:               "⏭",
		VoiceChannelID:      voiceChannelID,
		RequiredVotes:       requiredVotes,
		Target:              vote.Target{Scope: vote.ScopeSongs, SongIDs: songIDsOf(q.Songs()[:position-1])},
		IncludesPlayingSong: q.IsPlaying() == true || q.IsLoading() == true,
		OnPassed:            applySkipToVote(i.GuildID, targetSong),
	})
}

func applySkipToVote(guildID string, targetSong *queue.Song) func(*discordgo.Session, *vote.Session, vote.Progress) {
	return func(s *discordgo.Session, session *vote.Session, progress vote.Progress) {
		embed, failure, _ := skipToTarget(s, guildID, targetSong)
		if failure != "" {
			vote.RenderFailure(s, session, messages.T(guildID).Titles.Error, failure)
			return
		}
		vote.RenderResult(s, session, embed, &progress)
	}
}

func skipToTarget(s *discordgo.Session, guildID string, targetSong *queue.Song) (*discordgo.MessageEmbed, string, error) {
	t := messages.T(guildID)

	skipped := 0
	if q, err := queue.GetQueue(guildID, false); err == nil && q != nil {
		for index, song := range q.Songs() {
			if song.ID() == targetSong.ID() {
				skipped = index
				break
			}
		}
	}

	err := queue.SkipToSong(guildID, targetSong.ID())
	switch {
	case errors.Is(err, queue.ErrSongIsCurrent) == true:
		return nil, t.Queue.SkipToCurrent, nil
	case errors.Is(err, queue.ErrSongNotInQueue) == true:
		return nil, t.Queue.SkipToTargetGone, nil
	case err != nil:
		return nil, fmt.Sprintf(t.Queue.SkipToFailed, err), err
	}

	if player.IsPlaybackActive(guildID) == true {
		if err := player.SkipTo(s, guildID); err != nil {
			return nil, fmt.Sprintf(t.Queue.SkipToFailed, err), err
		}
	}

	return skipToEmbed(guildID, targetSong, skipped), "", nil
}

func skipToEmbed(guildID string, song *queue.Song, skipped int) *discordgo.MessageEmbed {
	return &discordgo.MessageEmbed{
		Color: messages.ColorSuccess,
		Title: messages.T(guildID).Queue.SkipToCompleteTitle,
		Description: fmt.Sprintf(messages.T(guildID).Queue.SkipToCompleteDesc,
			messages.FormatBoldMaskedLink(song.Title(), song.URL())),
		Fields: []*discordgo.MessageEmbedField{
			{Name: messages.T(guildID).Queue.SkipToSkippedSongs, Value: fmt.Sprintf(messages.T(guildID).Queue.SkipToSongsCount, skipped), Inline: true},
			{Name: messages.T(guildID).Fields.Requester, Value: messages.EscapeMarkdown(song.RequestedByTag()), Inline: true},
		},
		Thumbnail: &discordgo.MessageEmbedThumbnail{URL: song.Thumbnail()},
	}
}
