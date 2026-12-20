package discord_test

import (
	"slices"
	"testing"

	"github.com/bwmarrin/discordgo"
	"noraegaori/internal/discord"
)

type fakeCommand struct {
	Name    string
	Options []*discordgo.ApplicationCommandOption
}

type optionParseCase struct {
	name          string
	cmd           *fakeCommand
	args          []string
	expectedCount int
	expectedName  string
	expectedValue interface{}
}

func TestParseCommandOptions(t *testing.T) {
	testCases := slices.Concat(
		stringOptionCases(),
		integerOptionCases(),
		booleanOptionCases(),
		channelOptionCases(),
		mixedOptionCases(),
	)

	for i := range testCases {
		tc := &testCases[i]
		t.Run(tc.name, func(t *testing.T) {
			options := discord.HookParseCommandOptions(tc.cmd.Options, tc.args)

			if len(options) != tc.expectedCount {
				t.Errorf("Expected %d options, got %d", tc.expectedCount, len(options))
			}

			if tc.expectedCount > 0 && tc.expectedName != "" {
				if options[0].Name != tc.expectedName {
					t.Errorf("Expected option name %s, got %s", tc.expectedName, options[0].Name)
				}

				if tc.expectedValue != nil && options[0].Value != tc.expectedValue {
					t.Errorf("Expected value %v, got %v", tc.expectedValue, options[0].Value)
				}
			}
		})
	}
}

func stringOptionCases() []optionParseCase {
	return []optionParseCase{
		{
			name: "String option - single word",
			cmd: &fakeCommand{
				Name: "test",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name: "query",
						Type: discordgo.ApplicationCommandOptionString,
					},
				},
			},
			args:          []string{"hello"},
			expectedCount: 1,
			expectedName:  "query",
			expectedValue: "hello",
		},
		{
			name: "String option - multiple words",
			cmd: &fakeCommand{
				Name: "test",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name: "query",
						Type: discordgo.ApplicationCommandOptionString,
					},
				},
			},
			args:          []string{"hello", "world", "test"},
			expectedCount: 1,
			expectedName:  "query",
			expectedValue: "hello world test",
		},
		{
			name: "String option - last option takes the rest",
			cmd: &fakeCommand{
				Name: "test",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name: "text",
						Type: discordgo.ApplicationCommandOptionString,
					},
				},
			},
			args:          []string{"hello", "world"},
			expectedCount: 1,
			expectedName:  "text",
			expectedValue: "hello world",
		},
	}
}

func integerOptionCases() []optionParseCase {
	return []optionParseCase{
		{
			name: "Integer option - valid",
			cmd: &fakeCommand{
				Name: "test",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name: "position",
						Type: discordgo.ApplicationCommandOptionInteger,
					},
				},
			},
			args:          []string{"42"},
			expectedCount: 1,
			expectedName:  "position",
			expectedValue: float64(42),
		},
		{
			name: "Integer option - invalid",
			cmd: &fakeCommand{
				Name: "test",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name: "position",
						Type: discordgo.ApplicationCommandOptionInteger,
					},
				},
			},
			args:          []string{"not_a_number"},
			expectedCount: 0,
		},
	}
}

func booleanOptionCases() []optionParseCase {
	return []optionParseCase{
		{
			name: "Boolean option - true variants",
			cmd: &fakeCommand{
				Name: "test",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name: "enabled",
						Type: discordgo.ApplicationCommandOptionBoolean,
					},
				},
			},
			args:          []string{"true"},
			expectedCount: 1,
			expectedName:  "enabled",
			expectedValue: true,
		},
		{
			name: "Boolean option - on",
			cmd: &fakeCommand{
				Name: "test",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name: "enabled",
						Type: discordgo.ApplicationCommandOptionBoolean,
					},
				},
			},
			args:          []string{"on"},
			expectedCount: 1,
			expectedName:  "enabled",
			expectedValue: true,
		},
		{
			name: "Boolean option - false",
			cmd: &fakeCommand{
				Name: "test",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name: "enabled",
						Type: discordgo.ApplicationCommandOptionBoolean,
					},
				},
			},
			args:          []string{"off"},
			expectedCount: 1,
			expectedName:  "enabled",
			expectedValue: false,
		},
	}
}

func channelOptionCases() []optionParseCase {
	return []optionParseCase{
		{
			name: "Channel option - with mention",
			cmd: &fakeCommand{
				Name: "test",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name: "channel",
						Type: discordgo.ApplicationCommandOptionChannel,
					},
				},
			},
			args:          []string{"<#123456789>"},
			expectedCount: 1,
			expectedName:  "channel",
			expectedValue: "123456789",
		},
		{
			name: "Channel option - raw ID",
			cmd: &fakeCommand{
				Name: "test",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name: "channel",
						Type: discordgo.ApplicationCommandOptionChannel,
					},
				},
			},
			args:          []string{"123456789"},
			expectedCount: 1,
			expectedName:  "channel",
			expectedValue: "123456789",
		},
	}
}

