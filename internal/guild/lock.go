package guild

import "noraegaori/internal/lockmap"

var locks lockmap.Map

func AcquireLock(guildID string) func() {
	return locks.Acquire(guildID)
}
