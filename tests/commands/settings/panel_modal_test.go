package settings_test

import (
	"testing"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/commands/settings"
	"noraegaori/internal/discord"
	"noraegaori/internal/messages"
	"noraegaori/tests/testutil/dbtest"
)

func TestFindModalValueShapes(t *testing.T) {
	for name, check := range map[string]struct {
		component discordgo.MessageComponent
		want      string
	}{
		"a text input in a row":       {textInput("75"), "75"},
		"a text input in a value row": {discordgo.ActionsRow{Components: []discordgo.MessageComponent{discordgo.TextInput{CustomID: settings.HookModalValueID, Value: "80"}}}, "80"},
		"a text input in a label":     {&discordgo.Label{Component: &discordgo.TextInput{CustomID: settings.HookModalValueID, Value: "?"}}, "?"},
		"a select in a label":         {choiceInput(settings.HookValueRepeatSingle), settings.HookValueRepeatSingle},
		"a select in a value label":   {discordgo.Label{Component: discordgo.SelectMenu{CustomID: settings.HookModalValueID, Values: []string{"ko"}}}, "ko"},
	} {
		value, found := settings.HookFindModalValue([]discordgo.MessageComponent{check.component})
		if found == false || value != check.want {
			t.Errorf("%s = (%q, %v), want (%q, true)", name, value, found, check.want)
		}
	}
}

func TestFindModalValueIgnores(t *testing.T) {
	for name, component := range map[string]discordgo.MessageComponent{
		"another input":   &discordgo.TextInput{CustomID: "other", Value: "75"},
		"an empty select": &discordgo.Label{Component: &discordgo.SelectMenu{CustomID: settings.HookModalValueID}},
		"an empty label":  &discordgo.Label{},
		"a button":        discordgo.Button{CustomID: settings.HookModalValueID},
	} {
		if _, found := settings.HookFindModalValue([]discordgo.MessageComponent{component}); found == true {
			t.Errorf("a value was read from %s", name)
		}
	}
}

func TestCreateSettingModalRoute(t *testing.T) {
	dbtest.Setup(t)
	seedSetting(t, "volume", "120")

	response := settings.HookCreateSettingModal(checkGuildID, settings.HookCreatePanelTarget(settings.HookPanelTargetFields{IsAdmin: true, Category: settings.HookCategoryPlayback}), specFor(t, "volume"))

	if response.Type != discordgo.InteractionResponseModal {
		t.Errorf("got response type %v, want a modal", response.Type)
	}
	if want := discord.ComponentID(settings.HookModalRoute, discord.ViewArgument(true), settings.HookCategoryPlayback, "volume"); response.Data.CustomID != want {
		t.Errorf("modal custom id is %q, want %q", response.Data.CustomID, want)
	}
	if value, found := settings.HookFindModalValue(response.Data.Components); found == false || value != "120" {
		t.Errorf("the modal is prefilled with (%q, %v), want \"120\"", value, found)
	}
}

func TestCreateSettingModalEmpty(t *testing.T) {
	dbtest.Setup(t)

	checks := []struct {
		key      string
		required bool
	}{
		{"prefix", false},
		{"volume", true},
	}
	for i := range checks {
		check := &checks[i]
		spec := specFor(t, check.key)
		response := settings.HookCreateSettingModal(checkGuildID, settings.HookCreatePanelTarget(settings.HookPanelTargetFields{IsAdmin: true, Category: *spec.HookCategory()}), spec)

		row, ok := response.Data.Components[0].(discordgo.ActionsRow)
		if ok == false {
			t.Fatalf("%s modal row is %T, want discordgo.ActionsRow", check.key, response.Data.Components[0])
		}
		input, ok := row.Components[0].(discordgo.TextInput)
		if ok == false {
			t.Fatalf("%s modal component is %T, want discordgo.TextInput", check.key, row.Components[0])
		}
		if input.Required == nil || *input.Required != check.required {
			t.Errorf("%s modal input required=%v, want %v", check.key, input.Required, check.required)
		}
	}
}

func choiceModalMenu(t *testing.T, key string) discordgo.SelectMenu {
	t.Helper()

	spec := specFor(t, key)
	response := settings.HookCreateSettingModal(checkGuildID, settings.HookCreatePanelTarget(settings.HookPanelTargetFields{IsAdmin: true, Category: *spec.HookCategory()}), spec)

	label, ok := response.Data.Components[0].(discordgo.Label)
	if ok == false {
		t.Fatalf("%s modal holds %T, want discordgo.Label", key, response.Data.Components[0])
	}
	if label.Label != settings.HookSettingLabel(checkGuildID, key) {
		t.Errorf("%s modal label is %q", key, label.Label)
	}
	menu, ok := label.Component.(discordgo.SelectMenu)
	if ok == false {
		t.Fatalf("%s modal label wraps %T, want discordgo.SelectMenu", key, label.Component)
	}
	if menu.CustomID != settings.HookModalValueID {
		t.Errorf("%s modal select has custom id %q, want %q", key, menu.CustomID, settings.HookModalValueID)
	}
	return menu
}

func TestSelectModalCurrentValue(t *testing.T) {
	dbtest.Setup(t)
	seedSetting(t, "repeat", settings.HookValueRepeatSingle)

	repeat := choiceModalMenu(t, "repeat")
	if len(repeat.Options) != len(*settings.HookRepeatValues) {
		t.Fatalf("the repeat select offers %d options, want %d", len(repeat.Options), len(*settings.HookRepeatValues))
	}
	for i, value := range *settings.HookRepeatValues {
		option := &repeat.Options[i]
		if option.Value != value || option.Label != settings.HookFormatSettingValue(checkGuildID, specFor(t, "repeat"), value) {
			t.Errorf("repeat option %d = %+v, want %q", i, *option, value)
		}
		if option.Default != (value == settings.HookValueRepeatSingle) {
			t.Errorf("repeat option %q default=%v", value, option.Default)
		}
	}

	language := choiceModalMenu(t, "language")
	if language.Options[0].Value != settings.HookDefaultChoiceValue || language.Options[0].Default == false {
		t.Errorf("the first language option is %+v, want the preselected default", language.Options[0])
	}
	for _, code := range messages.AvailableLocales() {
		found := false
		for i := range language.Options {
			found = found == true || language.Options[i].Value == code
		}
		if found == false {
			t.Errorf("locale %q is missing from the language select", code)
		}
	}
}
