package settings

import (
	"strings"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/discord"
	"noraegaori/internal/logger"
)

func requestedCategory(i *discordgo.InteractionCreate, isAdmin bool) string {
	options := i.ApplicationCommandData().Options
	if len(options) > 0 {
		requested := strings.ToLower(strings.TrimSpace(options[0].StringValue()))
		if isVisibleCategory(requested, isAdmin) == true {
			return requested
		}
	}
	return defaultCategory(isAdmin)
}

func renderPanel(guildID string, target *panelTarget) (*discordgo.MessageEmbed, []discordgo.MessageComponent) {
	view := newPanelView(guildID, target.category, target.isAdmin)
	return createSettingsEmbed(view), createPanelControls(view)
}

func OpenMixingPanel(s *discordgo.Session, ic *discordgo.InteractionCreate) {
	isAdmin := discord.IsAdminMember(s, ic.GuildID, ic.Member)
	embed, components := renderPanel(ic.GuildID, &panelTarget{isAdmin: isAdmin, category: categoryMixing})
	if err := discord.RespondEphemeral(s, ic, embed, components...); err != nil {
		logger.Errorf("Failed to open the mixing settings: %v", err)
	}
}

func HandleSettingsPanel(s *discordgo.Session, i *discordgo.InteractionCreate) error {
	isAdmin := discord.IsAdminMember(s, i.GuildID, i.Member)
	embed, components := renderPanel(i.GuildID, &panelTarget{isAdmin: isAdmin, category: requestedCategory(i, isAdmin)})

	if _, err := discord.SendPanel(s, i, embed, components); err != nil {
		logger.Errorf("Failed to send the settings panel: %v", err)
		return err
	}
	return nil
}
