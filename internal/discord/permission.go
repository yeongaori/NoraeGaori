package discord

import (
	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/logger"
	"noraegaori/internal/messages"
	"noraegaori/internal/queue"
)

func IsGuildAdmin(s *discordgo.Session, guildID string, member *discordgo.Member) bool {
	if member == nil || member.User == nil {
		return false
	}
	if hasAdministrator(member.Permissions) == true {
		return true
	}

	guild, err := s.State.Guild(guildID)
	if err != nil {
		guild, err = s.Guild(guildID)
		if err != nil {
			logger.Warnf("Failed to get guild %s: %v", guildID, err)
			return false
		}
	}

	if guild.OwnerID == member.User.ID {
		return true
	}

	var perms int64 = 0

	for _, role := range guild.Roles {
		if role.ID == guildID {
			perms |= role.Permissions
			break
		}
	}

	for _, roleID := range member.Roles {
		for _, role := range guild.Roles {
			if role.ID == roleID {
				perms |= role.Permissions
				break
			}
		}
	}

	return hasAdministrator(perms)
}

func hasAdministrator(permissions int64) bool {
	return (permissions & discordgo.PermissionAdministrator) == discordgo.PermissionAdministrator
}

func CallerVoiceChannel(s *discordgo.Session, i *discordgo.InteractionCreate) (string, bool) {
	voiceState, err := s.State.VoiceState(i.GuildID, i.Member.User.ID)
	if err != nil || voiceState.ChannelID == "" {
		return "", false
	}
	return voiceState.ChannelID, true
}

func RequireSameVoice(s *discordgo.Session, i *discordgo.InteractionCreate) (string, *discordgo.MessageEmbed) {

	voiceChannelID, ok := CallerVoiceChannel(s, i)
	if ok == false {
		return "", messages.CreateErrorEmbed(messages.T(i.GuildID).Titles.Error, messages.T(i.GuildID).Errors.NotInVoiceChannel)
	}

	q, err := queue.GetQueue(i.GuildID, false)
	if err != nil || q == nil || q.VoiceChannelID() == "" {

		return voiceChannelID, nil
	}

	if voiceChannelID != q.VoiceChannelID() {
		return "", messages.CreateErrorEmbed(messages.T(i.GuildID).Titles.Error, messages.T(i.GuildID).Errors.MustBeInBotChannel)
	}

	return voiceChannelID, nil
}
