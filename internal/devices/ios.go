package devices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var simulatorUDID = regexp.MustCompile(`^[a-fA-F0-9]{8}(?:-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}$`)

type simulator struct {
	UDID        string `json:"udid"`
	Name        string `json:"name"`
	State       string `json:"state"`
	IsAvailable *bool  `json:"isAvailable"`
}

func (s *Service) iosTargets(ctx context.Context) ([]Target, error) {
	if s.config.HostOS != "darwin" {
		return nil, errors.New("iOS simulator discovery requires macOS and Xcode")
	}
	output, err := runProbe(ctx, "list iOS simulators", s.config.XcrunPath, "simctl", "list", "devices", "available", "--json")
	if err != nil {
		return nil, err
	}
	var list struct {
		Devices map[string][]simulator `json:"devices"`
	}
	if err := json.Unmarshal([]byte(output), &list); err != nil || list.Devices == nil {
		return nil, errors.New("unexpected simctl device list")
	}
	targets := []Target{}
	seen := make(map[string]bool)
	for runtimeID, simulators := range list.Devices {
		version, ios := strings.CutPrefix(runtimeID, "com.apple.CoreSimulator.SimRuntime.iOS-")
		if !ios {
			continue
		}
		for _, device := range simulators {
			if device.IsAvailable != nil && !*device.IsAvailable {
				continue
			}
			if !simulatorUDID.MatchString(device.UDID) {
				return nil, errors.New("unexpected simulator UDID in simctl device list")
			}
			id := "ios:" + strings.ToUpper(device.UDID)
			if seen[id] {
				return nil, errors.New("duplicate simulator UDID in simctl device list")
			}
			seen[id] = true
			state := strings.ToLower(cleanText(device.State))
			targets = append(targets, Target{
				ID:      id,
				Kind:    KindIOSSimulator,
				Name:    cleanText(device.Name),
				Runtime: "iOS " + strings.ReplaceAll(cleanText(version), "-", "."),
				State:   state,
				CanBoot: state == "shutdown" || state == "booting" || state == "booted",
			})
		}
	}
	return targets, nil
}

func (s *Service) discoverIOS(ctx context.Context) Inventory {
	targets, err := s.iosTargets(ctx)
	if err == nil && len(targets) == 0 {
		err = errors.New("no available iOS simulators; install an iOS runtime and create a simulator in Xcode")
	}
	if err != nil {
		return Inventory{Issues: []Issue{{Source: "simulator", Message: err.Error()}}}
	}
	return Inventory{Targets: targets}
}

func (s *Service) bootIOS(ctx context.Context, id, udid string) (Target, error) {
	targets, err := s.iosTargets(ctx)
	if err != nil {
		return Target{}, err
	}
	for _, target := range targets {
		if target.ID != "ios:"+udid {
			continue
		}
		if !target.CanBoot {
			return Target{}, fmt.Errorf("simulator state is %s", target.State)
		}
		_, err := runCommand(ctx, "wait for iOS simulator startup", s.config.XcrunPath, "simctl", "bootstatus", udid, "-b")
		if err != nil {
			return Target{}, err
		}
		target.State = "ready"
		return target, nil
	}
	return Target{}, fmt.Errorf("simulator %s is unavailable; refresh the list and check its iOS runtime in Xcode", id)
}
