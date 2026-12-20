package voice

import (
	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/discord"
	"noraegaori/internal/logger"
	"noraegaori/internal/messages"
	"noraegaori/internal/queue"
	"noraegaori/internal/vote"
)

var cancelSkipVotes = vote.CancelSkipVotes

func HandleLeave(s *discordgo.Session, i *discordgo.InteractionCreate) error {
	botChannelID := botVoiceChannelID(s, i.GuildID)
	if botChannelID == "" {
		discord.RespondErrorEmbed(s, i, messages.T(i.GuildID).Voice.BotNotInVoice)
		return nil
	}
	if guardVoiceAccess(s, i, leaveAction, "", botChannelID) == false {
		return nil
	}

	discord.DeferResponse(s, i)
	leaveVoice(s, i)
	return nil
}

func leaveVoice(s *discordgo.Session, i *discordgo.InteractionCreate) {
	cancelSkipVotes(i.GuildID)

	if err := suspendPlayback(i.GuildID); err != nil {
		logger.Errorf("Failed to leave voice for guild %s: %v", i.GuildID, err)
		_ = discord.UpdateResponseEmbed(s, i, messages.CreateErrorEmbed(messages.T(i.GuildID).Voice.LeaveFailedTitle, messages.T(i.GuildID).Voice.LeaveFailedDesc))
		return
	}

	description := messages.T(i.GuildID).Voice.LeaveSuccessDesc
	if hasQueuedSongs(i.GuildID) == true {
		description = messages.T(i.GuildID).Voice.LeavePausedDesc
	}
	_ = discord.UpdateResponseEmbed(s, i, messages.CreateSuccessEmbed(messages.T(i.GuildID).Voice.LeaveSuccessTitle, description))
}

func hasQueuedSongs(guildID string) bool {
	q, err := queue.GetQueue(guildID, false)
	return err == nil && q != nil && q.SongCount() > 0
}
