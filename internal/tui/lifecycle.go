package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/devices"
	"github.com/adventures92/tapsift/internal/preferences"
)

func connectedState(state string) bool { return state == "device" || state == "ready" }

func restorableTarget(target devices.Target) bool {
	if target.Kind == devices.KindIOSSimulator {
		return target.State == "booted" || target.State == "ready"
	}
	if target.Serial == "" || !connectedState(target.State) {
		return false
	}
	if strings.HasPrefix(target.Serial, "emulator-") {
		return strings.HasPrefix(target.ID, "avd:") && target.TransportID != ""
	}
	return true
}

func (m *model) targetIDForSerial(serial string) string {
	for _, target := range m.targets {
		if target.Serial == serial && target.Kind != devices.KindIOSSimulator {
			return target.ID
		}
	}
	return "android:" + serial
}

func (m *model) savePreferences() {
	if !m.options.Demo && m.configPath != "" {
		if err := preferences.Save(m.configPath, m.config); err != nil {
			m.problem = "Save preferences: " + err.Error()
		}
	}
}

func (m *model) chooseTarget(target devices.Target) tea.Cmd {
	if m.options.Demo {
		return m.selectDemoTarget(target.ID, false)
	}
	if m.lifecycleCancel != nil {
		m.problem = "A target operation is already running. Esc stops waiting."
		return nil
	}
	if target.Kind == devices.KindIOSSimulator {
		if target.State == "booted" || target.State == "ready" {
			return m.selectSimulator(target, false)
		}
		if target.CanBoot || target.State == "booted" || target.State == "ready" {
			return m.runTargetAction(target.ID, false)
		}
		m.problem = "Simulator cannot boot in state " + target.State
		return nil
	}
	if target.Serial != "" && connectedState(target.State) {
		if (strings.HasPrefix(target.ID, "avd:") || strings.HasPrefix(target.Serial, "emulator-")) && target.TransportID == "" {
			m.problem = "Refresh targets: this emulator has no verified ADB transport."
			return nil
		}
		if target.TransportID != "" {
			if _, err := adb.New(m.ensureLifecycle().ADBPath()).WithTransportID(target.TransportID); err != nil {
				m.problem = "Select transport: " + err.Error()
				return nil
			}
		}
		if m.offline() {
			m.resetCapture()
			m.app = adb.Package{}
			m.apps = nil
		}
		m.replaying = false
		m.replayMetadata = nil
		m.options.File = ""
		m.options.Session = ""
		return m.selectDeviceWithID(adb.Device{Serial: target.Serial, State: target.State, Model: target.Name, TransportID: target.TransportID}, target.ID, false)
	}
	if target.CanBoot {
		return m.runTargetAction(target.ID, false)
	}
	m.problem = "Target is " + target.State + "; authorize or reconnect it before selection."
	return nil
}

type targetFinished struct {
	request uint64
	target  devices.Target
	wake    bool
	err     error
}

func (m *model) runTargetAction(id string, wake bool) tea.Cmd {
	if m.options.Demo {
		m.problem = "Device controls are unavailable for simulated targets."
		return nil
	}
	if m.lifecycleCancel != nil {
		m.problem = "A target operation is already running. Esc stops waiting."
		return nil
	}
	if id == "" {
		id = "android:" + m.device.Serial
	}
	ctx, cancel := context.WithTimeout(m.ctx, 3*time.Minute)
	m.lifecycleCancel = cancel
	m.lifecycleRequest++
	request, service, transport := m.lifecycleRequest, m.ensureLifecycle(), m.device.TransportID
	if wake && strings.HasPrefix(m.device.Serial, "emulator-") && transport == "" {
		cancel()
		m.lifecycleCancel = nil
		m.problem = "Refresh targets before waking an emulator without a verified transport."
		return nil
	}
	m.lifecycleStatus = "Waiting for selected virtual device to boot; Esc stops waiting"
	if wake {
		m.lifecycleStatus = "Waking selected Android device"
	}
	return func() tea.Msg {
		defer cancel()
		var target devices.Target
		var err error
		if wake {
			if transport != "" {
				target, err = service.WakeOnTransport(ctx, id, transport)
			} else {
				target, err = service.Wake(ctx, id)
			}
		} else {
			target, err = service.Boot(ctx, id)
		}
		return targetFinished{request, target, wake, err}
	}
}

func (m *model) applyTargetFinished(msg targetFinished) tea.Cmd {
	if msg.request != m.lifecycleRequest {
		return nil
	}
	m.lifecycleCancel = nil
	m.lifecycleStatus = ""
	if msg.err != nil {
		if errors.Is(msg.err, context.Canceled) {
			m.status = "Stopped waiting; a launched device may continue booting."
		} else {
			m.problem = "Target operation: " + msg.err.Error()
		}
		return nil
	}
	m.problem = ""
	updated := false
	for i, target := range m.targets {
		if target.ID == msg.target.ID {
			m.targets[i] = msg.target
			updated = true
		} else if msg.target.Serial != "" && target.Serial == msg.target.Serial {
			m.targets[i].Serial = ""
			m.targets[i].State = "unknown"
		}
	}
	if !updated {
		m.targets = append(m.targets, msg.target)
	}
	if msg.target.Kind == devices.KindIOSSimulator {
		return m.selectSimulator(msg.target, false)
	}
	if msg.wake {
		m.status = "Wake key sent to selected Android target; device lock state is unchanged."
		return nil
	}
	return m.chooseTarget(msg.target)
}

// Clicks select rows; a second click on the active selector row opens it.
func (m *model) click(x, y int) tea.Cmd {
	if handled, cmd := m.previewClick(x, y); handled {
		return cmd
	}
	if handled, cmd := m.modalClick(x, y); handled {
		return cmd
	}
	if handled, cmd := m.headerClick(x, y); handled {
		return cmd
	}
	if index, ok := m.logIndexAt(x, y); ok {
		m.follow, m.cursor = false, index
	}
	return nil
}

func targetLabel(target devices.Target) string {
	if target.Kind == devices.KindIOSSimulator {
		if activeDevice(target) {
			return "booted"
		}
	} else if target.State == "ready" {
		return "boot-ready"
	} else if activeDevice(target) {
		return "connected"
	}
	if target.State == "" {
		return "unknown"
	}
	return target.State
}

func (m *model) requestReconnect() tea.Cmd {
	if m.offline() || m.device.Serial == "" || m.activeTargetID == "" {
		m.problem = "Choose a live target to reconnect."
		return nil
	}
	m.options.App = m.app.Name
	return m.discoverDevicesIntent(false, m.activeTargetID)
}

func (m *model) ensureLifecycle() *devices.Service {
	if m.lifecycle == nil {
		m.lifecycle = devices.New(devices.Config{ADBPath: m.options.ADBPath, EmulatorPath: m.options.EmulatorPath, XcrunPath: m.options.XcrunPath})
	}
	return m.lifecycle
}

func (m *model) canManageDevices() bool { return m.options.File == "" }

func (m *model) openDevicePicker() tea.Cmd {
	if !m.canManageDevices() {
		return nil
	}
	m.activityPending = false
	m.open(overlayDevices)
	m.focusDeviceChoice()
	return m.discoverDevices(false)
}

func (m *model) focusDeviceChoice() {
	m.focusDeviceID(m.activeTargetID, m.choice)
}

func (m *model) cancelTargetWait() {
	if m.lifecycleCancel != nil {
		m.lifecycleCancel()
		m.lifecycleCancel = nil
		m.lifecycleRequest++
		m.lifecycleStatus = ""
	}
}
