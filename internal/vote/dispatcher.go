package vote

import "noraegaori/internal/discord"

import "github.com/bwmarrin/discordgo"

func RegisterDispatcher(s *discordgo.Session) {
	s.AddHandler(onVoteReactionAdd)
	s.AddHandler(onVoteReactionRemove)
	s.AddHandler(onVoteVoiceStateUpdate)
}

func sessionForReaction(s *discordgo.Session, userID, messageID, emoji string) *Session {
	if s.State == nil || s.State.User == nil || userID == s.State.User.ID {
		return nil
	}

	session := activeVotes.sessionForMessage(messageID)
	if session == nil || session.emoji != emoji {
		return nil
	}
	return session
}

func currentThreshold(s *discordgo.Session, session *Session) requirement {
	threshold := requirement{required: session.requiredVotes, adders: addersFor(session.guildID, &session.target)}

	required, err := RequiredInChannel(s, session.guildID, session.voiceChannelID, resolveFromCache)
	if err != nil {
		return threshold
	}
	threshold.required = required
	threshold.listeners, _ = humansInChannel(s, session.guildID, session.voiceChannelID, resolveFromCache)
	return threshold
}

func onVoteVoiceStateUpdate(s *discordgo.Session, update *discordgo.VoiceStateUpdate) {
	if update.VoiceState == nil {
		return
	}

	before := ""
	if update.BeforeUpdate != nil {
		before = update.BeforeUpdate.ChannelID
	}
	if before == update.ChannelID {
		return
	}

	for _, channelID := range []string{before, update.ChannelID} {
		if channelID == "" {
			continue
		}
		for _, session := range activeVotes.sessionsInChannel(update.GuildID, channelID) {
			progress, isLive := activeVotes.recount(session, currentThreshold(s, session))
			if isLive == false {
				continue
			}
			if progress.passed == true {
				passVote(s, session, progress)
				continue
			}
			renderVoteProgress(s, session, progress)
		}
	}
}

func onVoteReactionAdd(s *discordgo.Session, r *discordgo.MessageReactionAdd) {
	session := sessionForReaction(s, r.UserID, r.MessageID, r.Emoji.Name)
	if session == nil {
		return
	}

	threshold := currentThreshold(s, session)

	voter, eligible := classifyVoter(s, session.guildID, session.voiceChannelID, r.UserID, threshold.adders)
	if eligible == false {
		discord.RemoveUserReaction(s, session.channelID, session.messageID, session.emoji, r.UserID)
		return
	}

	progress, counted := activeVotes.recordVote(session, voter, threshold)
	if counted == false {
		return
	}

	if progress.passed == false {
		renderVoteProgress(s, session, progress)
		return
	}

	passVote(s, session, progress)
}

func passVote(s *discordgo.Session, session *Session, progress Progress) {
	if activeVotes.resolve(session) == false {
		return
	}

	session.onPassed(s, session, progress)
	session.endWith(endPassed)
}

func onVoteReactionRemove(s *discordgo.Session, r *discordgo.MessageReactionRemove) {
	session := sessionForReaction(s, r.UserID, r.MessageID, r.Emoji.Name)
	if session == nil {
		return
	}

	threshold := currentThreshold(s, session)

	progress, withdrawn := activeVotes.retractVote(session, voter{userID: r.UserID}, threshold)
	if withdrawn == false {
		return
	}

	renderVoteProgress(s, session, progress)
}
