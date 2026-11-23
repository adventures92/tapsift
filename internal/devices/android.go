package devices

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/adventures92/tapsift/internal/adb"
)

var emulatorSerial = regexp.MustCompile(`^emulator-[0-9]+$`)

type androidConnections struct {
	devices []adb.Device
	byAVD   map[string][]adb.Device
	unknown []string
}

func (s *Service) avds(ctx context.Context) ([]string, error) {
	output, err := runProbe(ctx, "list Android AVDs", s.config.EmulatorPath, "-list-avds")
	if err != nil {
		return nil, err
	}
	names := []string{}
	for line := range strings.SplitSeq(output, "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if !validAVD(name) {
			return nil, errors.New("unexpected AVD name from emulator -list-avds")
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

func (s *Service) connectedAndroid(ctx context.Context) ([]adb.Device, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	return s.adb.Devices(ctx)
}

func (s *Service) androidConnections(ctx context.Context) (androidConnections, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	devices, err := s.adb.Devices(ctx)
	if err != nil {
		return androidConnections{}, err
	}
	connections := androidConnections{devices: devices, byAVD: make(map[string][]adb.Device)}
	for _, device := range devices {
		if !emulatorSerial.MatchString(device.Serial) {
			continue
		}
		name, err := s.avdName(ctx, device)
		if err != nil {
			connections.unknown = append(connections.unknown, cleanText(device.Serial))
			continue
		}
		connections.byAVD[name] = append(connections.byAVD[name], device)
	}
	return connections, nil
}

func (s *Service) avdName(ctx context.Context, device adb.Device) (string, error) {
	// ADB sends emulator console requests directly to the port in the serial.
	// Confirm the listed transport still owns that serial after the query.
	output, err := runProbe(ctx, "identify running AVD", s.config.ADBPath, "-s", device.Serial, "emu", "avd", "name")
	if err != nil {
		return "", err
	}
	name, rest, _ := strings.Cut(strings.TrimSpace(output), "\n")
	name = strings.TrimSpace(name)
	rest = strings.TrimSpace(rest)
	if !validAVD(name) || name == "KO" || strings.HasPrefix(name, "KO:") || (rest != "" && rest != "OK") {
		return "", errors.New("unexpected AVD name from adb emulator console")
	}
	if device.TransportID != "" && device.State == "device" {
		serial, err := s.androidProbe(ctx, "verify AVD transport", device.Serial, device.TransportID, "get-serialno")
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(serial) != device.Serial {
			return "", errors.New("ADB transport no longer matches the emulator serial")
		}
	}
	return name, nil
}

func androidDevice(device adb.Device) Target {
	name := cleanText(strings.ReplaceAll(device.Model, "_", " "))
	if name == "" {
		name = cleanText(device.Serial)
	}
	return Target{
		ID:          "android:" + device.Serial,
		Kind:        KindAndroidDevice,
		Name:        name,
		Serial:      device.Serial,
		TransportID: device.TransportID,
		State:       cleanText(device.State),
		CanWake:     device.State == "device",
	}
}

func avdTarget(name string, device adb.Device) Target {
	target := androidDevice(device)
	target.ID = "avd:" + name
	target.Kind = KindAndroidAVD
	target.Name = cleanText(name)
	target.CanBoot = device.State == "device" || device.State == "offline"
	target.CanWake = target.CanWake && device.TransportID != ""
	return target
}

func (s *Service) discoverAndroid(ctx context.Context) Inventory {
	var connections androidConnections
	var names []string
	var adbErr, emulatorErr error
	var scans sync.WaitGroup
	scans.Go(func() { connections, adbErr = s.androidConnections(ctx) })
	scans.Go(func() { names, emulatorErr = s.avds(ctx) })
	scans.Wait()

	var inventory Inventory
	if adbErr != nil {
		inventory.Issues = append(inventory.Issues, Issue{Source: "adb", Message: adbErr.Error()})
	} else if len(connections.unknown) > 0 {
		inventory.Issues = append(inventory.Issues, Issue{
			Source:  "adb",
			Message: "could not identify running emulator serials: " + strings.Join(connections.unknown, ", "),
		})
	}
	if emulatorErr == nil && len(names) == 0 {
		emulatorErr = errors.New("no Android AVDs configured; create one with android emulator create or avdmanager")
	}
	if emulatorErr != nil {
		inventory.Issues = append(inventory.Issues, Issue{Source: "emulator", Message: emulatorErr.Error()})
	}

	matched := make(map[string]bool)
	for _, name := range names {
		instances := connections.byAVD[name]
		target := avdTarget(name, adb.Device{})
		switch {
		case len(instances) == 1:
			target = avdTarget(name, instances[0])
			matched[target.Serial] = true
		case len(instances) > 1:
			target.State = "ambiguous"
		case s.currentLaunch(name) != nil:
			target.State, target.CanBoot = "booting", true
		case adbErr != nil, len(connections.unknown) > 0:
			target.State = "unknown"
		default:
			target.State, target.CanBoot = "stopped", true
		}
		inventory.Targets = append(inventory.Targets, target)
	}
	for _, device := range connections.devices {
		if validSerial(device.Serial) && !matched[device.Serial] {
			inventory.Targets = append(inventory.Targets, androidDevice(device))
		}
	}
	return inventory
}

func (s *Service) bootAVD(ctx context.Context, name string) (Target, error) {
	names, err := s.avds(ctx)
	if err != nil {
		return Target{}, err
	}
	if !slices.Contains(names, name) {
		return Target{}, errors.New("AVD is not configured; refresh the target list")
	}

	process := s.currentLaunch(name)
	sawTarget := false
	var lastStatus string
	for {
		connections, err := s.androidConnections(ctx)
		if ctx.Err() != nil {
			return Target{}, androidBootWaitError(ctx, lastStatus)
		}
		if err != nil && process == nil && !sawTarget {
			return Target{}, err
		}
		switch matches := connections.byAVD[name]; {
		case err != nil:
			lastStatus = err.Error()
		case len(matches) > 1:
			return Target{}, errors.New("multiple running emulators use this AVD; choose a specific Android serial to capture or wake")
		case len(matches) == 1:
			sawTarget = true
			device := matches[0]
			lastStatus = "ADB state is " + cleanText(device.State)
			if device.State != "device" && device.State != "offline" {
				return Target{}, errors.New(lastStatus)
			}
			if device.State == "device" {
				if device.TransportID == "" {
					return Target{}, errors.New("ADB did not report a transport ID for the selected AVD; update Android SDK Platform Tools")
				}
				ready, err := s.androidReady(ctx, device.Serial, device.TransportID)
				lastStatus = "Android has not finished booting on " + device.Serial
				if err != nil {
					lastStatus = err.Error()
				}
				if ready {
					if observed, err := s.avdName(ctx, device); err == nil && observed == name {
						target := avdTarget(name, device)
						target.State = "ready"
						return target, nil
					}
					lastStatus = "ADB serial no longer identifies the selected AVD"
				}
			}
		case len(connections.unknown) > 0:
			lastStatus = "unable to identify running emulator serials " + strings.Join(connections.unknown, ", ")
		case process == nil && !sawTarget:
			process, err = s.startEmulator(ctx, name)
			if err != nil {
				return Target{}, err
			}
			lastStatus = "waiting for the selected AVD to appear in ADB"
		default:
			if process != nil {
				if err := process.exitError(); err != nil {
					return Target{}, err
				}
			}
			lastStatus = "waiting for the selected AVD to appear in ADB"
			if sawTarget {
				lastStatus = "waiting for the selected AVD to reconnect to ADB"
			}
		}

		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Target{}, androidBootWaitError(ctx, lastStatus)
		case <-timer.C:
		}
	}
}

func androidBootWaitError(ctx context.Context, status string) error {
	if status == "" {
		return ctx.Err()
	}
	return fmt.Errorf("%w (%s)", ctx.Err(), status)
}

func (s *Service) androidProbe(ctx context.Context, operation, serial, transportID string, args ...string) (string, error) {
	selector := []string{"-s", serial}
	if transportID != "" {
		selector = []string{"-t", transportID}
	}
	return runProbe(ctx, operation, s.config.ADBPath, append(selector, args...)...)
}

func (s *Service) androidReady(ctx context.Context, serial, transportID string) (bool, error) {
	output, err := s.androidProbe(ctx, "check Android boot readiness", serial, transportID, "shell", "getprop", "sys.boot_completed")
	return strings.TrimSpace(output) == "1", err
}

func (s *Service) wakeAndroid(ctx context.Context, kind Kind, value, transportID string) (Target, error) {
	var target Target
	if kind == KindAndroidAVD {
		connections, err := s.androidConnections(ctx)
		if err != nil {
			return Target{}, err
		}
		devices := connections.byAVD[value]
		if len(devices) != 1 {
			return Target{}, errors.New("wake requires exactly one running instance of the selected AVD")
		}
		target = avdTarget(value, devices[0])
	} else {
		devices, err := s.connectedAndroid(ctx)
		if err != nil {
			return Target{}, err
		}
		for _, device := range devices {
			if device.Serial == value {
				if target.Serial != "" {
					return Target{}, errors.New("multiple ADB connections use the selected Android serial")
				}
				target = androidDevice(device)
			}
		}
	}
	if target.Serial == "" {
		return Target{}, errors.New("selected Android target is unavailable")
	}
	if transportID != "" && target.TransportID != transportID {
		return Target{}, errors.New("the selected Android connection changed; select the target again before waking it")
	}
	if target.State != "device" {
		return Target{}, fmt.Errorf("ADB state is %s", target.State)
	}
	if kind == KindAndroidAVD && target.TransportID == "" {
		return Target{}, errors.New("ADB did not report a transport ID for the selected AVD; update Android SDK Platform Tools")
	}
	ready, err := s.androidReady(ctx, target.Serial, target.TransportID)
	if err != nil {
		return Target{}, err
	}
	if !ready {
		return Target{}, errors.New("Android has not finished booting")
	}
	if kind == KindAndroidAVD {
		if name, err := s.avdName(ctx, adb.Device{Serial: target.Serial, State: target.State, TransportID: target.TransportID}); err != nil || name != value {
			return Target{}, errors.New("ADB serial no longer identifies the selected AVD")
		}
	}
	_, err = s.androidProbe(ctx, "send Android wake key", target.Serial, target.TransportID, "shell", "input", "keyevent", "224")
	if err != nil {
		return Target{}, err
	}
	target.State = "ready"
	return target, nil
}
