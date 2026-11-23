// Package simulator reads unified logs from an explicitly selected Apple Simulator.
package simulator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/adventures92/tapsift/internal/logcat"
)

const SnapshotWindow = "5m"

var udidPattern = regexp.MustCompile(`^[a-fA-F0-9]{8}(?:-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)

type Client struct {
	xcrun string
}

func New(xcrunPath string) Client {
	if xcrunPath == "" {
		xcrunPath = "xcrun"
	}
	return Client{xcrun: xcrunPath}
}

// CanonicalUDID validates an explicit simulator UUID and normalizes its case.
func CanonicalUDID(udid string) (string, error) {
	if !udidPattern.MatchString(udid) {
		return "", errors.New("a simulator UDID is required (use the ios:UDID from tapsift targets)")
	}
	return strings.ToUpper(udid), nil
}

// Stream reads live unified log messages. Pass nil only to request all processes
// on the explicitly selected Simulator.
func (c Client) Stream(ctx context.Context, udid string, app *App, emit func(logcat.Event) error) error {
	return c.capture(ctx, udid, app, emit, false)
}

// Dump reads available persisted unified log messages from the last five minutes.
// Pass nil only to request all processes on the explicitly selected Simulator.
func (c Client) Dump(ctx context.Context, udid string, app *App, emit func(logcat.Event) error) error {
	return c.capture(ctx, udid, app, emit, true)
}

func (c Client) capture(ctx context.Context, udid string, app *App, emit func(logcat.Event) error, dump bool) error {
	udid, err := CanonicalUDID(udid)
	if err != nil {
		return err
	}
	if emit == nil {
		return errors.New("log event callback is required")
	}
	args := []string{"simctl", "spawn", udid, "log"}
	if dump {
		args = append(args, "show", "--style", "ndjson", "--last", SnapshotWindow, "--info", "--debug", "--no-pager")
	} else {
		args = append(args, "stream", "--style", "ndjson", "--level", "debug")
	}
	var path string
	if app != nil {
		if !app.boundTo(udid) {
			return errors.New("app has no verified executable path for the selected simulator")
		}
		path = app.ProcessPath
		predicate, err := processPredicate(path)
		if err != nil {
			return err
		}
		args = append(args, "--predicate", predicate)
	}
	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := command(childCtx, c.xcrun, args...)
	var stderr limitedBuffer
	stderr.limit = 4096
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return toolError("capture simulator logs", err, "")
	}
	if err := cmd.Start(); err != nil {
		return toolError("capture simulator logs", err, "")
	}
	stop := context.AfterFunc(childCtx, func() { _ = stdout.Close() })
	defer stop()
	finished, readErr := readUnified(stdout, path, emit)
	if readErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if readErr != nil {
		return readErr
	}
	if waitErr != nil {
		return toolError("capture simulator logs", waitErr, stderr.String())
	}
	if dump && !finished {
		return errors.New("simulator log snapshot ended without a completion record")
	}
	return nil
}

func command(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = time.Second
	return cmd
}

func boundedOutput(ctx context.Context, operation, path string, in io.Reader, limit int, args ...string) ([]byte, error) {
	cmd := command(ctx, path, args...)
	stdout := limitedBuffer{limit: limit}
	stderr := limitedBuffer{limit: 4096}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, toolError(operation, err, stderr.String())
	}
	if stdout.overflow {
		return nil, fmt.Errorf("%s exceeds the supported output size", operation)
	}
	return stdout.buffer.Bytes(), nil
}

type limitedBuffer struct {
	buffer   bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := min(len(p), b.limit-b.buffer.Len())
	b.overflow = b.overflow || n < len(p)
	_, _ = b.buffer.Write(p[:n])
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buffer.String() }

func toolError(operation string, err error, stderr string) error {
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%s: required Xcode tool is unavailable", operation)
	}
	report := strings.ToLower(stderr)
	switch {
	case strings.Contains(report, "coresimulatorservice connection") || strings.Contains(report, "unable to locate device set"):
		return fmt.Errorf("%s: CoreSimulator service is unavailable", operation)
	case strings.Contains(report, "current state: shutdown") || strings.Contains(report, "not booted"):
		return fmt.Errorf("%s: the selected simulator must be booted", operation)
	case strings.Contains(report, "unable to find device") || strings.Contains(report, "invalid device"):
		return fmt.Errorf("%s: the selected simulator is unavailable", operation)
	case strings.Contains(report, "invalid predicate"):
		return fmt.Errorf("%s: the simulator rejected the app path predicate", operation)
	default:
		return fmt.Errorf("%s: %w", operation, err)
	}
}
