//go:build testhooks

package commandtest

import (
	"testing"

	"noraegaori/internal/config"
)

func MakeBotAdmin(t *testing.T) {
	t.Helper()

	previousAdmins := config.HookAdminsConf.Load()
	t.Cleanup(func() {
		config.HookAdminsConf.Store(previousAdmins)
	})
	config.HookAdminsConf.Store(&config.AdminsConfig{Admins: []string{CallerID}})
}
