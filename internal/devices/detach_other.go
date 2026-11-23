//go:build !darwin && !linux

package devices

import (
	"errors"
	"os/exec"
)

func detachEmulator(_ *exec.Cmd) error {
	return errors.New("starting Android emulators requires macOS or Linux")
}
