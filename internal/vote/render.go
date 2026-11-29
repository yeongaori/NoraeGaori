package vote

import (
	"fmt"
	"time"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/logger"
	"noraegaori/internal/messages"
)

var editVoteMessage = func(s *discordgo.Session, channelID, messageID string, embed *discordgo.MessageEmbed) {
	if channelID == "" || messageID == "" {
		return
	}

	if _, err := s.ChannelMessageEditEmbed(channelID, messageID, embed); err != nil {
		logger.Warnf("Failed to edit vote message %s: %v", messageID, err)
	}
}

func voteProgressEmbed(guildID, title, description, emoji string, startTime time.Time, progress Progress) *discordgo.MessageEmbed {
	remaining := int(voteExpirationTime.Seconds()) - int(time.Since(startTime).Seconds())
	if remaining < 0 {
		remaining = 0
	}

	embed := messages.CreateWarningEmbed(title, description)
	messages.AddField(embed, messages.T(guildID).Fields.CurrentVote, fmt.Sprintf("%d/%d", progress.current, progress.required), true)
	addAdderField(embed, guildID, progress)
	messages.SetFooter(embed, fmt.Sprintf(messages.T(guildID).Footers.VoteReaction, emoji, remaining))
	return embed
}

func addAdderField(embed *discordgo.MessageEmbed, guildID string, progress Progress) {
	if progress.adderTotal == 0 {
		return
	}

	messages.AddField(embed, messages.T(guildID).Fields.AdderVote, fmt.Sprintf("%d/%d", progress.adderVotes, progress.adderTotal), true)
}

func renderVoteProgress(s *discordgo.Session, session *Session, progress Progress) {
	editVoteMessage(s, session.channelID, session.messageID, voteProgressEmbed(session.guildID, session.title, session.description, session.emoji, session.startTime, progress))
}

func renderVoteEnded(s *discordgo.Session, session *Session, reason voteEndReason) {
	editVoteMessage(s, session.channelID, session.messageID, messages.CreateWarningEmbed(session.title, voteEndDescription(session.guildID, reason)))
}

func RenderFailure(s *discordgo.Session, session *Session, title, description string) {
	editVoteMessage(s, session.channelID, session.messageID, messages.CreateErrorEmbed(title, description))
}

func RenderResult(s *discordgo.Session, session *Session, embed *discordgo.MessageEmbed, progress *Progress) {
	messages.AddField(embed, messages.T(session.guildID).Fields.VoteResult, fmt.Sprintf("%d/%d", progress.current, progress.required), true)
	if progress.byAdderConsent {
		messages.SetFooter(embed, messages.T(session.guildID).Votes.AllAddersAgreed)
	}
	editVoteMessage(s, session.channelID, session.messageID, embed)
}
