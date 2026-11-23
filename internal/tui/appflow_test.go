package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/logcat"
)

func TestDemoSwitchesScopeAndNeverCallsHostToolsOrPreferences(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake host tool requires the POSIX shell")
	}
	const fixture = "2026-11-18 12:00:00.001 8102 8124 I Network: synthetic logs\n"
	dir := t.TempDir()
	tool := filepath.Join(dir, "tool")
	marker := filepath.Join(dir, "invoked")
	t.Setenv("TAPSIFT_TEST_MARKER", marker)
	if err := os.WriteFile(tool, []byte("#!/bin/sh\ntouch \"$TAPSIFT_TEST_MARKER\"\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newModel(ctx, Options{Demo: true, DemoLog: []byte(fixture), ADBPath: tool, EmulatorPath: tool, XcrunPath: tool})
	m.configPath = filepath.Join(dir, "preferences.json")
	m.Init()
	initial := finishDemoCapture(t, m)
	if m.source != "DEMO" || m.app.Name != demoPrimaryApp || initial.PID != 8102 || initial.TID != 8124 {
		t.Fatalf("incorrect initial demo state: %s, %s, %+v", m.source, m.app.Name, initial)
	}
	sendText(m, "a")
	if m.viewOverlay != overlayApps || m.appChoiceName() != demoPrimaryApp || m.appActivityLabel(m.app) != "running" {
		t.Fatal("demo app picker did not highlight the active running app")
	}
	_, _ = m.Update(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if m.viewOverlay != overlayDevices || len(m.choices()) != 5 || m.store.Len() != 1 {
		t.Fatal("opening device picker from app picker altered the capture")
	}
	_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.viewOverlay != overlayNone || m.store.Len() != 1 || m.store.Snapshot()[0] != initial {
		t.Fatal("cancelling device picker changed the capture")
	}
	sendText(m, "d")
	m.focusDeviceID("demo:pixel8a", 0)
	_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.viewOverlay != overlayApps || m.store.Len() != 0 || m.activeTargetID != "demo:pixel8a" || m.app.Name != "" {
		t.Fatal("choosing a different device did not transition to the scoped picker")
	}
	m.focusAppChoice(demoPrimaryApp, 0)
	_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	second := finishDemoCapture(t, m)
	if m.app.UID == nil || *m.app.UID != 10201 || second.PID != 9102 || second.TID != 9124 || m.appActivityLabel(m.app) != "not observed" {
		t.Fatalf("capture did not switch to the second device: app %+v, event %+v", m.app, second)
	}
	sendText(m, "a")
	_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.appView != appsRunning || len(m.choices()) != 2 {
		t.Fatalf("running tab included inactive app or hid running apps: %+v", m.choices())
	}
	m.focusAppChoice("dev.tapsift.weather", 0)
	_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	weather := finishDemoCapture(t, m)
	if m.app.Name != "dev.tapsift.weather" || weather.PID != 9302 || weather.Tag != "Weather.Network" || !strings.Contains(weather.Raw, "Weather.Network:") {
		t.Fatalf("incorrect app-scoped synthetic log: %+v", weather)
	}
	if m.config.IsFavorite(m.app.Name) || m.config.AppForTarget(m.activeTargetID) != m.app.Name {
		t.Fatalf("selection must remember %s without starring it: %+v", m.app.Name, m.config)
	}
	sendText(m, "a")
	m.setAppView(appsFavorites)
	if len(m.choices()) != 0 {
		t.Fatalf("app selection added an entry to Favorites: %+v", m.choices())
	}
	if m.lifecycle != nil {
		t.Fatal("demo initialized real lifecycle services")
	}
	for _, path := range []string{marker, m.configPath} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected demo write to %s: %v", path, err)
		}
	}
}

func TestFavoriteToggleKeepsFocusAndCyclesPickerViews(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	m.activeTargetID = "demo:pixel9"
	m.device = demoADBDevice(demoDevices[0].target)
	m.config.SetFavorite(demoPrimaryApp, true)
	m.openAppPicker()
	const weather = "dev.tapsift.weather"
	m.focusAppChoice(weather, 0)
	sendText(m, "F")
	if !m.config.IsFavorite(weather) || m.appChoiceName() != weather {
		t.Fatal("starring an app lost focus when favorites moved to the top")
	}
	_, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.appView != appsFavorites || len(m.choices()) != 2 || m.appChoiceName() != weather {
		t.Fatalf("favorites tab did not retain the chosen app: %+v", m.choices())
	}
	m.Update(tea.KeyPressMsg{Code: 'f', Mod: tea.ModShift})
	if m.appChoiceName() != demoPrimaryApp || m.config.IsFavorite(weather) || len(m.choices()) != 1 {
		t.Fatalf("favorites tab did not update after removal: %+v", m.choices())
	}
}

func TestActivityFailureLeavesInstalledAppsUsableAndIgnoresStaleProbe(t *testing.T) {
	m := fixtureLiveModel()
	m.device = adb.Device{Serial: "phone", State: "device"}
	m.open(overlayApps)
	m.discovery = 4
	uid := uint32(10101)
	apps := []adb.Package{{Name: "com.example.first", UID: &uid}, {Name: "com.example.shared", UID: &uid}}
	probe := m.applyApps(appsLoaded{request: 4, apps: apps})
	if probe == nil || !m.activityPending || len(m.choices()) != 2 || m.appActivityLabel(apps[0]) != "unknown" {
		t.Fatal("wait for running-state probe blocks installed app choices")
	}
	m.applyActivity(activityLoaded{request: 4, uids: map[uint32]struct{}{uid: {}}})
	if m.activityPending || m.appActivityLabel(apps[0]) != "shared UID active" {
		t.Fatal("shared UID activity was reported as package-specific")
	}
	m.applyActivity(activityLoaded{request: 4, err: errors.New("unsupported ps")})
	if len(m.choices()) != 2 || m.appActivityLabel(apps[0]) != "unknown" || m.activityProblem == "" {
		t.Fatal("failed activity probe removed or mislabeled installed apps")
	}
	m.discovery++
	m.applyActivity(activityLoaded{request: 4, uids: map[uint32]struct{}{uid: {}}})
	if m.appActivityLabel(apps[0]) != "unknown" {
		t.Fatal("stale process snapshot changed current app status")
	}
}

func finishDemoCapture(t *testing.T, m *model) logcat.Event {
	t.Helper()
	for m.stream != nil {
		msg, ok := readCapture(m.stream, m.generation)().(captured)
		if !ok {
			t.Fatal("demo capture returned without a record batch")
		}
		m.applyCapture(msg)
	}
	events := m.store.Snapshot()
	if len(events) != 1 {
		t.Fatalf("want one scoped synthetic event, got %+v", events)
	}
	return events[0]
}