func mixedOptionCases() []optionParseCase {
	return []optionParseCase{
		{
			name: "Multiple options",
			cmd: &fakeCommand{
				Name: "test",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name: "position1",
						Type: discordgo.ApplicationCommandOptionInteger,
					},
					{
						Name: "position2",
						Type: discordgo.ApplicationCommandOptionInteger,
					},
				},
			},
			args:          []string{"1", "5"},
			expectedCount: 2,
		},
		{
			name: "No args with required option",
			cmd: &fakeCommand{
				Name: "test",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name:     "query",
						Type:     discordgo.ApplicationCommandOptionString,
						Required: true,
					},
				},
			},
			args:          []string{},
			expectedCount: 0,
		},
		{
			name: "Optional option with no args",
			cmd: &fakeCommand{
				Name: "test",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Name:     "query",
						Type:     discordgo.ApplicationCommandOptionString,
						Required: false,
					},
				},
			},
			args:          []string{},
			expectedCount: 0,
		},
	}
}

func TestCreatePseudoInteraction(t *testing.T) {
	message := &discordgo.MessageCreate{
		Message: &discordgo.Message{
			ID:        "msg123",
			ChannelID: "channel123",
			GuildID:   "guild123",
			Author: &discordgo.User{
				ID:       "user123",
				Username: "testuser",
			},
			Member: &discordgo.Member{Roles: []string{"role123"}},
		},
	}

	cmd := &fakeCommand{
		Name: "play",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Name: "query",
				Type: discordgo.ApplicationCommandOptionString,
			},
		},
	}

	args := []string{"test", "song"}

	interaction := discord.CreatePseudoInteraction(message, discord.MessageMember(nil, message), cmd.Name, cmd.Options, args)

	if interaction == nil {
		t.Fatal("Interaction should not be nil")
	}

	if interaction.GuildID != message.GuildID {
		t.Errorf("Expected GuildID %s, got %s", message.GuildID, interaction.GuildID)
	}

	if interaction.ChannelID != message.ChannelID {
		t.Errorf("Expected ChannelID %s, got %s", message.ChannelID, interaction.ChannelID)
	}

	data, ok := interaction.Data.(discordgo.ApplicationCommandInteractionData)
	if ok == false {
		t.Fatal("Interaction data should be ApplicationCommandInteractionData")
	}

	if data.Name != cmd.Name {
		t.Errorf("Expected command name %s, got %s", cmd.Name, data.Name)
	}
}

func TestMessageResponseFunctions(t *testing.T) {
	t.Skip("requires a live or mocked Discord session: MessageResponse methods call the Discord API")
	mr := &discord.MessageResponse{
		Session:   &discordgo.Session{},
		ChannelID: "channel123",
		Message:   &discordgo.Message{},
	}

	embed := &discordgo.MessageEmbed{
		Title:       "Test",
		Description: "Test Description",
	}

	defer func() {
		if r := recover(); r != nil {
			t.Errorf("MessageResponse method panicked: %v", r)
		}
	}()

	mr.SendEmbed(embed)
	mr.SendFollowUp("followup")
	mr.SendFollowUpEmbed(embed)
}

func TestIsMessageCommand(t *testing.T) {
	testCases := []struct {
		name     string
		token    string
		expected bool
	}{
		{"Message command token", "message_123_456", true},
		{"Regular token", "regular_token", false},
		{"Empty token", "", false},
		{"Message prefix only", "message_", true},
	}

	for i := range testCases {
		tc := &testCases[i]
		t.Run(tc.name, func(t *testing.T) {
			interaction := &discordgo.InteractionCreate{
				Interaction: &discordgo.Interaction{
					Token: tc.token,
				},
			}

			result := discord.IsMessageCommand(interaction)
			if result != tc.expected {
				t.Errorf("Expected %v, got %v", tc.expected, result)
			}
		})
	}
}

func TestEdgeCases(t *testing.T) {
	t.Run("Nil options", func(t *testing.T) {
		if options := discord.HookParseCommandOptions(nil, []string{"test"}); options != nil {
			t.Errorf("got %v, want no options for a command that declares none", options)
		}
	})

	t.Run("Empty args with no options", func(t *testing.T) {
		cmd := &fakeCommand{
			Name:    "test",
			Options: []*discordgo.ApplicationCommandOption{},
		}
		options := discord.HookParseCommandOptions(cmd.Options, []string{})
		if len(options) > 0 {
			t.Error("Expected nil or empty options")
		}
	})

	t.Run("Excess args", func(t *testing.T) {
		cmd := &fakeCommand{
			Name: "test",
			Options: []*discordgo.ApplicationCommandOption{
				{
					Name: "single",
					Type: discordgo.ApplicationCommandOptionInteger,
				},
			},
		}
		options := discord.HookParseCommandOptions(cmd.Options, []string{"1", "extra", "args"})
		if len(options) != 1 {
			t.Errorf("Expected 1 option, got %d", len(options))
		}
	})
}
