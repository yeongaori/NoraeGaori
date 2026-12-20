package command_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/database"
	"noraegaori/internal/discord"
	"noraegaori/internal/discord/command"
	"noraegaori/internal/guild"
	"noraegaori/internal/messages"
	"noraegaori/tests/testutil/configtest"
	"noraegaori/tests/testutil/dbtest"
	"noraegaori/tests/testutil/discordtest"
)

const (
	dispatchGuildID    = "dispatch-guild"
	dispatchAdminRole  = "dispatch-admin"
	dispatchMemberRole = "dispatch-member"
)

func registerProbeAlias(t *testing.T, alias, name string) {
	t.Helper()

	previous := command.HookAliases.Load()
	t.Cleanup(func() { command.HookAliases.Store(previous) })
	command.RegisterAlias(alias, name)
}

func dispatchSession(t *testing.T) (*discordgo.Session, func() []discordtest.Request) {
	t.Helper()

	dbtest.Setup(t)
	configtest.Setup(t)
	session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))
	err := session.State.GuildAdd(&discordgo.Guild{
		ID: dispatchGuildID,
		Roles: []*discordgo.Role{
			{ID: dispatchGuildID},
			{ID: dispatchAdminRole, Permissions: discordgo.PermissionAdministrator},
			{ID: dispatchMemberRole, Permissions: discordgo.PermissionSendMessages},
		},
	})
	if err != nil {
		t.Fatalf("failed to seed the guild: %v", err)
	}
	return session, requests
}

func textMessage(content string, roles ...string) *discordgo.MessageCreate {
	return &discordgo.MessageCreate{
		Message: &discordgo.Message{
			ID:        "111",
			ChannelID: "222",
			GuildID:   dispatchGuildID,
			Content:   content,
			Author:    &discordgo.User{ID: "author"},
			Member:    &discordgo.Member{Roles: roles},
		},
	}
}

func wantChannelReply(t *testing.T, request *discordtest.Request, want string) {
	t.Helper()

	if text := discordtest.EmbedText(discordtest.ReplyEmbed(t, request)); strings.Contains(text, want) == false {
		t.Errorf("the reply %q does not contain %q", text, want)
	}
	if got := discordtest.JSONAt(t, request.Body, "message_reference", "message_id"); got != "111" {
		t.Errorf("the reply references %v, want the command message 111", got)
	}
}

func failingHandler(*discordgo.Session, *discordgo.InteractionCreate) error {
	return errors.New("probe failed")
}

func panickingHandler(*discordgo.Session, *discordgo.InteractionCreate) error {
	var member *discordgo.Member
	return errors.New(member.Nick)
}

func TestHandleInteractionUnknown(t *testing.T) {
	session, requests := discordtest.StubAPI(t, discordtest.Status(http.StatusOK))

	command.HandleInteraction(session, &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			ID:    "1",
			Token: "token",
			Type:  discordgo.InteractionApplicationCommandAutocomplete,
			Data:  discordgo.ApplicationCommandInteractionData{Name: "no-such-command"},
		},
	})

	sent := requests()
	if len(sent) != 1 {
		t.Fatalf("sent %d requests, want one autocomplete reply", len(sent))
	}
	if got := discordtest.JSONAt(t, sent[0].Body, "type"); got != float64(discordgo.InteractionApplicationCommandAutocompleteResult) {
		t.Errorf("reply type = %v, want an autocomplete result", got)
	}
}

func TestHandleMessageIgnoresText(t *testing.T) {
	session, requests := dispatchSession(t)
	called := registerProbeCommand(t, "probe", false)
	registerProbeAlias(t, "probe", "probe")
	registerProbeAlias(t, "ghost", "ghost-command")

	fromBot := textMessage("!probe")
	fromBot.Author.Bot = true

	for _, message := range []*discordgo.MessageCreate{
		fromBot,
		textMessage("probe"),
		textMessage("!"),
		textMessage("!nope"),
		textMessage("!ghost"),
	} {
		command.HandleMessage(session, message)
	}

	if *called == true {
		t.Error("a message that is not a command ran the handler")
	}
	if sent := requests(); len(sent) != 0 {
		t.Errorf("sent %v, want no requests", sent)
	}
}

func TestHandleMessageServerPrefix(t *testing.T) {
	session, _ := dispatchSession(t)
	called := registerProbeCommand(t, "probe", false)
	registerProbeAlias(t, "probe", "probe")
	t.Cleanup(func() { guild.InvalidateCaches(dispatchGuildID) })

	if err := guild.SetPrefix(dispatchGuildID, "?"); err != nil {
		t.Fatalf("failed to set the server prefix: %v", err)
	}

	command.HandleMessage(session, textMessage("?probe"))

	if *called == false {
		t.Error("a command with the server's own prefix did not run")
	}
}

func TestHandleMessagePrefixFallback(t *testing.T) {
	session, _ := dispatchSession(t)
	called := registerProbeCommand(t, "probe", false)
	registerProbeAlias(t, "probe", "probe")
	guild.InvalidateCaches(dispatchGuildID)

	if err := database.Close(); err != nil {
		t.Fatalf("failed to close the test database: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Initialize(); err != nil {
			t.Errorf("failed to reopen the test database: %v", err)
		}
	})

	command.HandleMessage(session, textMessage("!probe"))

	if *called == false {
		t.Error("a command with the configured prefix did not run when the server prefix was unreadable")
	}
}

