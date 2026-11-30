package admin_test

import (
	"testing"

	"noraegaori/internal/commands/admin"
	"noraegaori/internal/messages"
	"noraegaori/tests/testutil/commandtest"
)

func TestRegisterAdminCommands(t *testing.T) {
	admin.Register(func(string) messages.CommandStrings { return messages.CommandStrings{} })

	commandtest.WantRegistered(t, map[string]commandtest.Registration{
		"status": {Handler: admin.HandleStatus, IsAdminOnly: true},
	})
}
