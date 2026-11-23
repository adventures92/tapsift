// Package devices discovers local mobile targets and performs explicit lifecycle actions.
package devices

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/adventures92/tapsift/internal/adb"
)

const (
	probeTimeout = 5 * time.Second
	bootTimeout  = 3 * time.Minute
	pollInterval = time.Second
)

type Kind string

const (
	KindAndroidDevice Kind = "android-device"
	KindAndroidAVD    Kind = "android-avd"
	KindIOSSimulator  Kind = "ios-simulator"
)

type Target struct {
	ID          string `json:"id"`
	Kind        Kind   `json:"kind"`
	Name        string `json:"name"`
	Serial      string `json:"serial,omitempty"`
	TransportID string `json:"transport_id,omitempty"`
	Runtime     string `json:"runtime,omitempty"`
	State       string `json:"state"`
	CanBoot     bool   `json:"can_boot"`
	CanWake     bool   `json:"can_wake"`
}

type Issue struct {
	Source  string `json:"source"`
	Message string `json:"message"`
}

type Inventory struct {
	Targets []Target `json:"targets"`
	Issues  []Issue  `json:"issues"`
}

type Config struct {
	ADBPath      string
	EmulatorPath string
	XcrunPath    string
	HostOS       string
}

type Service struct {
	config Config
	adb    adb.Client

	mu       sync.Mutex
	launched map[string]*emulatorProcess
}

func New(config Config) *Service {
	if config.HostOS == "" {
		config.HostOS = runtime.GOOS
	}
	config.ADBPath = sdkTool(config.ADBPath, "platform-tools", "adb", config.HostOS)
	config.EmulatorPath = sdkTool(config.EmulatorPath, "emulator", "emulator", config.HostOS)
	if config.XcrunPath == "" {
		config.XcrunPath = "xcrun"
	}
	return &Service{
		config:   config,
		adb:      adb.New(config.ADBPath),
		launched: make(map[string]*emulatorProcess),
	}
}

// ADBPath returns the executable to use for capture against discovered serials.
func (s *Service) ADBPath() string {
	return s.config.ADBPath
}

func sdkTool(configured, dir, name, hostOS string) string {
	if configured != "" {
		return configured
	}
	executable := name
	if hostOS == "windows" {
		executable += ".exe"
	}
	for _, root := range []string{os.Getenv("ANDROID_HOME"), os.Getenv("ANDROID_SDK_ROOT")} {
		if path := sdkExecutable(root, dir, executable); path != "" {
			return path
		}
	}
	if path, err := exec.LookPath(executable); err == nil {
		return path
	}
	if home, err := os.UserHomeDir(); err == nil {
		var root string
		switch hostOS {
		case "darwin":
			root = filepath.Join(home, "Library", "Android", "sdk")
		case "linux":
			root = filepath.Join(home, "Android", "Sdk")
		}
		if path := sdkExecutable(root, dir, executable); path != "" {
			return path
		}
	}
	return executable
}

func sdkExecutable(root, dir, executable string) string {
	if root == "" {
		return ""
	}
	path, err := filepath.Abs(filepath.Join(root, dir, executable))
	if err != nil {
		return ""
	}
	path, _ = exec.LookPath(path)
	return path
}

func (s *Service) Discover(ctx context.Context) Inventory {
	var android, ios Inventory
	var providers sync.WaitGroup
	providers.Go(func() { android = s.discoverAndroid(ctx) })
	providers.Go(func() { ios = s.discoverIOS(ctx) })
	providers.Wait()
	inventory := Inventory{
		Targets: append(append([]Target{}, android.Targets...), ios.Targets...),
		Issues:  append(append([]Issue{}, android.Issues...), ios.Issues...),
	}
	slices.SortFunc(inventory.Targets, func(a, b Target) int {
		return strings.Compare(a.ID, b.ID)
	})
	return inventory
}

func (s *Service) Boot(ctx context.Context, id string) (Target, error) {
	ctx, cancel := context.WithTimeout(ctx, bootTimeout)
	defer cancel()
	kind, value, err := parseID(id)
	if err != nil {
		return Target{}, err
	}
	var target Target
	switch kind {
	case KindAndroidAVD:
		target, err = s.bootAVD(ctx, value)
	case KindIOSSimulator:
		target, err = s.bootIOS(ctx, id, value)
	default:
		return Target{}, errors.New("boot requires an Android AVD or iOS simulator ID")
	}
	if err != nil {
		return Target{}, fmt.Errorf("boot %s: %w", id, err)
	}
	return target, nil
}

func (s *Service) Wake(ctx context.Context, id string) (Target, error) {
	return s.wake(ctx, id, "")
}

// WakeOnTransport requires the connection already selected by a caller.
func (s *Service) WakeOnTransport(ctx context.Context, id, transportID string) (Target, error) {
	if _, err := s.adb.WithTransportID(transportID); err != nil {
		return Target{}, err
	}
	return s.wake(ctx, id, strings.TrimLeft(transportID, "0"))
}

func (s *Service) wake(ctx context.Context, id, transportID string) (Target, error) {
	kind, value, err := parseID(id)
	if err != nil {
		return Target{}, err
	}
	if kind == KindIOSSimulator {
		return Target{}, errors.New("wake requires a connected Android target")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*probeTimeout)
	defer cancel()
	target, err := s.wakeAndroid(ctx, kind, value, transportID)
	if err != nil {
		return Target{}, fmt.Errorf("wake %s: %w", id, err)
	}
	return target, nil
}

func parseID(id string) (Kind, string, error) {
	prefix, value, _ := strings.Cut(id, ":")
	switch prefix {
	case "android":
		if validSerial(value) {
			return KindAndroidDevice, value, nil
		}
	case "avd":
		if validAVD(value) {
			return KindAndroidAVD, value, nil
		}
	case "ios":
		if simulatorUDID.MatchString(value) {
			return KindIOSSimulator, strings.ToUpper(value), nil
		}
	}
	return "", "", errors.New("use an explicit target ID from the target list")
}

func validSerial(serial string) bool {
	return serial != "" && !strings.HasPrefix(serial, "-") &&
		!strings.ContainsFunc(serial, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func validAVD(name string) bool {
	return name != "" && !strings.HasPrefix(name, "-") && name != "." && name != ".." &&
		!strings.ContainsAny(name, "/\\") && !strings.ContainsFunc(name, unicode.IsControl)
}
