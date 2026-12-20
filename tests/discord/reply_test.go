package discord_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/discord"
	"noraegaori/internal/messages"
	"noraegaori/tests/testutil/discordtest"
	"noraegaori/tests/testutil/queuetest"
)

const (
	replyGuildID       = "reply-guild"
	replyChannelID     = "222"
	storedMessageID    = "555"
	interactionReply   = "/api/interactions/111/token/callback"
	followUpPath       = "/webhooks/app/token"
	originalReplyPath  = "/webhooks/app/token/messages/@original"
	channelMessagePath = "/channels/" + replyChannelID + "/messages"
)

type replyCase struct {
	name             string
	isMessageCommand bool
	hasResponder     bool
	send             func(s *discordgo.Session, i *discordgo.InteractionCreate)
	wantMethod       string
	wantPath         string
	wantTexts        []string
	unwantedTexts    []string
}

const (
	privateFlag       = `"flags":64`
	replyingToCommand = `"message_reference":{"message_id":"origin"`
)

func replyInteraction(isMessageCommand bool) *discordgo.InteractionCreate {
	if isMessageCommand == true {
		return &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{GuildID: replyGuildID, ChannelID: replyChannelID, Token: "message_reply_" + replyChannelID}}
	}
	return discordtest.WithToken(&discordgo.InteractionCreate{Interaction: &discordgo.Interaction{Type: discordgo.InteractionApplicationCommand, GuildID: replyGuildID}})
}

func newResponder(session *discordgo.Session, message *discordgo.Message) *discord.MessageResponse {
	return &discord.MessageResponse{Session: session, ChannelID: replyChannelID, Message: message, OriginalMsgID: "origin"}
}

func runReplyCases(t *testing.T, cases []replyCase) {
	t.Helper()

	for index := range cases {
		current := &cases[index]
		t.Run(current.name, func(t *testing.T) {
			session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))
			ic := replyInteraction(current.isMessageCommand)
			if current.hasResponder == true {
				defer discord.RegisterResponder(ic.Token, newResponder(session, nil))()
			}

			current.send(session, ic)

			sent := requests()
			if current.wantMethod == "" {
				if len(sent) != 0 {
					t.Errorf("sent %v, want nothing", sent)
				}
				return
			}
			if len(sent) != 1 || sent[0].Method != current.wantMethod || sent[0].Path != current.wantPath {
				t.Fatalf("sent %v, want one %s %s", sent, current.wantMethod, current.wantPath)
			}
			body := string(sent[0].RawBody)
			for _, want := range current.wantTexts {
				if strings.Contains(body, want) == false {
					t.Errorf("the request body %s does not contain %s", body, want)
				}
			}
			for _, unwanted := range current.unwantedTexts {
				if strings.Contains(body, unwanted) == true {
					t.Errorf("the request body %s contains %s", body, unwanted)
				}
			}
		})
	}
}

