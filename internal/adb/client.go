package adb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/adventures92/tapsift/internal/logcat"
)

const maxInventoryBytes = 4 << 20

var (
	errUnexpectedOutput = errors.New("unexpected adb output")
	errInventoryLimit   = errors.New("ADB inventory exceeds the 4 MiB output limit")
	ErrUIDUnsupported   = errors.New("device logcat does not support UID filtering")
	packageName         = regexp.MustCompile(`^[A-Za-z0-9_]+(?:\.[A-Za-z0-9_]+)*$`)
)

type Client struct {
	Path        string
	transportID string
}

type Device struct {
	Serial      string `json:"serial"`
	State       string `json:"state"`
	Model       string `json:"model,omitempty"`
	TransportID string `json:"transport_id,omitempty"`
}

type Package struct {
	Name string  `json:"name"`
	UID  *uint32 `json:"uid"`
}

func New(path string) Client {
	return Client{Path: path}
}

// WithTransportID binds subsequent device commands to the current ADB
// transport. A replacement connection can reuse a serial with a different ID.
func (c Client) WithTransportID(id string) (Client, error) {
	value, ok := parseTransportID(id)
	if !ok {
		return Client{}, errors.New("valid adb transport ID is required")
	}
	c.transportID = value
	return c, nil
}

func parseTransportID(id string) (string, bool) {
	if strings.ContainsFunc(id, func(r rune) bool { return r < '0' || r > '9' }) {
		return "", false
	}
	value, err := strconv.ParseUint(id, 10, 64)
	if err != nil || value == 0 {
		return "", false
	}
	return strconv.FormatUint(value, 10), true
}

func (c Client) Devices(ctx context.Context) ([]Device, error) {
	output, err := c.output(ctx, "list devices", "devices", "-l")
	if err != nil {
		return nil, err
	}
	var header bool
	devices := []Device{}
	for line := range strings.SplitSeq(string(output), "\n") {
		if strings.TrimSpace(line) == "List of devices attached" {
			header = true
			continue
		}
		fields := strings.Fields(line)
		if !header || len(fields) < 2 {
			continue
		}
		device := Device{Serial: fields[0], State: fields[1]}
		if len(fields) >= 3 && fields[1] == "no" && fields[2] == "permissions" {
			device.State = "no permissions"
		}
		for _, field := range fields[2:] {
			if model, found := strings.CutPrefix(field, "model:"); found {
				device.Model = model
			}
			if id, found := strings.CutPrefix(field, "transport_id:"); found {
				value, ok := parseTransportID(id)
				if !ok || device.TransportID != "" {
					return nil, fmt.Errorf("list devices: invalid or duplicate transport ID: %w", errUnexpectedOutput)
				}
				device.TransportID = value
			}
		}
		devices = append(devices, device)
	}
	if !header {
		return nil, fmt.Errorf("list devices: %w", errUnexpectedOutput)
	}
	return devices, nil
}

func (c Client) Packages(ctx context.Context, serial string) ([]Package, error) {
	if err := validateSerial(serial); err != nil {
		return nil, err
	}
	// Without a user Android can report a comma-separated list of UIDs for one
	// package. Use the foreground Android user for an unambiguous selection.
	output, err := c.output(ctx, "list packages", "-s", serial, "shell", "pm", "list", "packages", "-U", "--user", "current")
	if err != nil {
		return nil, err
	}
	byName := make(map[string]*uint32)
	for line := range strings.SplitSeq(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		name, found := strings.CutPrefix(fields[0], "package:")
		if !found || !packageName.MatchString(name) {
			return nil, fmt.Errorf("list packages: %w", errUnexpectedOutput)
		}
		var uid *uint32
		if len(fields) == 2 {
			if value, found := strings.CutPrefix(fields[1], "uid:"); found {
				if number, err := strconv.ParseUint(value, 10, 31); err == nil {
					parsed := uint32(number)
					uid = &parsed
				}
			}
		}
		if previous, seen := byName[name]; seen && (previous == nil || uid == nil || *previous != *uid) {
			uid = nil
		}
		byName[name] = uid
	}
	packages := make([]Package, 0, len(byName))
	for name, uid := range byName {
		packages = append(packages, Package{Name: name, UID: uid})
	}
	sort.Slice(packages, func(i, j int) bool { return packages[i].Name < packages[j].Name })
	return packages, nil
}

// Stream reads live logcat records until the caller cancels the context or the
// device disconnects. Pass nil for uid only to explicitly request device logs.
func (c Client) Stream(ctx context.Context, serial string, uid *uint32, emit func(logcat.Event) error) error {
	return c.capture(ctx, serial, uid, emit, false)
}

// Dump reads the existing default buffers. Pass nil for uid only to explicitly
// request device logs.
func (c Client) Dump(ctx context.Context, serial string, uid *uint32, emit func(logcat.Event) error) error {
	return c.capture(ctx, serial, uid, emit, true)
}

