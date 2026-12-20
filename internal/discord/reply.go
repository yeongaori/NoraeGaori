package discord

import (
	"fmt"
	"strings"
	"sync"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/logger"
	"noraegaori/internal/messages"
)

const RequestRetries = 1

type answerState int

const (
	answerDeferred answerState = iota + 1
	answerReplied
)

var answeredInteractions sync.Map

func TrackAnswers(i *discordgo.InteractionCreate) func() {
	answeredInteractions.Store(i.Token, answerState(0))
	return func() {
		answeredInteractions.Delete(i.Token)
	}
}

func HasAnswered(i *discordgo.InteractionCreate) bool {
	state, _ := answeredInteractions.Load(i.Token)
	return state == answerReplied
}

func IsDeferred(i *discordgo.InteractionCreate) bool {
	state, _ := answeredInteractions.Load(i.Token)
	return state == answerDeferred
}

func markReplied(i *discordgo.InteractionCreate) {
	if _, ok := answeredInteractions.Load(i.Token); ok == true {
		answeredInteractions.Store(i.Token, answerReplied)
	}
}

func markDeferred(i *discordgo.InteractionCreate) {
	if _, ok := answeredInteractions.Load(i.Token); ok == true {
		answeredInteractions.Store(i.Token, answerDeferred)
	}
}

func IsMessageCommand(i *discordgo.InteractionCreate) bool {
	return strings.HasPrefix(i.Token, "message_")
}

func RespondEmbed(s *discordgo.Session, i *discordgo.InteractionCreate, embed *discordgo.MessageEmbed) {
	markReplied(i)
	if IsMessageCommand(i) == true {
		if mr, ok := messageResponders.Load(i.Token); ok == true {
			mr.(*MessageResponse).SendEmbed(embed)
		}
		return
	}
	_ = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Embeds: []*discordgo.MessageEmbed{embed},
		},
	})
}

func RespondErrorEmbed(s *discordgo.Session, i *discordgo.InteractionCreate, text string) {
	RespondEmbed(s, i, messages.CreateErrorEmbed(messages.T(i.GuildID).Titles.Error, text))
}

func RespondEphemeral(s *discordgo.Session, i *discordgo.InteractionCreate, embed *discordgo.MessageEmbed, components ...discordgo.MessageComponent) error {
	markReplied(i)
	return s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Embeds:     []*discordgo.MessageEmbed{embed},
			Components: components,
			Flags:      discordgo.MessageFlagsEphemeral,
		},
	})
}

func UpdatePanel(s *discordgo.Session, i *discordgo.InteractionCreate, embed *discordgo.MessageEmbed, components []discordgo.MessageComponent) error {
	if components == nil {
		components = []discordgo.MessageComponent{}
	}
	markReplied(i)
	return s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseUpdateMessage,
		Data: &discordgo.InteractionResponseData{
			Embeds:     []*discordgo.MessageEmbed{embed},
			Components: components,
		},
	})
}

func SendPanel(s *discordgo.Session, i *discordgo.InteractionCreate, embed *discordgo.MessageEmbed, components []discordgo.MessageComponent) (*discordgo.Message, error) {
	markReplied(i)
	if IsMessageCommand(i) == true {
		if mr, ok := messageResponders.Load(i.Token); ok == true {
			return mr.(*MessageResponse).SendPanel(embed, components)
		}
		return nil, fmt.Errorf("message responder not found")
	}

	return nil, s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Embeds:     []*discordgo.MessageEmbed{embed},
			Components: components,
		},
	})
}

func DeferResponse(s *discordgo.Session, i *discordgo.InteractionCreate) {
	markDeferred(i)
	if IsMessageCommand(i) == true {

		if mr, ok := messageResponders.Load(i.Token); ok == true {
			loadingEmbed := &discordgo.MessageEmbed{
				Color:       0xFFA500,
				Title:       messages.T(i.GuildID).Titles.Loading,
				Description: messages.T(i.GuildID).Descriptions.Loading,
			}
			mr.(*MessageResponse).SendEmbed(loadingEmbed)
		}
		return
	}
	_ = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
	})
}

func FollowUpMessage(s *discordgo.Session, i *discordgo.InteractionCreate, content string) {
	if IsMessageCommand(i) == true {
		if mr, ok := messageResponders.Load(i.Token); ok == true {
			mr.(*MessageResponse).SendFollowUp(content)
		}
		return
	}
	_, _ = s.FollowupMessageCreate(i.Interaction, false, &discordgo.WebhookParams{
		Content: content,
	})
}

