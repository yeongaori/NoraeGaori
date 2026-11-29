package vote

import "noraegaori/internal/discord"

import "github.com/bwmarrin/discordgo"

func RegisterDispatcher(s *discordgo.Session) {
	s.AddHandler(onVoteReactionAdd)
	s.AddHandler(onVoteReactionRemove)
}

func voteForReaction(s *discordgo.Session, userID, messageID, emoji string) *Session {
	if s.State == nil || s.State.User == nil || userID == s.State.User.ID {
		return nil
	}

	session := activeVotes.sessionForMessage(messageID)
	if session == nil || session.emoji != emoji {
		return nil
	}
	return session
}

func currentThreshold(s *discordgo.Session, session *Session) voteThreshold {
	required, err := RequiredInChannel(s, session.guildID, session.voiceChannelID, resolveFromCache)
	if err != nil {
		required = session.requiredVotes
	}

	return voteThreshold{required: required, adders: addersFor(session.guildID, &session.target)}
}

func onVoteReactionAdd(s *discordgo.Session, r *discordgo.MessageReactionAdd) {
	session := voteForReaction(s, r.UserID, r.MessageID, r.Emoji.Name)
	if session == nil {
		return
	}

	threshold := currentThreshold(s, session)

	ballot, eligible := classifyVoter(s, session.guildID, session.voiceChannelID, r.UserID, threshold.adders)
	if !eligible {
		discord.RemoveUserReaction(s, session.channelID, session.messageID, session.emoji, r.UserID)
		return
	}

	progress, counted := activeVotes.recordVote(session, ballot, threshold)
	if !counted {
		return
	}

	if !progress.passed {
		renderVoteProgress(s, session, progress)
		return
	}

	passVote(s, session, progress)
}

func passVote(s *discordgo.Session, session *Session, progress Progress) {
	if !activeVotes.resolve(session) {
		return
	}

	session.onPassed(s, session, progress)
	session.endWith(voteEndPassed)
}

func onVoteReactionRemove(s *discordgo.Session, r *discordgo.MessageReactionRemove) {
	session := voteForReaction(s, r.UserID, r.MessageID, r.Emoji.Name)
	if session == nil {
		return
	}

	threshold := currentThreshold(s, session)

	progress, withdrawn := activeVotes.retractVote(session, voteBallot{userID: r.UserID}, threshold)
	if !withdrawn {
		return
	}

	renderVoteProgress(s, session, progress)
}