func (c Client) capture(ctx context.Context, serial string, uid *uint32, emit func(logcat.Event) error, dump bool) error {
	if err := validateSerial(serial); err != nil {
		return err
	}
	if uid != nil && *uid > math.MaxInt32 {
		return fmt.Errorf("Android UID is out of range")
	}
	if emit == nil {
		return fmt.Errorf("log event callback is required")
	}
	args := []string{"-s", serial, "logcat", "-v", "threadtime", "-v", "year"}
	if dump {
		args = append(args, "-d")
	}
	if uid != nil {
		args = append(args, "--uid="+strconv.FormatUint(uint64(*uid), 10))
	}
	args = append(args, "*:V")
	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := c.command(childCtx, args...)
	var stderr diagnostics
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return commandError("read logcat", err, "", uid != nil)
	}
	if err := cmd.Start(); err != nil {
		return commandError("read logcat", err, "", uid != nil)
	}
	stop := context.AfterFunc(childCtx, func() { _ = stdout.Close() })
	defer stop()

	var receivedRecord bool
	read := logcat.ReadStream
	if dump {
		read = logcat.Read
	}
	readErr := read(stdout, func(event logcat.Event) error {
		if event.Priority != "" {
			receivedRecord = true
		} else if !receivedRecord {
			// Older ADB shell protocols may combine stderr and stdout or omit
			// the remote exit status. Recognize diagnostic output before logs.
			if reason := diagnosticReason(event.Raw, uid != nil); reason != nil {
				return reason
			}
		}
		return emit(event)
	})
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
		return commandError("read logcat", waitErr, stderr.String(), uid != nil)
	}
	if !receivedRecord && uid != nil {
		if reason := diagnosticReason(stderr.String(), true); reason != nil {
			return fmt.Errorf("read logcat: %w", reason)
		}
	}
	return nil
}

func validateSerial(serial string) error {
	if serial == "" || strings.HasPrefix(serial, "-") || strings.ContainsFunc(serial, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return fmt.Errorf("valid adb device serial is required")
	}
	return nil
}

func (c Client) command(ctx context.Context, args ...string) *exec.Cmd {
	path := c.Path
	if path == "" {
		path = "adb"
	}
	if c.transportID != "" && len(args) >= 2 && args[0] == "-s" {
		args = append([]string{"-t", c.transportID}, args[2:]...)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = time.Second
	return cmd
}

func (c Client) output(ctx context.Context, operation string, args ...string) ([]byte, error) {
	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stdout := inventoryOutput{cancel: cancel}
	var stderr diagnostics
	cmd := c.command(childCtx, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if stdout.exceeded {
		return nil, fmt.Errorf("%s: %w", operation, errInventoryLimit)
	}
	if err != nil {
		return nil, commandError(operation, err, stderr.String(), false)
	}
	return stdout.data.Bytes(), nil
}

type inventoryOutput struct {
	data     bytes.Buffer
	cancel   context.CancelFunc
	exceeded bool
}

func (o *inventoryOutput) Write(p []byte) (int, error) {
	if len(p) > maxInventoryBytes-o.data.Len() {
		o.exceeded = true
		o.cancel()
		return 0, errInventoryLimit
	}
	return o.data.Write(p)
}

type diagnostics struct {
	text strings.Builder
}

func (d *diagnostics) Write(p []byte) (int, error) {
	const limit = 4 * 1024
	remaining := limit - d.text.Len()
	_, _ = d.text.Write(p[:min(remaining, len(p))])
	return len(p), nil
}

func (d *diagnostics) String() string { return d.text.String() }

func commandError(operation string, err error, diagnostic string, scoped bool) error {
	if reason := diagnosticReason(diagnostic, scoped); reason != nil {
		return fmt.Errorf("%s: %w", operation, reason)
	}
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%s: adb executable not found", operation)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func diagnosticReason(diagnostic string, scoped bool) error {
	value := strings.ToLower(diagnostic)
	switch {
	case scoped && (strings.Contains(value, "unrecognized option") || strings.Contains(value, "unknown option") ||
		strings.Contains(value, "invalid option") || strings.Contains(value, "unable to parse uid")):
		return ErrUIDUnsupported
	case strings.Contains(value, "device unauthorized") || strings.Contains(value, "device is unauthorized"):
		return errors.New("device is unauthorized")
	case strings.Contains(value, "device offline") || strings.Contains(value, "device is offline"):
		return errors.New("device is offline")
	case strings.Contains(value, "transport") && strings.Contains(value, "not found"):
		return errors.New("selected adb transport is unavailable")
	case strings.Contains(value, "no devices/emulators found") || strings.Contains(value, "device not found"):
		return errors.New("device is unavailable")
	case strings.Contains(value, "permission denied"):
		return errors.New("permission denied")
	default:
		return nil
	}
}
