package tui

import (
	"cmp"
	"slices"
	"strings"

	"github.com/adventures92/tapsift/internal/devices"
)

type deviceViewMode int

const (
	devicesAll deviceViewMode = iota
	devicesActive
	devicesEmulators
	devicesSimulators
	devicesFavorites
	deviceViewCount
)

var deviceViewNames = [...]string{"All", "Active", "Emulators", "Simulators", "Favorites"}
var deviceViewShortNames = [...]string{"All", "Act", "Emu", "Sim", "Fav"}

func displayedDeviceKind(target devices.Target) devices.Kind {
	if target.Kind == devices.KindAndroidDevice && strings.HasPrefix(target.Serial, "emulator-") {
		return devices.KindAndroidAVD
	}
	return target.Kind
}

func deviceGroup(kind devices.Kind) (int, string, string) {
	switch kind {
	case devices.KindAndroidAVD:
		return 1, "Android emulators", "AVD"
	case devices.KindIOSSimulator:
		return 2, "iOS simulators", "iOS"
	default:
		return 0, "Android devices", "Android"
	}
}

// An emulator serial is reusable and cannot identify an unrecognized AVD.
func favoriteTargetID(target devices.Target) string {
	if displayedDeviceKind(target) == devices.KindAndroidAVD && !strings.HasPrefix(target.ID, "avd:") && !strings.HasPrefix(target.ID, "demo:") {
		return ""
	}
	return target.ID
}

func activeDevice(target devices.Target) bool {
	if target.Kind == devices.KindIOSSimulator {
		return target.State == "booted" || target.State == "ready"
	}
	return target.Serial != "" && connectedState(target.State)
}

func (m *model) deviceCandidateCount() int {
	if len(m.targets) != 0 {
		return len(m.targets)
	}
	return len(m.devices)
}

func (m *model) deviceCandidate(index int) devices.Target {
	if len(m.targets) != 0 {
		return m.targets[index]
	}
	device := m.devices[index]
	return devices.Target{ID: "android:" + device.Serial, Kind: devices.KindAndroidDevice, Name: device.Model, Serial: device.Serial, State: device.State}
}

func (m *model) deviceVisible(target devices.Target) bool {
	switch m.deviceView {
	case devicesActive:
		return activeDevice(target)
	case devicesEmulators:
		return displayedDeviceKind(target) == devices.KindAndroidAVD
	case devicesSimulators:
		return target.Kind == devices.KindIOSSimulator
	case devicesFavorites:
		return m.config.IsTargetFavorite(favoriteTargetID(target))
	default:
		return true
	}
}

func (m *model) deviceChoices() []listChoice {
	var choices []listChoice
	for index := range m.deviceCandidateCount() {
		target := m.deviceCandidate(index)
		if !m.deviceVisible(target) {
			continue
		}
		_, group, kind := deviceGroup(displayedDeviceKind(target))
		favoriteID := favoriteTargetID(target)
		name := target.Name
		if name == "" {
			name = target.Serial
		}
		if target.Runtime != "" {
			name += " · " + target.Runtime
		}
		star := "  "
		if favoriteID != "" {
			star = "☆ "
			if m.config.IsTargetFavorite(favoriteID) {
				star = "★ "
			}
		}
		marker := "  "
		if target.ID == m.activeTargetID {
			marker = "● "
		}
		state := targetLabel(target)
		choice := listChoice{index: index, name: star + marker + name, label: state, group: group, kind: kind,
			searchTerms: target.ID + " " + target.Serial + " " + group, canFavorite: favoriteID != ""}
		choices = append(choices, choice)
	}
	slices.SortStableFunc(choices, func(a, b listChoice) int {
		left, right := m.deviceCandidate(a.index), m.deviceCandidate(b.index)
		if m.deviceView == devicesAll {
			leftGroup, _, _ := deviceGroup(displayedDeviceKind(left))
			rightGroup, _, _ := deviceGroup(displayedDeviceKind(right))
			if n := cmp.Compare(leftGroup, rightGroup); n != 0 {
				return n
			}
		}
		leftFavorite := m.config.IsTargetFavorite(favoriteTargetID(left))
		rightFavorite := m.config.IsTargetFavorite(favoriteTargetID(right))
		if leftFavorite != rightFavorite {
			if leftFavorite {
				return -1
			}
			return 1
		}
		if n := strings.Compare(strings.ToLower(left.Name), strings.ToLower(right.Name)); n != 0 {
			return n
		}
		return strings.Compare(left.ID, right.ID)
	})
	return choices
}

func (m *model) focusedDeviceID() string {
	return m.focusedDevice().ID
}

func (m *model) focusedDevice() devices.Target {
	if m.viewOverlay != overlayDevices {
		return devices.Target{}
	}
	choices := m.choices()
	if m.choice < 0 || m.choice >= len(choices) {
		return devices.Target{}
	}
	return m.deviceCandidate(choices[m.choice].index)
}

func (m *model) focusedDeviceIdentity() string {
	target := m.focusedDevice()
	if target.ID == "" {
		return ""
	}
	if target.Serial != "" && target.ID != "android:"+target.Serial {
		return target.ID + " · " + target.Serial
	}
	return target.ID
}

func (m *model) focusDeviceID(id string, fallback int) {
	if m.viewOverlay != overlayDevices {
		return
	}
	choices := m.choices()
	for index, choice := range choices {
		if id != "" && m.deviceCandidate(choice.index).ID == id {
			m.choice = index
			return
		}
	}
	m.choice = min(max(0, fallback), max(0, len(choices)-1))
}

func (m *model) setDeviceView(mode deviceViewMode) {
	if m.viewOverlay != overlayDevices || m.deviceView == mode {
		return
	}
	focus := m.focusedDeviceID()
	m.deviceView = mode
	m.focusDeviceID(focus, 0)
}

func (m *model) toggleDeviceFavorite() {
	if m.viewOverlay != overlayDevices || m.loading != "" {
		return
	}
	choices := m.choices()
	if m.choice < 0 || m.choice >= len(choices) {
		return
	}
	target := m.deviceCandidate(choices[m.choice].index)
	id := favoriteTargetID(target)
	if id == "" {
		m.problem = "This target has no stable identity to favorite."
		return
	}
	m.config.SetTargetFavorite(id, !m.config.IsTargetFavorite(id))
	m.savePreferences()
	m.focusDeviceID(target.ID, m.choice)
}
