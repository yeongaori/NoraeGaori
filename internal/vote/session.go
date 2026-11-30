package vote

import (
	"fmt"
	"time"

	"github.com/bwmarrin/discordgo"
)

var voteExpirationTime = 60 * time.Second

type voteBallot struct {
	userID    string
	countsFor bool
	isAdder   bool
}

type voteThreshold struct {
	required  int
	adders    []string
	listeners map[string]struct{}
}

type Progress struct {
	current        int
	required       int
	adderVotes     int
	adderTotal     int
	passed         bool
	byAdderConsent bool
}

type voteSnapshot struct {
	messageID string
	channelID string
}

type Session struct {
	guildID             string
	kind                Kind
	title               string
	description         string
	emoji               string
	voiceChannelID      string
	requiredVotes       int
	target              Target
	includesPlayingSong bool
	startTime           time.Time
	done                chan voteEndReason
	onPassed            func(s *discordgo.Session, session *Session, progress Progress)

	votes      map[string]struct{}
	adderVotes map[string]struct{}
	resolved   bool
	messageID  string
	channelID  string
}

func newVoteSession(guildID string, kind Kind, title, emoji, voiceChannelID string, requiredVotes int) *Session {
	return &Session{
		guildID:        guildID,
		kind:           kind,
		title:          title,
		emoji:          emoji,
		voiceChannelID: voiceChannelID,
		requiredVotes:  requiredVotes,
		startTime:      time.Now(),
		done:           make(chan voteEndReason, 1),
		votes:          make(map[string]struct{}, requiredVotes),
		adderVotes:     make(map[string]struct{}, 4),
	}
}

func (vs *Session) castVote(ballot voteBallot) bool {
	changed := false

	if ballot.countsFor {
		if _, voted := vs.votes[ballot.userID]; !voted {
			vs.votes[ballot.userID] = struct{}{}
			changed = true
		}
	}

	if ballot.isAdder {
		if _, voted := vs.adderVotes[ballot.userID]; !voted {
			vs.adderVotes[ballot.userID] = struct{}{}
			changed = true
		}
	}

	return changed
}

func (vs *Session) withdrawVote(ballot voteBallot) bool {
	changed := false

	if _, voted := vs.votes[ballot.userID]; voted {
		delete(vs.votes, ballot.userID)
		changed = true
	}

	if _, voted := vs.adderVotes[ballot.userID]; voted {
		delete(vs.adderVotes, ballot.userID)
		changed = true
	}

	return changed
}

func (vs *Session) progress(threshold voteThreshold) Progress {
	adders := threshold.adders
	current := len(vs.votes)
	if threshold.listeners != nil {
		adders = make([]string, 0, len(threshold.adders))
		for _, adder := range threshold.adders {
			if _, isListening := threshold.listeners[adder]; isListening {
				adders = append(adders, adder)
			}
		}

		current = 0
		for userID := range threshold.listeners {
			_, hasVoted := vs.votes[userID]
			_, hasAgreed := vs.adderVotes[userID]
			if hasVoted || hasAgreed {
				current++
			}
		}
	}
	consented := everyAdderVoted(vs.adderVotes, adders)

	return Progress{
		current:        current,
		required:       threshold.required,
		adderVotes:     vs.countAdderVotes(adders),
		adderTotal:     len(adders),
		passed:         current >= threshold.required || consented,
		byAdderConsent: consented && current < threshold.required,
	}
}

func (vs *Session) countAdderVotes(adders []string) int {
	counted := 0
	for _, adder := range adders {
		if _, voted := vs.adderVotes[adder]; voted {
			counted++
		}
	}
	return counted
}

func (vs *Session) snapshot() voteSnapshot {
	return voteSnapshot{messageID: vs.messageID, channelID: vs.channelID}
}

func (vs *Session) endWith(reason voteEndReason) {
	select {
	case vs.done <- reason:
	default:
	}
}

func voteMessageURL(guildID, channelID, messageID string) string {
	return fmt.Sprintf("https://discord.com/channels/%s/%s/%s", guildID, channelID, messageID)
}
