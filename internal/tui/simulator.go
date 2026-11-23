package tui

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/devices"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/adventures92/tapsift/internal/simulator"
)

func (m *model) isIOS() bool {
	return !m.offline() && strings.HasPrefix(m.activeTargetID, "ios:")
}

func (m *model) selectSimulator(target devices.Target, initial bool) tea.Cmd {
	udid, err := simulator.CanonicalUDID(strings.TrimPrefix(target.ID, "ios:"))
	if err != nil {
		m.problem = "Select simulator: " + err.Error()
		return nil
	}
	if target.State != "booted" && target.State != "ready" {
		m.problem = "Select simulator: boot the selected target first."
		return nil
	}
	if m.offline() || m.activeTargetID != "ios:"+udid {
		m.resetCapture()
		m.app, m.apps, m.simulatorApps = adb.Package{}, nil, nil
		m.appView = appsAll
		m.resetActivity()
	}
	m.replaying, m.replayMetadata = false, nil
	m.options.File, m.options.Session = "", ""
	m.device = adb.Device{Serial: udid, Model: target.Name, State: target.State}
	m.activeTargetID = "ios:" + udid
	m.config.SelectedTarget = m.activeTargetID
	m.source, m.problem = "iOS Simulator unified logs", ""
	m.savePreferences()
	if initial {
		m.open(overlayNone)
		return m.discoverSimulatorApps(true)
	}
	return m.openAppPicker()
}

type simulatorAppsLoaded struct {
	request uint64
	initial bool
	apps    []simulator.App
	err     error
}

func (m *model) discoverSimulatorApps(initial bool) tea.Cmd {
	m.discovery++
	m.loading = "Finding Simulator apps"
	ctx, client, udid, request := m.ctx, simulator.New(m.options.XcrunPath), m.device.Serial, m.discovery
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		apps, err := client.Apps(ctx, udid)
		return simulatorAppsLoaded{request, initial, apps, err}
	}
}

func (m *model) applySimulatorApps(msg simulatorAppsLoaded) tea.Cmd {
	if msg.request != m.discovery || !m.isIOS() {
		return nil
	}
	m.loading = ""
	if msg.err != nil {
		m.problem = "Simulator apps: " + msg.err.Error()
		return nil
	}
	selected := m.appChoiceName()
	m.apps = make([]adb.Package, 0, len(msg.apps))
	m.simulatorApps = make(map[string]simulator.App, len(msg.apps))
	for _, app := range msg.apps {
		m.apps = append(m.apps, adb.Package{Name: app.BundleID})
		m.simulatorApps[app.BundleID] = app
	}
	m.sortApps()
	m.resetActivity()
	m.activityProblem = "Simulator process activity is unknown; Running is unavailable."
	if msg.initial {
		name := m.options.App
		if name == "" {
			name = m.config.AppForTarget(m.activeTargetID)
		}
		if app, ok := m.simulatorApps[name]; ok && app.ProcessPath != "" {
			return m.startSimulatorApp(name, true)
		}
		m.open(overlayApps)
		if m.options.App != "" {
			m.problem = "Requested Simulator app has no available executable path: " + m.options.App
		}
	}
	if selected == "" {
		selected = m.config.AppForTarget(m.activeTargetID)
	}
	m.focusAppChoice(selected, m.choice)
	return nil
}

func (m *model) selectSimulatorApp(bundleID string) tea.Cmd {
	return m.startSimulatorApp(bundleID, false)
}

func (m *model) startSimulatorApp(bundleID string, reconnect bool) tea.Cmd {
	app, ok := m.simulatorApps[bundleID]
	if !ok || app.ProcessPath == "" {
		m.problem = "Executable path unavailable for " + bundleID + "; refresh the app list. Capture was not started."
		return nil
	}
	if !reconnect && m.app.Name == bundleID && m.simulatorPath == app.ProcessPath && m.stream != nil {
		m.open(overlayNone)
		return nil
	}
	m.resetCapture()
	m.loading, m.problem = "", ""
	m.open(overlayNone)
	m.app = adb.Package{Name: bundleID}
	m.simulatorPath = app.ProcessPath
	m.options.App = bundleID
	m.config.SelectOnTarget(m.activeTargetID, bundleID)
	m.savePreferences()
	m.status = "Starting capture"
	client, udid := simulator.New(m.options.XcrunPath), m.device.Serial
	return m.startCapture(func(ctx context.Context, emit func(logcat.Event) error) error {
		return client.Stream(ctx, udid, &app, emit)
	})
}
