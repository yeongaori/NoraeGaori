//go:build !windows

package priority

import (
	"os"
	"syscall"

	"noraegaori/internal/logger"
)

func Lower(process *os.Process) {
	if err := syscall.Setpriority(syscall.PRIO_PROCESS, process.Pid, 10); err != nil {
		logger.Debugf("Failed to lower the priority of process %d: %v", process.Pid, err)
	}
}
