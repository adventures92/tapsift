package devices

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"time"
)

type emulatorProcess struct {
	done chan struct{}
	err  error
}

func (p *emulatorProcess) exitError() error {
	select {
	case <-p.done:
		if p.err == nil {
			return errors.New("emulator exited before ADB reported the selected AVD ready")
		}
		return fmt.Errorf("emulator exited before the selected AVD was ready: %w", p.err)
	default:
		return nil
	}
}

func (s *Service) currentLaunch(name string) *emulatorProcess {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.launched[name]
}

func (s *Service) startEmulator(ctx context.Context, name string) (*emulatorProcess, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if process := s.launched[name]; process != nil {
		return process, nil
	}

	// The emulator belongs to the user after launch. A request times out or
	// cancels the readiness wait without closing an emulator that can finish
	// booting later. Discard its streams to avoid pipes owned by TapSift.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), s.config.EmulatorPath, "-avd", name)
	cmd.WaitDelay = time.Second
	if err := detachEmulator(cmd); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return nil, errors.New("Android emulator executable not found")
		}
		return nil, fmt.Errorf("start Android emulator: %w", err)
	}
	process := &emulatorProcess{done: make(chan struct{})}
	s.launched[name] = process
	go func() {
		process.err = cmd.Wait()
		close(process.done)
		s.mu.Lock()
		delete(s.launched, name)
		s.mu.Unlock()
	}()
	return process, nil
}