func TestReplyHelpersPaths(t *testing.T) {
	respondErrorEmbed := func(s *discordgo.Session, i *discordgo.InteractionCreate) { discord.RespondErrorEmbed(s, i, "broken") }
	updateErrorEmbed := func(s *discordgo.Session, i *discordgo.InteractionCreate) { discord.UpdateErrorEmbed(s, i, "broken") }
	respondEmbed := func(s *discordgo.Session, i *discordgo.InteractionCreate) {
		discord.RespondEmbed(s, i, &discordgo.MessageEmbed{Title: "answer"})
	}
	deferResponse := func(s *discordgo.Session, i *discordgo.InteractionCreate) { discord.DeferResponse(s, i) }
	followUpMessage := func(s *discordgo.Session, i *discordgo.InteractionCreate) { discord.FollowUpMessage(s, i, "later") }
	followUpEmbed := func(s *discordgo.Session, i *discordgo.InteractionCreate) {
		discord.FollowUpEmbed(s, i, &discordgo.MessageEmbed{Title: "summary"})
	}
	loadingTitle := messages.T(replyGuildID).Titles.Loading
	errorTitle := messages.T(replyGuildID).Titles.Error

	runReplyCases(t, []replyCase{
		{name: "an error embed reply to a slash command", send: respondErrorEmbed, wantMethod: http.MethodPost, wantPath: interactionReply, wantTexts: []string{`"type":4`, errorTitle, `"description":"broken"`}, unwantedTexts: []string{privateFlag}},
		{name: "an error embed reply to a text command", isMessageCommand: true, hasResponder: true, send: respondErrorEmbed, wantMethod: http.MethodPost, wantPath: channelMessagePath, wantTexts: []string{errorTitle, `"description":"broken"`, replyingToCommand}},
		{name: "an error embed reply without a responder", isMessageCommand: true, send: respondErrorEmbed},
		{name: "an error embed edit of a slash command reply", send: updateErrorEmbed, wantMethod: http.MethodPatch, wantPath: originalReplyPath, wantTexts: []string{errorTitle, `"description":"broken"`}},
		{name: "an embed reply to a slash command", send: respondEmbed, wantMethod: http.MethodPost, wantPath: interactionReply, wantTexts: []string{`"type":4`, `"title":"answer"`}, unwantedTexts: []string{privateFlag}},
		{name: "an embed reply to a text command", isMessageCommand: true, hasResponder: true, send: respondEmbed, wantMethod: http.MethodPost, wantPath: channelMessagePath, wantTexts: []string{`"title":"answer"`, replyingToCommand}},
		{name: "an embed reply without a responder", isMessageCommand: true, send: respondEmbed},
		{name: "a deferred slash command", send: deferResponse, wantMethod: http.MethodPost, wantPath: interactionReply, wantTexts: []string{`"type":5`}},
		{name: "a deferred text command", isMessageCommand: true, hasResponder: true, send: deferResponse, wantMethod: http.MethodPost, wantPath: channelMessagePath, wantTexts: []string{loadingTitle, replyingToCommand}},
		{name: "a deferred text command without a responder", isMessageCommand: true, send: deferResponse},
		{name: "a follow-up text for a slash command", send: followUpMessage, wantMethod: http.MethodPost, wantPath: followUpPath, wantTexts: []string{`"content":"later"`}},
		{name: "a follow-up text for a text command", isMessageCommand: true, hasResponder: true, send: followUpMessage, wantMethod: http.MethodPost, wantPath: channelMessagePath, wantTexts: []string{`"content":"later"`}, unwantedTexts: []string{"message_reference"}},
		{name: "a follow-up text without a responder", isMessageCommand: true, send: followUpMessage},
		{name: "a follow-up embed for a slash command", send: followUpEmbed, wantMethod: http.MethodPost, wantPath: followUpPath, wantTexts: []string{`"title":"summary"`}},
		{name: "a follow-up embed for a text command", isMessageCommand: true, hasResponder: true, send: followUpEmbed, wantMethod: http.MethodPost, wantPath: channelMessagePath, wantTexts: []string{`"title":"summary"`}, unwantedTexts: []string{"message_reference"}},
		{name: "a follow-up embed without a responder", isMessageCommand: true, send: followUpEmbed},
	})
}

func TestTrackAnswers(t *testing.T) {
	embed := &discordgo.MessageEmbed{Title: "answer"}
	cases := []struct {
		name         string
		respond      func(s *discordgo.Session, i *discordgo.InteractionCreate)
		wantAnswered bool
		wantDeferred bool
	}{
		{name: "RespondEmbed", respond: func(s *discordgo.Session, i *discordgo.InteractionCreate) { discord.RespondEmbed(s, i, embed) }, wantAnswered: true},
		{name: "RespondEphemeral", respond: func(s *discordgo.Session, i *discordgo.InteractionCreate) { _ = discord.RespondEphemeral(s, i, embed) }, wantAnswered: true},
		{name: "UpdatePanel", respond: func(s *discordgo.Session, i *discordgo.InteractionCreate) { _ = discord.UpdatePanel(s, i, embed, nil) }, wantAnswered: true},
		{name: "SendPanel", respond: func(s *discordgo.Session, i *discordgo.InteractionCreate) { _, _ = discord.SendPanel(s, i, embed, nil) }, wantAnswered: true},
		{name: "DeferResponse", respond: func(s *discordgo.Session, i *discordgo.InteractionCreate) { discord.DeferResponse(s, i) }, wantDeferred: true},
		{
			name: "DeferResponse then UpdateResponseEmbed",
			respond: func(s *discordgo.Session, i *discordgo.InteractionCreate) {
				discord.DeferResponse(s, i)
				_ = discord.UpdateResponseEmbed(s, i, embed)
			},
			wantAnswered: true,
		},
		{
			name: "DeferResponse then UpdateResponsePanel",
			respond: func(s *discordgo.Session, i *discordgo.InteractionCreate) {
				discord.DeferResponse(s, i)
				_ = discord.UpdateResponsePanel(s, i, embed, nil)
			},
			wantAnswered: true,
		},
	}

	for i := range cases {
		testCase := &cases[i]
		t.Run(testCase.name, func(t *testing.T) {
			session, _ := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))
			ic := replyInteraction(false)
			check := func(wantAnswered, wantDeferred bool) {
				t.Helper()
				if got := discord.HasAnswered(ic); got != wantAnswered {
					t.Errorf("%s: HasAnswered = %v, want %v", testCase.name, got, wantAnswered)
				}
				if got := discord.IsDeferred(ic); got != wantDeferred {
					t.Errorf("%s: IsDeferred = %v, want %v", testCase.name, got, wantDeferred)
				}
			}

			testCase.respond(session, ic)
			check(false, false)

			release := discord.TrackAnswers(ic)
			testCase.respond(session, ic)
			check(testCase.wantAnswered, testCase.wantDeferred)

			release()
			check(false, false)
		})
	}
}