func TestHandleMessageRefusesMember(t *testing.T) {
	session, requests := dispatchSession(t)
	called := registerProbeCommand(t, "probeadmin", true)
	registerProbeAlias(t, "probeadmin", "probeadmin")

	command.HandleMessage(session, textMessage("!probeadmin", dispatchMemberRole))

	if *called == true {
		t.Error("an admin-only handler ran for a member without the admin role")
	}
	sent := requests()
	if len(sent) != 1 || sent[0].Method != "POST" || sent[0].Path != "/channels/222/messages" {
		t.Fatalf("sent %v, want the refusal posted to the channel", sent)
	}
	wantChannelReply(t, &sent[0], messages.T(dispatchGuildID).Errors.AdminOnly)
}

func TestHandleMessageAdminRoles(t *testing.T) {
	session, requests := dispatchSession(t)
	called := registerProbeCommand(t, "probeadmin", true)
	registerProbeAlias(t, "probeadmin", "probeadmin")

	command.HandleMessage(session, textMessage("!probeadmin", dispatchAdminRole))

	if *called == false {
		t.Error("an admin-only handler did not run for a member with the admin role")
	}
	sent := requests()
	for i := range sent {
		request := &sent[i]
		if strings.Contains(request.Path, "/members/") == true {
			t.Errorf("requested %s %s, want no member lookup", request.Method, request.Path)
		}
	}
}

func TestHandleMessageReportsFailure(t *testing.T) {
	session, requests := dispatchSession(t)
	called := registerProbe(t, "probefail", false, failingHandler)
	registerProbeAlias(t, "probefail", "probefail")

	command.HandleMessage(session, textMessage("!probefail"))

	if *called == false {
		t.Error("the failing handler did not run")
	}
	sent := requests()
	if len(sent) != 1 || sent[0].Method != "POST" || sent[0].Path != "/channels/222/messages" {
		t.Fatalf("sent %v, want the error posted to the channel", sent)
	}
	wantChannelReply(t, &sent[0], "probe failed")
}

func TestHandleMessageReportsPanic(t *testing.T) {
	session, requests := dispatchSession(t)
	called := registerProbe(t, "probepanic", false, panickingHandler)
	registerProbeAlias(t, "probepanic", "probepanic")

	command.HandleMessage(session, textMessage("!probepanic"))

	if *called == false {
		t.Error("the panicking handler did not run")
	}
	sent := requests()
	if len(sent) != 1 || sent[0].Method != "POST" || sent[0].Path != "/channels/222/messages" {
		t.Fatalf("sent %v, want the error posted to the channel", sent)
	}
	wantChannelReply(t, &sent[0], "probepanic panicked")
}

func TestHandleInteractionQuietOnReply(t *testing.T) {
	session, requests := dispatchSession(t)
	called := registerProbe(t, "probereply", false, func(s *discordgo.Session, i *discordgo.InteractionCreate) error {
		discord.RespondEmbed(s, i, &discordgo.MessageEmbed{Title: "partial"})
		return errors.New("probe failed after replying")
	})

	command.HandleInteraction(session, discordtest.SlashInteraction(dispatchGuildID, "probereply", discordtest.Member(dispatchGuildID, "plain")))

	if *called == false {
		t.Error("the handler did not run")
	}
	if sent := requests(); len(sent) != 1 {
		t.Errorf("sent %d requests, want only the handler's own reply", len(sent))
	}
}

func deferringPanicHandler(s *discordgo.Session, i *discordgo.InteractionCreate) error {
	discord.DeferResponse(s, i)
	return panickingHandler(s, i)
}

func TestHandleInteractionEditsAfterDefer(t *testing.T) {
	session, requests := dispatchSession(t)
	registerProbe(t, "probedefer", false, deferringPanicHandler)

	command.HandleInteraction(session, discordtest.SlashInteraction(dispatchGuildID, "probedefer", discordtest.Member(dispatchGuildID, "plain")))

	sent := requests()
	last := &sent[len(sent)-1]
	if last.Method != http.MethodPatch || strings.HasSuffix(last.Path, "/messages/@original") == false {
		t.Errorf("last request = %s %s, want an edit of the deferred reply", last.Method, last.Path)
	}
	if text := discordtest.EmbedText(discordtest.ReplyEmbed(t, last)); strings.Contains(text, "probedefer panicked") == false {
		t.Errorf("the reply %q does not contain %q", text, "probedefer panicked")
	}
}

func TestHandleMessageEditsAfterDefer(t *testing.T) {
	session, requests := dispatchSession(t)
	registerProbe(t, "probedefer", false, deferringPanicHandler)
	registerProbeAlias(t, "probedefer", "probedefer")

	command.HandleMessage(session, textMessage("!probedefer"))

	sent := requests()
	last := &sent[len(sent)-1]
	if last.Method != http.MethodPatch || strings.HasPrefix(last.Path, "/channels/222/messages/") == false {
		t.Errorf("last request = %s %s, want an edit of the loading message", last.Method, last.Path)
	}
	if text := discordtest.EmbedText(discordtest.ReplyEmbed(t, last)); strings.Contains(text, "probedefer panicked") == false {
		t.Errorf("the reply %q does not contain %q", text, "probedefer panicked")
	}
}

func TestHandleMessageQuietOnReply(t *testing.T) {
	session, requests := dispatchSession(t)
	called := registerProbe(t, "probereply", false, func(s *discordgo.Session, i *discordgo.InteractionCreate) error {
		discord.RespondEmbed(s, i, &discordgo.MessageEmbed{Title: "partial"})
		return errors.New("probe failed after replying")
	})
	registerProbeAlias(t, "probereply", "probereply")

	command.HandleMessage(session, textMessage("!probereply"))

	if *called == false {
		t.Error("the handler did not run")
	}
	if sent := requests(); len(sent) != 1 {
		t.Errorf("sent %d requests, want only the handler's own reply", len(sent))
	}
}
