package command

import (
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/config"
	"noraegaori/internal/discord"
	"noraegaori/internal/guild"
	"noraegaori/internal/logger"
	"noraegaori/internal/messages"
	"noraegaori/internal/recovery"
)

var beforeCommand atomic.Pointer[func(guildID string)]

func SetBeforeCommand(hook func(guildID string)) {
	beforeCommand.Store(&hook)
}

func runBeforeCommand(guildID string) {
	hook := beforeCommand.Load()
	if hook == nil || *hook == nil || guildID == "" {
		return
	}
	(*hook)(guildID)
}

func HandleInteraction(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if i.Type == discordgo.InteractionApplicationCommandAutocomplete {
		_ = recovery.Run("autocomplete", func() error {
			HandleAutocomplete(s, i)
			return nil
		})
		return
	}

	runBeforeCommand(i.GuildID)

	if i.Type == discordgo.InteractionMessageComponent || i.Type == discordgo.InteractionModalSubmit {
		_ = recovery.Run("component", func() error {
			if discord.HandleComponentRoute(s, i) == false && i.Type == discordgo.InteractionMessageComponent {
				discord.HandleDropdownPick(s, i)
			}
			return nil
		})
		return
	}

	if i.Type != discordgo.InteractionApplicationCommand {
		return
	}

	cmdName := i.ApplicationCommandData().Name
	cmd, exists := lookupCommand(cmdName)
	if exists == false {
		logger.Warnf("Unknown command: %s", cmdName)
		discord.RespondErrorEmbed(s, i, messages.T(i.GuildID).Errors.UnknownCommand)
		return
	}

	member := discord.InteractionMember(i)
	if member == nil {
		discord.RespondErrorEmbed(s, i, messages.T(i.GuildID).Errors.GuildOnly)
		return
	}

	if cmd.AdminOnly == true && discord.IsAdminMember(s, i.GuildID, member) == false {
		discord.RespondEmbed(s, i, messages.CreateErrorEmbed(messages.T(i.GuildID).Titles.NoPermission, messages.T(i.GuildID).Errors.AdminOnly))
		return
	}

	logger.Debugf("Executing command: %s (user: %s, guild: %s)",
		cmdName, member.User.Username, i.GuildID)

	defer discord.TrackAnswers(i)()

	if err := recovery.Run(cmdName, func() error {
		return cmd.Handler(s, i)
	}); err != nil {
		logger.Errorf("Command %s failed: %v", cmdName, err)
		text := fmt.Sprintf(messages.T(i.GuildID).Errors.CommandExecutionError, err)
		if discord.IsDeferred(i) == true {
			discord.UpdateErrorEmbed(s, i, text)
		} else if discord.HasAnswered(i) == false {
			discord.RespondErrorEmbed(s, i, text)
		}
	}
}

func HandleMessage(s *discordgo.Session, m *discordgo.MessageCreate) {

	if m.Author.Bot == true {
		return
	}

	cmd, args, ok := findTextCommand(m)
	if ok == false {
		return
	}

	member := discord.MessageMember(s, m)

	if cmd.AdminOnly == true {
		if config.IsAdmin(m.Author.ID) == false && discord.IsGuildAdmin(s, m.GuildID, member) == false {
			embed := messages.CreateErrorEmbed(messages.T(m.GuildID).Titles.NoPermission, messages.T(m.GuildID).Errors.AdminOnly)

			replyErrorEmbed(s, m, embed)
			return
		}
	}

	logger.Debugf("Executing text command: %s (user: %s, guild: %s)",
		cmd.Name, m.Author.Username, m.GuildID)

	runBeforeCommand(m.GuildID)

	runTextCommand(s, m, member, cmd, args)
}

func commandPrefix(guildID string) string {
	cfg := config.GetConfig()
	prefix := cfg.Prefix
	if guildID != "" {
		if guildPrefix, err := guild.GetPrefix(guildID); err != nil {
			logger.Warnf("failed to get guild prefix for %s: %v", guildID, err)
		} else if guildPrefix != "" {
			prefix = guildPrefix
		}
	}
	return prefix
}

func findTextCommand(m *discordgo.MessageCreate) (*Command, []string, bool) {
	prefix := commandPrefix(m.GuildID)
	if strings.HasPrefix(m.Content, prefix) == false {
		return nil, nil, false
	}

	content := strings.TrimPrefix(m.Content, prefix)
	parts := strings.Fields(content)
	if len(parts) == 0 {
		return nil, nil, false
	}

	cmdName := strings.ToLower(parts[0])

	aliasTarget, ok := lookupAlias(cmdName)
	if ok == false {
		return nil, nil, false
	}

	cmd, exists := lookupCommand(aliasTarget)
	if exists == false {
		return nil, nil, false
	}
	return cmd, parts[1:], true
}

func runTextCommand(s *discordgo.Session, m *discordgo.MessageCreate, member *discordgo.Member, cmd *Command, args []string) {
	pseudoInteraction := discord.CreatePseudoInteraction(m, member, cmd.Name, cmd.Options, args)

	messageResponder := &discord.MessageResponse{
		Session:       s,
		ChannelID:     m.ChannelID,
		Message:       nil,
		OriginalMsgID: m.ID,
	}

	defer discord.RegisterResponder(pseudoInteraction.Token, messageResponder)()
	defer discord.TrackAnswers(pseudoInteraction)()

	if err := recovery.Run(cmd.Name, func() error {
		return cmd.Handler(s, pseudoInteraction)
	}); err != nil {
		logger.Errorf("Text command %s failed: %v", cmd.Name, err)
		text := fmt.Sprintf(messages.T(m.GuildID).Errors.CommandExecutionError, err)

		if discord.IsDeferred(pseudoInteraction) == true {
			discord.UpdateErrorEmbed(s, pseudoInteraction, text)
		} else if messageResponder.Message == nil {
			replyErrorEmbed(s, m, messages.CreateErrorEmbed(messages.T(m.GuildID).Titles.Error, text))
		}
	}
}

func replyErrorEmbed(s *discordgo.Session, m *discordgo.MessageCreate, embed *discordgo.MessageEmbed) {
	_, _ = discord.SendReply(s, m.ChannelID, m.ID, &discordgo.MessageSend{
		Embeds: []*discordgo.MessageEmbed{embed},
	})
}
