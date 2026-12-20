package vote

import (
	"fmt"
	"time"

	"github.com/bwmarrin/discordgo"
)

var expirationTime = 60 * time.Second

type voter struct {
	userID    string
	countsFor bool
	isAdder   bool
}

type requirement struct {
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

type snapshot struct {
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
	done                chan endReason
	onPassed            func(s *discordgo.Session, session *Session, progress Progress)

	votes      map[string]struct{}
	adderVotes map[string]struct{}
	resolved   bool
	messageID  string
	channelID  string
}

func createSession(guildID string, kind Kind, title, emoji, voiceChannelID string, requiredVotes int) *Session {
	return &Session{
		guildID:        guildID,
		kind:           kind,
		title:          title,
		emoji:          emoji,
		voiceChannelID: voiceChannelID,
		requiredVotes:  requiredVotes,
		startTime:      time.Now(),
		done:           make(chan endReason, 1),
		votes:          make(map[string]struct{}, requiredVotes),
		adderVotes:     make(map[string]struct{}, 4),
	}
}

func (vs *Session) castVote(voter voter) bool {
	changed := false

	if voter.countsFor == true {
		if _, voted := vs.votes[voter.userID]; voted == false {
			vs.votes[voter.userID] = struct{}{}
			changed = true
		}
	}

	if voter.isAdder == true {
		if _, voted := vs.adderVotes[voter.userID]; voted == false {
			vs.adderVotes[voter.userID] = struct{}{}
			changed = true
		}
	}

	return changed
}

func (vs *Session) withdrawVote(voter voter) bool {
	changed := false

	if _, voted := vs.votes[voter.userID]; voted == true {
		delete(vs.votes, voter.userID)
		changed = true
	}

	if _, voted := vs.adderVotes[voter.userID]; voted == true {
		delete(vs.adderVotes, voter.userID)
		changed = true
	}

	return changed
}

func (vs *Session) progress(threshold requirement) Progress {
	adders := threshold.adders
	current := len(vs.votes)
	if threshold.listeners != nil {
		adders = make([]string, 0, len(threshold.adders))
		for _, adder := range threshold.adders {
			if _, isListening := threshold.listeners[adder]; isListening == true {
				adders = append(adders, adder)
			}
		}

		current = 0
		for userID := range threshold.listeners {
			_, hasVoted := vs.votes[userID]
			_, hasAgreed := vs.adderVotes[userID]
			if hasVoted == true || hasAgreed == true {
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
		passed:         current >= threshold.required || consented == true,
		byAdderConsent: consented == true && current < threshold.required,
	}
}

func (vs *Session) countAdderVotes(adders []string) int {
	counted := 0
	for _, adder := range adders {
		if _, voted := vs.adderVotes[adder]; voted == true {
			counted++
		}
	}
	return counted
}

func (vs *Session) snapshot() snapshot {
	return snapshot{messageID: vs.messageID, channelID: vs.channelID}
}

func (vs *Session) endWith(reason endReason) {
	select {
	case vs.done <- reason:
	default:
	}
}

func messageURL(guildID, channelID, messageID string) string {
	return fmt.Sprintf("https://discord.com/channels/%s/%s/%s", guildID, channelID, messageID)
}
