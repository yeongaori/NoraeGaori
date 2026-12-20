package settings_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/commands/settings"
	"noraegaori/internal/discord"
	"noraegaori/internal/messages"
	"noraegaori/tests/testutil/dbtest"
	"noraegaori/tests/testutil/discordtest"
)

const (
	adminRoleID  = "role-admin"
	memberRoleID = "role-member"
)

func guildSession(t *testing.T) *discordgo.Session {
	t.Helper()

	session := discordtest.Session(t, "bot")
	err := session.State.GuildAdd(&discordgo.Guild{
		ID: checkGuildID,
		Roles: []*discordgo.Role{
			{ID: checkGuildID, Permissions: 0},
			{ID: adminRoleID, Permissions: discordgo.PermissionAdministrator},
			{ID: memberRoleID, Permissions: discordgo.PermissionSendMessages},
		},
	})
	if err != nil {
		t.Fatalf("failed to seed the guild: %v", err)
	}
	return session
}

func memberWithRoles(userID string, roles ...string) *discordgo.Member {
	return &discordgo.Member{
		GuildID: checkGuildID,
		User:    &discordgo.User{ID: userID},
		Roles:   roles,
	}
}

func componentInteraction(customID string, member *discordgo.Member, values ...string) *discordgo.InteractionCreate {
	return discordtest.ComponentInteraction(checkGuildID, customID, member, values...)
}

func TestCanEditAdminSettingsAdmin(t *testing.T) {
	session := guildSession(t)

	if discord.IsAdminMember(session, checkGuildID, memberWithRoles("boss", adminRoleID)) == false {
		t.Error("a member holding the Administrator role was refused")
	}
}

func TestCanEditAdminSettingsMember(t *testing.T) {
	session := guildSession(t)

	if discord.IsAdminMember(session, checkGuildID, memberWithRoles("regular", memberRoleID)) == true {
		t.Error("a member without the Administrator role was allowed")
	}
	if discord.IsAdminMember(session, checkGuildID, memberWithRoles("roleless")) == true {
		t.Error("a member with no roles at all was allowed")
	}
}

func TestAllowedToEditOpen(t *testing.T) {
	session := guildSession(t)

	if settings.HookAllowedToEdit(session, componentInteraction("", memberWithRoles("regular", memberRoleID)), specFor(t, "sponsorblock")) == false {
		t.Error("a plain member was refused a non-admin setting")
	}
}

func TestAllowedToEditAdminOnly(t *testing.T) {
	session := guildSession(t)

	if settings.HookAllowedToEdit(session, componentInteraction("", memberWithRoles("boss", adminRoleID)), specFor(t, "prefix")) == false {
		t.Error("an administrator was refused an admin-only setting")
	}
}

func assertSponsorBlockKept(t *testing.T, fire func()) {
	t.Helper()

	spec := specFor(t, "sponsorblock")
	if err := settings.HookApplySetting(checkGuildID, spec, settings.HookValueOn); err != nil {
		t.Fatalf("failed to seed sponsorblock: %v", err)
	}

	fire()

	after, ok := settings.HookCurrentValue(checkGuildID, spec)
	if ok == false {
		t.Fatal("could not read sponsorblock back")
	}
	if after != settings.HookValueOn {
		t.Errorf("an ignored interaction changed sponsorblock to %q", after)
	}
}

func TestPanelIgnoresMalformedIDs(t *testing.T) {
	dbtest.Setup(t)
	settings.HookRegisterPanelRoutes()

	assertSponsorBlockKept(t, func() {
		for _, id := range []string{
			settings.HookPickRoute + ":owner:" + settings.HookCategoryPlayback,
			settings.HookPickRoute + ":admin",
			settings.HookPickRoute + ":admin:nonsense",
			settings.HookPickRoute + ":member:" + settings.HookCategoryGeneral,
			settings.HookPickRoute + ":admin:" + settings.HookCategoryPlayback + ":extra",
		} {
			discord.HandleComponentRoute(nil, componentInteraction(id, nil, "sponsorblock"))
		}
		discord.HandleComponentRoute(nil, modalInteraction(settings.HookModalRoute+":admin:"+settings.HookCategoryPlayback, nil, choiceInput(settings.HookValueOff)))
	})
}

func TestPanelIgnoresBadSelections(t *testing.T) {
	dbtest.Setup(t)
	session, requests := panelActionSession(t, http.StatusOK)
	pick := pickID(settings.HookCategoryPlayback)

	assertSponsorBlockKept(t, func() {
		for _, ic := range []*discordgo.InteractionCreate{
			componentInteraction(pick, nil),
			componentInteraction(pick, nil, "no-such-setting"),
			componentInteraction(categoryID(true), nil),
			componentInteraction(categoryID(true), nil, "no-such-category"),
			componentInteraction(categoryID(false), nil, settings.HookCategoryGeneral),
			componentInteraction(modalID(settings.HookCategoryPlayback, "sponsorblock"), nil, settings.HookValueOff),
			modalInteraction(pick, nil, choiceInput("sponsorblock")),
		} {
			discord.HandleComponentRoute(session, ic)
		}
	})
	if sent := requests(); len(sent) != 0 {
		t.Errorf("sent %d replies to empty, unknown or mismatched selections, want none", len(sent))
	}
}

func TestCreateLanguageChoicesAll(t *testing.T) {
	choices := settings.CreateLanguageChoices()
	values := make([]string, 0, len(choices))
	for _, choice := range choices {
		value, _ := choice.Value.(string)
		if choice.Name != value {
			t.Errorf("choice %q is labelled %q, want its code", value, choice.Name)
		}
		values = append(values, value)
	}
	if want := messages.AvailableLocales(); slices.Equal(values, want) == false || slices.Contains(values, "ko") == false {
		t.Errorf("language choices = %v, want every locale file %v including ko", values, want)
	}
}
