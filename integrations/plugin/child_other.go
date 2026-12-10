//go:build !linux

package plugin

import "os/exec"

func setChildDeathSignal(cmd *exec.Cmd) {}