func TestUpdateResponseEmbedPaths(t *testing.T) {
	embed := &discordgo.MessageEmbed{Title: "final"}

	t.Run("a slash command", func(t *testing.T) {
		session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))

		if err := discord.UpdateResponseEmbed(session, replyInteraction(false), embed); err != nil {
			t.Fatalf("UpdateResponseEmbed returned %v", err)
		}
		if sent := requests(); len(sent) != 1 || sent[0].Method != http.MethodPatch || sent[0].Path != originalReplyPath || strings.Contains(string(sent[0].RawBody), `"title":"final"`) == false {
			t.Errorf("sent %v, want an edit of the original reply with the embed", sent)
		}
	})

	t.Run("a text command with a reply", func(t *testing.T) {
		session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))
		ic := replyInteraction(true)
		defer discord.RegisterResponder(ic.Token, newResponder(session, &discordgo.Message{ID: storedMessageID}))()

		if err := discord.UpdateResponseEmbed(session, ic, embed); err != nil {
			t.Fatalf("UpdateResponseEmbed returned %v", err)
		}
		if sent := requests(); len(sent) != 1 || sent[0].Method != http.MethodPatch || sent[0].Path != channelMessagePath+"/"+storedMessageID || strings.Contains(string(sent[0].RawBody), `"title":"final"`) == false {
			t.Errorf("sent %v, want an edit of the stored reply with the embed", sent)
		}
	})

	t.Run("a text command before its reply", func(t *testing.T) {
		session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))
		ic := replyInteraction(true)
		defer discord.RegisterResponder(ic.Token, newResponder(session, nil))()

		if err := discord.UpdateResponseEmbed(session, ic, embed); err != nil {
			t.Fatalf("UpdateResponseEmbed returned %v", err)
		}
		if sent := requests(); len(sent) != 1 || sent[0].Method != http.MethodPost || sent[0].Path != channelMessagePath || strings.Contains(string(sent[0].RawBody), `"title":"final"`) == false || strings.Contains(string(sent[0].RawBody), replyingToCommand) == false {
			t.Errorf("sent %v, want the embed posted as a fresh reply to the command", sent)
		}
	})

	t.Run("a text command without responder", func(t *testing.T) {
		session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))

		if err := discord.UpdateResponseEmbed(session, replyInteraction(true), embed); err == nil {
			t.Error("UpdateResponseEmbed returned no error without a responder")
		}
		if sent := requests(); len(sent) != 0 {
			t.Errorf("sent %v, want nothing", sent)
		}
	})
}

func TestUpdateResponsePanelPaths(t *testing.T) {
	components := []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{discordgo.Button{Label: "Next", CustomID: "next"}}}}
	embed := &discordgo.MessageEmbed{Title: "results"}

	t.Run("a slash command", func(t *testing.T) {
		session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))

		if err := discord.UpdateResponsePanel(session, replyInteraction(false), embed, components); err != nil {
			t.Fatalf("UpdateResponsePanel returned %v", err)
		}
		if sent := requests(); len(sent) != 1 || sent[0].Method != http.MethodPatch || sent[0].Path != originalReplyPath || strings.Contains(string(sent[0].RawBody), `"custom_id":"next"`) == false {
			t.Errorf("sent %v, want an edit of the original reply with the button", sent)
		}
	})

	t.Run("a text command with a reply", func(t *testing.T) {
		session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))
		ic := replyInteraction(true)
		defer discord.RegisterResponder(ic.Token, newResponder(session, &discordgo.Message{ID: storedMessageID}))()

		if err := discord.UpdateResponsePanel(session, ic, embed, components); err != nil {
			t.Fatalf("UpdateResponsePanel returned %v", err)
		}
		if sent := requests(); len(sent) != 1 || sent[0].Method != http.MethodPatch || sent[0].Path != channelMessagePath+"/"+storedMessageID || strings.Contains(string(sent[0].RawBody), `"custom_id":"next"`) == false {
			t.Errorf("sent %v, want an edit of the stored reply with the button", sent)
		}
	})

	t.Run("a text command before its reply", func(t *testing.T) {
		session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))
		ic := replyInteraction(true)
		defer discord.RegisterResponder(ic.Token, newResponder(session, nil))()

		if err := discord.UpdateResponsePanel(session, ic, embed, components); err != nil {
			t.Fatalf("UpdateResponsePanel returned %v", err)
		}
		if sent := requests(); len(sent) != 1 || sent[0].Method != http.MethodPost || sent[0].Path != channelMessagePath || strings.Contains(string(sent[0].RawBody), `"custom_id":"next"`) == false || strings.Contains(string(sent[0].RawBody), replyingToCommand) == false {
			t.Errorf("sent %v, want the embed and button posted as a fresh reply to the command", sent)
		}
	})

	t.Run("a text command without responder", func(t *testing.T) {
		session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))

		if err := discord.UpdateResponsePanel(session, replyInteraction(true), embed, components); err == nil || err.Error() != "message responder not found" {
			t.Errorf("UpdateResponsePanel returned %v, want %q", err, "message responder not found")
		}
		if sent := requests(); len(sent) != 0 {
			t.Errorf("sent %v, want nothing", sent)
		}
	})
}

