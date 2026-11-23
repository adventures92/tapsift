package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/devices"
	"github.com/adventures92/tapsift/internal/history"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/adventures92/tapsift/internal/simulator"
	"github.com/charmbracelet/x/ansi"
)

const testSimulatorUDID = "01234567-89AB-CDEF-0123-456789ABCDEF"

func simulatorFixture(t *testing.T) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake Xcode tool requires a POSIX shell")
	}
	dir := t.TempDir()
	tool := filepath.Join(dir, "xcrun")
	script := `#!/bin/sh
fixture_dir=${0%/*}
case "$1 $2" in
  'simctl listapps') cat "$fixture_dir/apps.json" ;;
  'simctl spawn') cat "$fixture_dir/logs.ndjson" ;;
  *) exit 97 ;;
esac
`
	if err := os.WriteFile(tool, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	writeSimulatorFixture(t, dir, "/Applications/Fixture.app")
	return tool, dir
}

func writeSimulatorFixture(t *testing.T, dir, bundlePath string) {
	t.Helper()
	apps, _ := json.Marshal(map[string]any{"dev.example.fixture": map[string]string{
		"CFBundleIdentifier": "dev.example.fixture", "CFBundleExecutable": "Fixture", "Path": bundlePath,
	}})
	message, _ := json.Marshal(map[string]any{
		"timestamp": "2026-11-18 10:00:00.001000+0000", "eventType": "logEvent", "messageType": "Error",
		"eventMessage": "synthetic simulator failure", "processImagePath": bundlePath + "/Fixture", "processID": 42, "threadID": 43,
		"subsystem": "dev.example.fixture", "category": "Network",
	})
	for name, content := range map[string][]byte{"apps.json": apps, "logs.ndjson": append(message, '\n')} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSimulatorSelectionCaptureHistoryAndExport(t *testing.T) {
	tool, dir := simulatorFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	m := fixtureLiveModel()
	m.ctx, m.options.XcrunPath, m.options.HistoryDir = ctx, tool, filepath.Join(dir, "history")
	m.activeTargetID, m.device = "android:phone", adb.Device{Serial: "phone"}
	m.store.Add(logcat.Event{Message: "previous Android capture"})
	target := devices.Target{ID: "ios:" + testSimulatorUDID, Kind: devices.KindIOSSimulator, Name: "Fixture iPhone", State: "ready"}
	m.targets = []devices.Target{target}
	cmd := m.applyTargetFinished(targetFinished{target: target})
	if cmd == nil || m.activeTargetID != target.ID || m.viewOverlay != overlayApps || m.store.Len() != 0 || m.lifecycleCancel != nil {
		t.Fatal("boot completion did not switch to selected Simulator apps")
	}
	m.Update(cmd())
	if len(m.apps) != 1 || m.appActivityLabel(m.apps[0]) != "activity unknown" || m.activityPending {
		t.Fatalf("incorrect Simulator app metadata: %+v %q", m.apps, m.problem)
	}
	m.setAppView(appsRunning)
	if len(m.choices()) != 0 || !strings.Contains(ansi.Strip(m.View().Content), "activity is unknown") {
		t.Fatal("unsupported running probe pretended to observe Simulator activity")
	}
	m.setAppView(appsAll)
	m.selectApp(m.apps[0])
	event := finishDemoCapture(t, m)
	if event.PID != 42 || event.Priority != logcat.Error || event.Buffer != "unified" || event.Message != "synthetic simulator failure" {
		t.Fatalf("wrong selected Simulator event: %+v", event)
	}
	meta := m.captureMetadata()
	if meta.Source != "simulator" || meta.Scope != "app_process_path" || meta.Target != target.ID || meta.UID != nil {
		t.Fatalf("incorrect Simulator capture metadata: %+v", meta)
	}
	if m.captureStatus != history.StatusInterrupted || !m.actionUnavailable(actionWake) {
		t.Fatal("Simulator live EOF or wake capability was mislabeled")
	}
	finished := m.beginRecording(m.store.Snapshot(), 0)().(recordingFinished)
	m.applyRecordingFinished(finished)
	repo, err := m.historyRepository()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := repo.Load(finished.metadata.ID)
	if err != nil || saved.Metadata.Source != "simulator" || saved.Metadata.App != "dev.example.fixture" || len(saved.Records) != 1 {
		t.Fatalf("Simulator history lost scope or records: %+v %v", saved.Metadata, err)
	}
	t.Chdir(t.TempDir())
	export := m.exportSnapshot()().(exported)
	if export.err != nil {
		t.Fatal(export.err)
	}
	data, err := os.ReadFile(export.path + ".meta.json")
	var exportedMeta exportMetadata
	if err != nil || json.Unmarshal(data, &exportedMeta) != nil || exportedMeta.Source != "simulator" || exportedMeta.Scope != "app_process_path" || exportedMeta.Target != target.ID {
		t.Fatalf("export metadata does not identify Simulator scope: %s, %v", data, err)
	}
}

func TestSimulatorRefreshRejectsStaleResponsesAndRebindsReinstalledApp(t *testing.T) {
	tool, dir := simulatorFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	m := fixtureLiveModel()
	m.ctx, m.options.XcrunPath = ctx, tool
	target := devices.Target{ID: "ios:" + testSimulatorUDID, Kind: devices.KindIOSSimulator, State: "booted"}
	m.Update(m.chooseTarget(target)())
	m.selectApp(m.apps[0])
	defer func() { m.resetCapture() }()
	originalStream, originalGeneration := m.stream, m.generation
	m.selectApp(m.apps[0])
	if m.stream != originalStream || m.generation != originalGeneration {
		t.Fatal("reselecting unchanged app unnecessarily restarted capture")
	}
	writeSimulatorFixture(t, dir, "/Applications/Reinstalled.app")
	loaded := m.discoverApps(false)().(simulatorAppsLoaded)
	m.applySimulatorApps(loaded)
	m.selectApp(m.apps[0])
	if m.stream == originalStream || m.simulatorPath != "/Applications/Reinstalled.app/Fixture" {
		t.Fatal("reinstalled bundle kept the old executable predicate")
	}
	m.discovery++
	m.applySimulatorApps(simulatorAppsLoaded{request: loaded.request, apps: []simulator.App{{BundleID: "stale"}}})
	if len(m.apps) != 1 || m.apps[0].Name != "dev.example.fixture" {
		t.Fatal("stale Simulator app response replaced the selected source")
	}
	m.open(overlayApps)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.stream == nil {
		t.Fatal("canceling Apps stopped Simulator capture")
	}
}

func TestSimulatorInitialRestoreAndUnresolvedScope(t *testing.T) {
	tool, _ := simulatorFixture(t)
	for _, explicit := range []bool{false, true} {
		m := fixtureLiveModel()
		m.options.XcrunPath = tool
		target := devices.Target{ID: "ios:" + testSimulatorUDID, Kind: devices.KindIOSSimulator, State: "booted"}
		if explicit {
			m.options.Device = strings.ToLower(target.ID)
		} else {
			m.config.SelectedTarget = target.ID
		}
		cmd := m.applyDevices(devicesLoaded{initial: true, targets: []devices.Target{target}})
		if cmd == nil || !m.isIOS() || m.device.Serial != testSimulatorUDID {
			t.Fatalf("explicit=%v: failed to restore exact Simulator", explicit)
		}
		m.Update(cmd())
		m.store.Add(logcat.Event{Message: "retained evidence"})
		m.selectApp(adb.Package{Name: "unresolved.bundle"})
		if m.stream != nil || m.store.Len() != 1 || !strings.Contains(m.problem, "Capture was not started") {
			t.Fatal("unresolved Simulator app widened scope or discarded evidence")
		}
	}
}
