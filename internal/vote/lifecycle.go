package vote

import (
	"fmt"
	"noraegaori/internal/discord"
	"time"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/logger"
	"noraegaori/internal/messages"
	"noraegaori/internal/recovery"
)

func replyVoteInProgress(s *discordgo.Session, i *discordgo.InteractionCreate, title string, snapshot voteSnapshot) {
	description := messages.T(i.GuildID).Votes.InProgress
	if snapshot.messageID != "" && snapshot.channelID != "" {
		description = fmt.Sprintf("%s\n%s", description, voteMessageURL(i.GuildID, snapshot.channelID, snapshot.messageID))
	}

	_ = discord.UpdateResponseEmbed(s, i, messages.CreateWarningEmbed(title, description))
}

func ResolveRequiredVotes(s *discordgo.Session, i *discordgo.InteractionCreate, voiceChannelID string) (int, error) {
	requiredVotes, err := RequiredInChannel(s, i.GuildID, voiceChannelID, ResolveWithFetch)
	if err != nil {
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Music.ServerInfoFailed)
		return 0, err
	}
	return requiredVotes, nil
}

type Request struct {
	Kind                Kind
	Title               string
	Description         string
	Emoji               string
	VoiceChannelID      string
	RequiredVotes       int
	Target              Target
	IncludesPlayingSong bool
	OnPassed            func(s *discordgo.Session, session *Session, progress Progress)
}

func Start(s *discordgo.Session, i *discordgo.InteractionCreate, request *Request) error {
	session := newVoteSession(i.GuildID, request.Kind, request.Title, request.Emoji, request.VoiceChannelID, request.RequiredVotes)
	session.description = request.Description
	session.target = request.Target
	session.includesPlayingSong = request.IncludesPlayingSong
	session.onPassed = request.OnPassed

	adders := addersFor(i.GuildID, &request.Target)
	session.castVote(voteBallot{
		userID:    i.Member.User.ID,
		countsFor: true,
		isAdder:   isAdder(adders, i.Member.User.ID),
	})

	if snapshot, claimed := activeVotes.claim(session); !claimed {
		replyVoteInProgress(s, i, request.Title, snapshot)
		return nil
	}

	listeners, _ := humansInChannel(s, i.GuildID, request.VoiceChannelID, resolveFromCache)
	progress := session.progress(voteThreshold{required: request.RequiredVotes, adders: adders, listeners: listeners})
	_ = discord.UpdateResponseEmbed(s, i, voteProgressEmbed(i.GuildID, request.Title, request.Description, request.Emoji, session.startTime, progress))

	msg, err := discord.GetResponseMessage(s, i)
	if err != nil || msg == nil {
		logger.Errorf("Failed to get vote message: %v", err)
		activeVotes.release(session)
		discord.UpdateErrorEmbed(s, i, messages.T(i.GuildID).Errors.CommandExecutionError)
		return nil
	}

	if !activeVotes.attachMessage(session, msg.ID, msg.ChannelID) {
		session.messageID = msg.ID
		session.channelID = msg.ChannelID
		renderVoteEnded(s, session, endedBeforeAttach(session))
		return nil
	}

	recovery.Go("vote outcome", func() {
		awaitVoteOutcome(s, session)
	})
	if progress.passed {
		passVote(s, session, progress)
	}
	return nil
}

func endedBeforeAttach(session *Session) voteEndReason {
	select {
	case reason := <-session.done:
		return reason
	default:
		return voteEndCancelled
	}
}

func awaitVoteOutcome(s *discordgo.Session, session *Session) {
	discord.AddPromptReaction(s, session.channelID, session.messageID, session.emoji)

	timer := time.NewTimer(voteExpirationTime)
	defer timer.Stop()

	select {
	case reason := <-session.done:
		logger.Debugf("%s vote ended for guild %s", session.title, session.guildID)
		if reason != voteEndPassed {
			renderVoteEnded(s, session, reason)
		}
	case <-timer.C:
		logger.Debugf("%s vote expired for guild %s", session.title, session.guildID)
		if activeVotes.resolve(session) {
			renderVoteEnded(s, session, voteEndExpired)
		}
	}

	discord.ClearPromptReactions(s, session.channelID, session.messageID, session.emoji)
}
