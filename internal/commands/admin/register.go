package admin

import (
	"noraegaori/internal/discord/command"
	"noraegaori/internal/messages"
)

func Register(cmd func(string) messages.CommandStrings) {
	command.RegisterLocalized(cmd, &command.Command{
		Name:      "status",
		Handler:   HandleStatus,
		AdminOnly: true,
		TextOnly:  true,
	})
}