func TestGetResponseMessagePaths(t *testing.T) {
	t.Run("a slash command", func(t *testing.T) {
		session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))

		message, err := discord.GetResponseMessage(session, replyInteraction(false))
		if err != nil || message == nil || message.ID != "333" {
			t.Fatalf("GetResponseMessage = (%v, %v), want the fetched reply", message, err)
		}
		if sent := requests(); len(sent) != 1 || sent[0].Method != http.MethodGet || sent[0].Path != originalReplyPath {
			t.Errorf("sent %v, want a lookup of the original reply", sent)
		}
	})

	t.Run("a text command with a reply", func(t *testing.T) {
		session, _ := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))
		ic := replyInteraction(true)
		stored := &discordgo.Message{ID: storedMessageID}
		defer discord.RegisterResponder(ic.Token, newResponder(session, stored))()

		if message, err := discord.GetResponseMessage(session, ic); err != nil || message != stored {
			t.Errorf("GetResponseMessage = (%v, %v), want the stored reply", message, err)
		}
	})

	for name, hasResponder := range map[string]bool{"a text command before its reply": true, "a text command without responder": false} {
		t.Run(name, func(t *testing.T) {
			session, _ := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))
			ic := replyInteraction(true)
			if hasResponder == true {
				defer discord.RegisterResponder(ic.Token, newResponder(session, nil))()
			}

			if message, err := discord.GetResponseMessage(session, ic); err == nil || message != nil {
				t.Errorf("GetResponseMessage = (%v, %v), want an error", message, err)
			}
		})
	}
}

func TestRequireSameVoice(t *testing.T) {
	const (
		guildID      = "voice-check-guild"
		callerID     = "caller"
		voiceChannel = "voice-1"
	)
	errors := &messages.T(guildID).Errors

	for name, check := range map[string]struct {
		isInVoice     bool
		queueVoice    string
		wantChannel   string
		wantEmbedText string
	}{
		"a caller outside voice":                {false, "", "", errors.NotInVoiceChannel},
		"a queue without a voice channel":       {true, "", voiceChannel, ""},
		"a queue in another voice channel":      {true, "voice-2", "", errors.MustBeInBotChannel},
		"a queue in the caller's voice channel": {true, voiceChannel, voiceChannel, ""},
	} {
		t.Run(name, func(t *testing.T) {
			queuetest.SeedWithVoice(t, guildID, check.queueVoice, queuetest.Songs(callerID)...)
			var states []*discordgo.VoiceState
			if check.isInVoice == true {
				states = append(states, discordtest.VoiceState(guildID, callerID, voiceChannel, false))
			}
			session := discordtest.SessionWithGuild(t, "bot", guildID, states, nil)
			ic := &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{GuildID: guildID, Member: discordtest.Member(guildID, callerID)}}

			channel, embed := discord.RequireSameVoice(session, ic)

			if channel != check.wantChannel {
				t.Errorf("channel = %q, want %q", channel, check.wantChannel)
			}
			switch {
			case check.wantEmbedText == "" && embed != nil:
				t.Errorf("got the error %q, want none", embed.Description)
			case check.wantEmbedText != "" && (embed == nil || embed.Description != check.wantEmbedText):
				t.Errorf("got %v, want the error %q", embed, check.wantEmbedText)
			}
		})
	}
}
