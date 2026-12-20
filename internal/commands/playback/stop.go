package playback

import (
	"fmt"
	"noraegaori/internal/discord"
	"noraegaori/internal/vote"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/messages"
	"noraegaori/internal/player"
)

func HandleStop(s *discordgo.Session, i *discordgo.InteractionCreate) error {
	discord.DeferResponse(s, i)

	voiceChannelID, ok := discord.CallerVoiceChannel(s, i)
	if ok == false {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Music.EnterVoiceChannel)
		return nil
	}

	if _, ok := loadVoteQueue(s, i); ok == false {
		return nil
	}

	requiredVotes, err := vote.ResolveRequiredVotes(s, i, voiceChannelID)
	if err != nil {
		return err
	}

	if requiredVotes == 1 || discord.IsAdminMember(s, i.GuildID, i.Member) == true {
		return stopImmediately(s, i)
	}

	return vote.Start(s, i, &vote.Request{
		Kind:           vote.KindStop,
		Title:          messages.T(i.GuildID).Titles.StopVote,
		Emoji:          "⏹",
		VoiceChannelID: voiceChannelID,
		RequiredVotes:  requiredVotes,
		Target:         vote.Target{Scope: vote.ScopeWholeQueue},
		OnPassed:       applyStopVote(i.GuildID),
	})
}

func stopImmediately(s *discordgo.Session, i *discordgo.InteractionCreate) error {
	vote.CancelOverlapping(i.GuildID, vote.KindStop, vote.Target{Scope: vote.ScopeWholeQueue})
	vote.CancelSuperseded(i.GuildID, vote.KindStop, false)

	if err := player.Stop(i.GuildID); err != nil {
		_ = discord.UpdateResponseEmbed(s, i, messages.CreateErrorEmbed(messages.T(i.GuildID).Music.StopFailedTitle, fmt.Sprintf(messages.T(i.GuildID).Music.StopFailedDesc, err)))
		return nil
	}

	_ = discord.UpdateResponseEmbed(s, i, messages.CreateSuccessEmbed(messages.T(i.GuildID).Music.StopSuccessTitle, messages.T(i.GuildID).Music.StopSuccessDesc))
	return nil
}

func applyStopVote(guildID string) func(*discordgo.Session, *vote.Session, vote.Progress) {
	return func(s *discordgo.Session, session *vote.Session, progress vote.Progress) {
		vote.CancelSuperseded(guildID, vote.KindStop, false)

		if err := player.Stop(guildID); err != nil {
			vote.RenderFailure(s, session, messages.T(guildID).Music.StopFailedTitle, fmt.Sprintf(messages.T(guildID).Music.StopFailedDesc, err))
			return
		}

		vote.RenderResult(s, session, messages.CreateSuccessEmbed(messages.T(guildID).Music.StopSuccessTitle, messages.T(guildID).Music.StopSuccessDesc), &progress)
	}
}
