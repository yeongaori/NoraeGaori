package playback

import (
	"fmt"
	"noraegaori/internal/discord"
	"noraegaori/internal/vote"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/logger"
	"noraegaori/internal/messages"
	"noraegaori/internal/player"
	"noraegaori/internal/queue"
)

func skipResultEmbed(guildID string, song *queue.Song, queueEnded, isStaying bool) *discordgo.MessageEmbed {
	title := messages.T(guildID).Titles.Skipped
	template := messages.T(guildID).Descriptions.Skipped
	if queueEnded == true {
		title = messages.T(guildID).Music.PlaybackEndedTitle
		template = messages.T(guildID).Music.PlaybackEndedSkip
		if isStaying == true {
			template = messages.T(guildID).Music.PlaybackEndedSkipStay
		}
	}

	embed := messages.CreateSuccessEmbed(title, fmt.Sprintf(template, messages.FormatMaskedLink(song.Title(), song.URL())))
	messages.SetThumbnail(embed, song.Thumbnail())
	return embed
}

func isStayingAfterSkip(guildID string, queueEnded bool) bool {
	return queueEnded == true && player.ShouldLeaveVoice(guildID) == false
}

func StopAfterEmptyQueue(guildID string) {
	if err := player.Stop(guildID); err != nil {
		logger.Errorf("Failed to cleanup after queue empty: %v", err)
	}
}

func loadVoteQueue(s *discordgo.Session, i *discordgo.InteractionCreate) (*queue.Queue, bool) {
	q, err := queue.GetQueue(i.GuildID, false)
	if err != nil || q == nil || q.SongCount() == 0 {
		_ = discord.UpdateResponseEmbed(s, i, messages.CreateErrorEmbed(messages.T(i.GuildID).Titles.NoSong, messages.T(i.GuildID).Errors.EmptyQueue))
		return nil, false
	}
	return q, true
}

func SkipPlayingSong(s *discordgo.Session, guildID string) (bool, error) {
	err := player.Skip(s, guildID)
	if err != nil && err != player.ErrQueueEmpty {
		return false, err
	}

	queueEnded := err == player.ErrQueueEmpty
	vote.CancelSuperseded(guildID, vote.KindSkip, queueEnded)
	return queueEnded, nil
}

func skipCurrentSong(s *discordgo.Session, guildID string, skipped *queue.Song) (*discordgo.MessageEmbed, bool, error) {
	queueEnded, err := SkipPlayingSong(s, guildID)
	if err != nil {
		return nil, false, err
	}
	return skipResultEmbed(guildID, skipped, queueEnded, isStayingAfterSkip(guildID, queueEnded)), queueEnded, nil
}

func applySkipVote(guildID string, skipped *queue.Song) func(*discordgo.Session, *vote.Session, vote.Progress) {
	return func(s *discordgo.Session, session *vote.Session, progress vote.Progress) {
		embed, queueEnded, skipErr := skipCurrentSong(s, guildID, skipped)
		if skipErr != nil {
			vote.RenderFailure(s, session, messages.T(guildID).Music.SkipFailedTitle, fmt.Sprintf(messages.T(guildID).Music.SkipFailedDesc, skipErr))
			return
		}

		vote.RenderResult(s, session, embed, &progress)

		if queueEnded == true {
			StopAfterEmptyQueue(guildID)
		}
	}
}

func HandleSkip(s *discordgo.Session, i *discordgo.InteractionCreate) error {
	discord.DeferResponse(s, i)

	voiceChannelID, ok := discord.CallerVoiceChannel(s, i)
	if ok == false {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Music.EnterVoiceChannel)
		return nil
	}

	q, ok := loadVoteQueue(s, i)
	if ok == false {
		return nil
	}

	requiredVotes, err := vote.ResolveRequiredVotes(s, i, voiceChannelID)
	if err != nil {
		return err
	}

	skipped := q.SongAt(0)

	if requiredVotes == 1 || discord.IsAdminMember(s, i.GuildID, i.Member) == true {
		return skipImmediately(s, i, skipped)
	}

	return vote.Start(s, i, &vote.Request{
		Kind:           vote.KindSkip,
		Title:          messages.T(i.GuildID).Titles.SkipVote,
		Emoji:          "⏭",
		VoiceChannelID: voiceChannelID,
		RequiredVotes:  requiredVotes,
		Target:         vote.Target{Scope: vote.ScopeCurrentSong},
		OnPassed:       applySkipVote(i.GuildID, skipped),
	})
}

func skipImmediately(s *discordgo.Session, i *discordgo.InteractionCreate, skipped *queue.Song) error {
	vote.CancelOverlapping(i.GuildID, vote.KindSkip, vote.Target{Scope: vote.ScopeCurrentSong})

	embed, queueEnded, err := skipCurrentSong(s, i.GuildID, skipped)
	if err != nil {
		logger.Errorf("Failed to skip: %v", err)
		_ = discord.UpdateResponseEmbed(s, i, messages.CreateErrorEmbed(messages.T(i.GuildID).Music.SkipFailedTitle,
			fmt.Sprintf(messages.T(i.GuildID).Music.SkipFailedDesc, err)))
		return nil
	}

	_ = discord.UpdateResponseEmbed(s, i, embed)

	if queueEnded == true {
		StopAfterEmptyQueue(i.GuildID)
	}
	return nil
}