func FollowUpEmbed(s *discordgo.Session, i *discordgo.InteractionCreate, embed *discordgo.MessageEmbed) {
	if IsMessageCommand(i) == true {
		if mr, ok := messageResponders.Load(i.Token); ok == true {
			mr.(*MessageResponse).SendFollowUpEmbed(embed)
		}
		return
	}
	_, _ = s.FollowupMessageCreate(i.Interaction, false, &discordgo.WebhookParams{
		Embeds: []*discordgo.MessageEmbed{embed},
	})
}

func UpdateResponseEmbed(s *discordgo.Session, i *discordgo.InteractionCreate, embed *discordgo.MessageEmbed) error {
	markReplied(i)
	if IsMessageCommand(i) == true {

		if mr, ok := messageResponders.Load(i.Token); ok == true {
			responder := mr.(*MessageResponse)
			if reply := responder.resolveReply(); reply != nil {
				_, err := s.ChannelMessageEditEmbed(responder.ChannelID, reply.ID, embed)
				return err
			}
			responder.SendEmbed(embed)
			if responder.Message != nil {
				return nil
			}
		}
		return fmt.Errorf("message responder or message not found")
	}

	_, err := s.InteractionResponseEdit(i.Interaction, &discordgo.WebhookEdit{
		Embeds: &[]*discordgo.MessageEmbed{embed},
	})
	return err
}

func UpdateErrorEmbed(s *discordgo.Session, i *discordgo.InteractionCreate, text string) {
	_ = UpdateResponseEmbed(s, i, messages.CreateErrorEmbed(messages.T(i.GuildID).Titles.Error, text))
}

func UpdateResponsePanel(s *discordgo.Session, i *discordgo.InteractionCreate, embed *discordgo.MessageEmbed, components []discordgo.MessageComponent) error {
	markReplied(i)
	if IsMessageCommand(i) == true {

		if mr, ok := messageResponders.Load(i.Token); ok == true {
			responder := mr.(*MessageResponse)
			if reply := responder.resolveReply(); reply != nil {
				logger.Debugf("Editing message %s in channel %s", reply.ID, responder.ChannelID)
				_, err := s.ChannelMessageEditComplex(&discordgo.MessageEdit{
					Channel:    responder.ChannelID,
					ID:         reply.ID,
					Embeds:     &[]*discordgo.MessageEmbed{embed},
					Components: &components,
				})
				if err != nil {
					logger.Errorf("Failed to edit message: %v", err)
				}
				return err
			}
			_, err := responder.SendPanel(embed, components)
			return err
		}
		logger.Errorf("Message responder not found for token: %s", i.Token)
		return fmt.Errorf("message responder not found")
	}

	_, err := s.InteractionResponseEdit(i.Interaction, &discordgo.WebhookEdit{
		Embeds:     &[]*discordgo.MessageEmbed{embed},
		Components: &components,
	})
	return err
}

func GetResponseMessage(s *discordgo.Session, i *discordgo.InteractionCreate) (*discordgo.Message, error) {
	if IsMessageCommand(i) == true {
		if mr, ok := messageResponders.Load(i.Token); ok == true {
			if reply := mr.(*MessageResponse).resolveReply(); reply != nil {
				return reply, nil
			}
			return nil, fmt.Errorf("message not found in responder")
		}
		return nil, fmt.Errorf("message responder not found")
	}
	return s.InteractionResponse(i.Interaction)
}

func ResolvePanelMessage(s *discordgo.Session, i *discordgo.InteractionCreate, panelMsg *discordgo.Message) *discordgo.Message {
	if panelMsg != nil {
		return panelMsg
	}

	msg, err := GetResponseMessage(s, i)
	if err != nil {
		logger.Errorf("Failed to resolve the panel message for cleanup: %v", err)
		return nil
	}
	return msg
}

func ClosePanel(s *discordgo.Session, i *discordgo.InteractionCreate, panelMsg *discordgo.Message, embed *discordgo.MessageEmbed) error {
	panelMsg = ResolvePanelMessage(s, i, panelMsg)
	if panelMsg == nil {
		return fmt.Errorf("panel message not found")
	}

	_, err := s.ChannelMessageEditComplex(&discordgo.MessageEdit{
		ID:         panelMsg.ID,
		Channel:    panelMsg.ChannelID,
		Embeds:     &[]*discordgo.MessageEmbed{embed},
		Components: &[]discordgo.MessageComponent{},
	})
	return err
}
