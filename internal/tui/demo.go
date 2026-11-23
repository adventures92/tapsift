package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/devices"
	"github.com/adventures92/tapsift/internal/logcat"
)

const demoPrimaryApp = "dev.tapsift.demo"

type demoApp struct {
	name    string
	uid     uint32
	pid     int
	tag     string
	running bool
}

type demoDevice struct {
	target devices.Target
	apps   []demoApp
}

var demoDevices = []demoDevice{
	{
		target: devices.Target{ID: "demo:pixel9", Kind: devices.KindAndroidAVD, Name: "Pixel 9 Emulator", Serial: "demo-emulator-5554", Runtime: "Android 16", State: "ready", CanBoot: true},
		apps: []demoApp{
			{name: demoPrimaryApp, uid: 10101, pid: 8102, running: true},
			{name: "dev.tapsift.notes", uid: 10102, pid: 8202, tag: "Notes", running: true},
			{name: "dev.tapsift.weather", uid: 10103, pid: 8302, tag: "Weather"},
		},
	},
	{
		target: devices.Target{ID: "demo:pixel8a", Kind: devices.KindAndroidDevice, Name: "Pixel 8a USB", Serial: "demo-usb-0001", Runtime: "Android 15", State: "ready"},
		apps: []demoApp{
			{name: demoPrimaryApp, uid: 10201, pid: 9102},
			{name: "dev.tapsift.weather", uid: 10203, pid: 9302, tag: "Weather", running: true},
			{name: "dev.tapsift.reader", uid: 10204, pid: 9402, tag: "Reader", running: true},
		},
	},
	{
		target: devices.Target{ID: "demo:pixel7", Kind: devices.KindAndroidAVD, Name: "Pixel 7 Emulator", Serial: "demo-emulator-5556", Runtime: "Android 15", State: "stopped", CanBoot: true},
		apps:   []demoApp{{name: demoPrimaryApp, uid: 10301, pid: 10102, tag: "Pixel7", running: true}},
	},
	{target: devices.Target{ID: "demo:iphone16", Kind: devices.KindIOSSimulator, Name: "iPhone 16", Runtime: "iOS 26.4", State: "booted", CanBoot: true}},
	{target: devices.Target{ID: "demo:iphone15", Kind: devices.KindIOSSimulator, Name: "iPhone 15", Runtime: "iOS 26.4", State: "shutdown", CanBoot: true}},
}

func (m *model) demoInventory() ([]adb.Device, []devices.Target) {
	connected := make([]adb.Device, 0, len(demoDevices))
	targets := make([]devices.Target, 0, len(demoDevices))
	for _, device := range demoDevices {
		target := device.target
		if m.demoBooted[target.ID] {
			if target.Kind == devices.KindIOSSimulator {
				target.State = "booted"
			} else {
				target.State = "ready"
			}
		}
		targets = append(targets, target)
		if target.Kind != devices.KindIOSSimulator && activeDevice(target) {
			connected = append(connected, demoADBDevice(target))
		}
	}
	return connected, targets
}

func demoADBDevice(target devices.Target) adb.Device {
	return adb.Device{Serial: target.Serial, State: target.State, Model: target.Name}
}

func demoApps(targetID string) ([]adb.Package, map[uint32]struct{}) {
	observed := make(map[uint32]struct{})
	var packages []adb.Package
	for _, device := range demoDevices {
		if device.target.ID != targetID {
			continue
		}
		for _, app := range device.apps {
			uid := app.uid
			packages = append(packages, adb.Package{Name: app.name, UID: &uid})
			if app.running {
				observed[uid] = struct{}{}
			}
		}
		break
	}
	return packages, observed
}

func (m *model) initDemo() tea.Cmd {
	m.devices, m.targets = m.demoInventory()
	if m.options.App == "" {
		m.options.App = demoPrimaryApp
	}
	return m.selectDemoTarget(m.targets[0].ID, true)
}

func (m *model) selectDemoTarget(id string, initial bool) tea.Cmd {
	for _, simulated := range demoDevices {
		if simulated.target.ID != id {
			continue
		}
		target := simulated.target
		if !activeDevice(target) && target.CanBoot {
			if m.demoBooted == nil {
				m.demoBooted = make(map[string]bool)
			}
			m.demoBooted[id] = true
			m.devices, m.targets = m.demoInventory()
		}
		if target.Kind == devices.KindIOSSimulator {
			m.problem = ""
			m.status = target.Name + " is booted (simulated)."
			m.focusDeviceID(id, m.choice)
			return nil
		}
		if m.replaying || m.activeTargetID != id {
			m.resetCapture()
			m.app = adb.Package{}
			m.apps = nil
			m.appView = appsAll
			m.resetActivity()
		}
		m.replaying = false
		m.replayMetadata = nil
		target.State = "ready"
		m.device = demoADBDevice(target)
		m.source = "DEMO"
		m.activeTargetID = id
		m.config.SelectedTarget = id
		m.problem = ""
		if initial {
			return m.discoverApps(true)
		}
		return m.openAppPicker()
	}
	m.problem = "Choose a simulated demo device."
	return nil
}

func (m *model) startDemoCapture(app adb.Package) tea.Cmd {
	var simulated demoApp
	for _, device := range demoDevices {
		if device.target.ID != m.activeTargetID {
			continue
		}
		for _, candidate := range device.apps {
			if candidate.name == app.Name && candidate.uid == *app.UID {
				simulated = candidate
				break
			}
		}
		break
	}
	fixture := m.options.DemoLog
	return m.startCapture(func(_ context.Context, emit func(logcat.Event) error) error {
		if len(fixture) == 0 || simulated.name == "" {
			return errors.New("simulated log fixture is unavailable")
		}
		return logcat.Read(bytes.NewReader(fixture), func(event logcat.Event) error {
			if event.Priority != "" {
				event.TID = simulated.pid + max(0, event.TID-event.PID)
				event.PID = simulated.pid
				if simulated.tag != "" {
					event.Tag = simulated.tag + "." + event.Tag
					event.Message = strings.ReplaceAll(event.Message, "example.catalog", simulated.name)
				}
				event.Raw = fmt.Sprintf("%s %5d %5d %s %s: %s", event.Timestamp, event.PID, event.TID, event.Priority, event.Tag, event.Message)
			}
			return emit(event)
		})
	})
}
