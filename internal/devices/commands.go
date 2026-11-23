package devices

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

type commandOutput struct {
	buffer    bytes.Buffer
	limit     int
	truncated bool
}

func (o *commandOutput) Write(p []byte) (int, error) {
	size := min(len(p), o.limit-o.buffer.Len())
	_, _ = o.buffer.Write(p[:size])
	o.truncated = o.truncated || size < len(p)
	return len(p), nil
}

func runProbe(ctx context.Context, operation, path string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	return runCommand(ctx, operation, path, args...)
}

func runCommand(ctx context.Context, operation, path string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = time.Second
	stdout := commandOutput{limit: 1024 * 1024}
	stderr := commandOutput{limit: 1024}
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%s: executable not found (%s)", operation, cleanText(path))
		}
		diagnostic := cleanText(stderr.buffer.String())
		if diagnostic == "" {
			diagnostic = cleanText(string(stdout.buffer.Bytes()[:min(stdout.buffer.Len(), stderr.limit)]))
		}
		if diagnostic != "" {
			return "", fmt.Errorf("%s: %w (%s)", operation, err, diagnostic)
		}
		return "", fmt.Errorf("%s: %w", operation, err)
	}
	if stdout.truncated {
		return "", fmt.Errorf("%s: command output exceeded %d bytes", operation, stdout.limit)
	}
	return stdout.buffer.String(), nil
}

func cleanText(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return ' '
		}
		return r
	}, text)
	return strings.Join(strings.Fields(text), " ")
}
