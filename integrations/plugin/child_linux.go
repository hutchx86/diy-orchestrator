//go:build linux

package plugin

import (
	"os/exec"
	"syscall"
)

// setChildDeathSignal makes the kernel terminate the plugin if the
// orchestrator dies without running its shutdown path.
func setChildDeathSignal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
}
