//go:build darwin || linux

package devices

import (
	"os/exec"
	"syscall"
)

func detachEmulator(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return nil
}
