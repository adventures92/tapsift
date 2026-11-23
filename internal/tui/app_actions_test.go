package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/simulator"
	"github.com/charmbracelet/x/ansi"
)

func TestAppActionUIOnlyLaunchesAfterExplicitDemoAction(t *testing.T) {
	m := demoAppActionModel(t)
	previous := m.app.Name
	selectAnotherDemoApp(t, m)
	if m.app.Name == previous || m.appOpBusy || strings.Contains(m.status, "Started") || strings.Contains(m.status, "Restarted") {
		t.Fatal("selecting a demo app started an app action")
	}
	for _, action := range []struct {
		operation appOperation
		verb      string
	}{{appStart, "Started"}, {appRestart, "Restarted"}} {
		cmd := chooseAppAction(t, m, action.operation)
		if cmd == nil || !m.appOpBusy || m.viewOverlay != overlayNone {
			t.Fatalf("explicit %s action did not start", action.verb)
		}
		result := cmd().(appOperationFinished)
		m.Update(result)
		if result.err != nil || !result.binding.demo || result.binding.app != m.app.Name || result.operation != action.operation ||
			m.appOpBusy || m.status != "Simulated: "+action.verb+" "+m.app.Name {
			t.Fatalf("invalid %s simulation: %v, %q", action.verb, result.err, m.status)
		}
	}
}

func TestAppActionUIResetRequiresExactConfirmationAndUnchangedBinding(t *testing.T) {
	m := demoAppActionModel(t)
	request := m.appOpRequest
	if cmd := chooseAppAction(t, m, appReset); cmd != nil || m.viewOverlay != overlayAppReset {
		t.Fatal("Reset did not open confirmation without running a job")
	}
	m.Update(tea.PasteMsg{Content: "Reset"})
	if cmd := m.key(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || m.viewOverlay != overlayAppReset || m.appOpRequest != request || m.appOpBusy {
		t.Fatal("incorrect confirmation scheduled a reset")
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.viewOverlay != overlayNone || m.appOpRequest != request || m.appOpBusy {
		t.Fatal("cancelling confirmation scheduled a reset")
	}
	if cmd := chooseAppAction(t, m, appReset); cmd != nil || m.viewOverlay != overlayAppReset {
		t.Fatal("Reset did not reopen confirmation")
	}
	// Keep the confirmation open while the selected bundle changes.
	m.app.Name = "dev.tapsift.other-fixture"
	m.Update(tea.PasteMsg{Content: "RESET"})
	if cmd := m.key(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || m.viewOverlay != overlayNone || m.appOpRequest != request || m.appOpBusy ||
		!strings.Contains(m.problem, "app changed") {
		t.Fatal("confirmation for the old bundle was accepted")
	}
}

func TestAppActionUIUnavailableAndroidAndSimulatorChoices(t *testing.T) {
	android := fixtureLiveAppActionModel(t)
	android.app.UID = nil
	if cmd := chooseAppAction(t, android, appStart); cmd != nil || android.appOpBusy {
		t.Fatal("Android app without a verified UID was allowed to start")
	}
	for _, choice := range android.appActionChoices() {
		if !strings.Contains(choice.label, "verified app UID") {
			t.Fatalf("unavailable Android action was not labeled: %q", choice.name)
		}
	}
	ios := fixtureLiveAppActionModel(t)
	ios.activeTargetID = "ios:" + testSimulatorUDID
	ios.device.Serial = testSimulatorUDID
	ios.device.State = "booted"
	ios.options.XcrunPath = filepath.Join(t.TempDir(), "never-run-xcrun")
	ios.simulatorApps = map[string]simulator.App{ios.app.Name: {BundleID: ios.app.Name, ProcessPath: "/Fixture.app/Fixture"}}
	ios.simulatorPath = "/OldFixture.app/Fixture"
	if cmd := chooseAppAction(t, ios, appStart); cmd != nil || ios.appOpBusy ||
		!strings.Contains(ios.status, "app install changed") {
		t.Fatal("iOS Start was allowed using a stale app install")
	}
	ios.simulatorPath = ios.simulatorApps[ios.app.Name].ProcessPath
	if cmd := chooseAppAction(t, ios, appReset); cmd != nil || ios.viewOverlay != overlayAppActions || ios.appOpBusy ||
		!strings.Contains(ios.choices()[ios.choice].label, "Unavailable on iOS Simulator") {
		t.Fatal("iOS Reset was not explicitly disabled")
	}
	if cmd := chooseAppAction(t, ios, appGrant); cmd != nil || ios.viewOverlay != overlayAppPermissions {
		t.Fatal("iOS permission picker did not open")
	}
	disabled := 0
	for index, permission := range ios.appPermissionChoices() {
		if permission.label != "Camera" && permission.label != "Notifications" {
			continue
		}
		disabled++
		ios.choice = index
		if permission.unavailable == "" || permission.id != "" || ios.key(tea.KeyPressMsg{Code: tea.KeyEnter}) != nil ||
			ios.appOpBusy || ios.viewOverlay != overlayAppPermissions {
			t.Fatalf("unsupported iOS permission was available: %q", permission.label)
		}
	}
	if disabled != 2 {
		t.Fatal("Camera and Notifications were not both labeled as unavailable")
	}
}

func TestAppActionUIGrantsOnlyTheExplicitPermission(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ADB fixture uses a POSIX shell")
	}
	m := fixtureLiveAppActionModel(t)
	dir := t.TempDir()
	tool, calls := filepath.Join(dir, "fake-adb"), filepath.Join(dir, "argv")
	t.Setenv("TAPSIFT_TEST_UI_GRANT_ARGS", calls)
	t.Setenv("TAPSIFT_TEST_UI_GRANTED", filepath.Join(dir, "granted"))
	script := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$TAPSIFT_TEST_UI_GRANT_ARGS"
case "$*" in
  '-t 7 get-serialno') printf 'fixture\n' ;;
  '-t 7 shell pm list packages --user 0 -U dev.tapsift.fixture') printf 'package:dev.tapsift.fixture uid:10123\n' ;;
  '-t 7 shell dumpsys package dev.tapsift.fixture')
    grant=false
    if [ -e "$TAPSIFT_TEST_UI_GRANTED" ]; then grant=true; fi
    printf 'Packages:\n  Package [dev.tapsift.fixture] (abc):\n    User 0: installed=true\n      runtime permissions:\n        android.permission.RECORD_AUDIO: granted=%s\n' "$grant" ;;
  '-t 7 shell pm grant --user 0 dev.tapsift.fixture android.permission.RECORD_AUDIO')
    touch "$TAPSIFT_TEST_UI_GRANTED" ;;
  *) exit 17 ;;
esac
`
	if err := os.WriteFile(tool, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	client, err := adb.New(tool).WithTransportID("7")
	if err != nil {
		t.Fatal(err)
	}
	m.client = client
	if cmd := chooseAppAction(t, m, appGrant); cmd != nil || m.viewOverlay != overlayAppPermissions {
		t.Fatal("permission picker scheduled a grant without a selected row")
	}
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Fatalf("opening permission picker reached ADB: %v", err)
	}
	const selected = "android.permission.RECORD_AUDIO"
	m.choice = -1
	for index, option := range m.appPermissionChoices() {
		if option.id == selected {
			m.choice = index
			break
		}
	}
	if m.choice < 0 {
		t.Fatal("microphone permission is missing")
	}
	read := m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if read == nil || m.viewOverlay != overlayPermissionControl || !m.permissionReading || m.appOpBusy {
		t.Fatal("selecting a permission did not open controls and start a read-only state check")
	}
	m.Update(read())
	if m.permissionReading || m.permissionState != "denied" {
		t.Fatal("permission state check did not load the fresh denied grant")
	}
	verify := "-t 7 get-serialno\n-t 7 shell pm list packages --user 0 -U dev.tapsift.fixture\n"
	dump := "-t 7 shell dumpsys package dev.tapsift.fixture\n"
	got, err := os.ReadFile(calls)
	if err != nil || string(got) != verify+dump {
		t.Fatalf("selecting a permission performed more than a scoped read: %q, %v", got, err)
	}
	cmd := chooseInteractionRow(t, m, overlayPermissionControl, int(appGrant))
	if cmd == nil || m.permissionState != "unknown" {
		t.Fatal("Allow did not schedule a grant with state pending verification")
	}
	operation := cmd().(appOperationFinished)
	if operation.err != nil || operation.permission != selected || operation.operation != appGrant {
		t.Fatalf("explicit permission request failed: %v", operation.err)
	}
	_, refresh := m.Update(operation)
	if refresh == nil || !m.permissionReading || m.permissionState != "unknown" {
		t.Fatal("completed grant did not trigger a fresh read")
	}
	m.Update(refresh())
	if m.permissionReading || m.permissionState != "granted" {
		t.Fatal("fresh Android state did not confirm the grant")
	}
	got, err = os.ReadFile(calls)
	want := verify + dump + verify + "-t 7 shell pm grant --user 0 dev.tapsift.fixture " + selected + "\n" + verify + dump
	if err != nil || string(got) != want {
		t.Fatalf("permission action did not perform exactly one scoped grant: %q, %v", got, err)
	}
}

func TestAppActionUIPermissionRequiresUnchangedBinding(t *testing.T) {
	m := fixtureLiveAppActionModel(t)
	if cmd := chooseAppAction(t, m, appGrant); cmd != nil || m.viewOverlay != overlayAppPermissions {
		t.Fatal("permission picker did not open")
	}
	request := m.appOpRequest
	m.app.Name = "dev.tapsift.other-fixture"
	if cmd := m.key(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || m.viewOverlay != overlayNone ||
		m.appOpRequest != request || m.appOpBusy || !strings.Contains(m.problem, "app changed") {
		t.Fatal("permission selection for the old bundle was accepted")
	}
}

func TestAppActionUILateResultDoesNotOverwriteNewSource(t *testing.T) {
	m := demoAppActionModel(t)
	cmd := chooseAppAction(t, m, appRestart)
	if cmd == nil {
		t.Fatal("restart was not scheduled")
	}
	late := cmd().(appOperationFinished)
	selectAnotherDemoApp(t, m)
	if m.app.Name == late.binding.app || m.appOpRequest == late.request || m.appOpBusy {
		t.Fatal("source switch did not invalidate the previous request")
	}
	m.status = "new source status"
	m.Update(late)
	if m.status != "new source status" || m.appOpBusy {
		t.Fatal("late result changed the current source state")
	}
}

func TestAppActionUIFooterKeepsKeyHintsWithNotices(t *testing.T) {
	m := demoAppActionModel(t)
	quiet := ansi.Strip(m.keysLine())
	for _, key := range []string{"x ", "L ", "Ctrl+R"} {
		if !strings.Contains(quiet, key) {
			t.Fatalf("missing app action hint %q in %q", key, quiet)
		}
	}
	m.problem = "synthetic action error"
	footer := ansi.Strip(strings.Join(m.footer(), "\n"))
	if !strings.Contains(footer, m.problem) || ansi.Strip(m.keysLine()) != quiet {
		t.Fatal("action notice replaced the key hints")
	}
}

func demoAppActionModel(t *testing.T) *model {
	t.Helper()
	m := demoPreviewModel(t)
	m.ctx = t.Context()
	m.client = adb.New(filepath.Join(t.TempDir(), "never-run-adb"))
	m.options.XcrunPath = filepath.Join(t.TempDir(), "never-run-xcrun")
	prepareAppActionModel(t, m)
	return m
}

func fixtureLiveAppActionModel(t *testing.T) *model {
	t.Helper()
	m := fixtureLiveModel()
	m.ctx = t.Context()
	uid := uint32(10123)
	m.activeTargetID = "android:fixture"
	m.device = adb.Device{Serial: "fixture", State: "device", TransportID: "7"}
	m.app = adb.Package{Name: "dev.tapsift.fixture", UID: &uid}
	m.client = adb.New(filepath.Join(t.TempDir(), "never-run-adb"))
	prepareAppActionModel(t, m)
	return m
}

func prepareAppActionModel(t *testing.T, m *model) {
	t.Helper()
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
	t.Cleanup(func() {
		if err := m.finishAppOperations(); err != nil {
			t.Error(err)
		}
	})
}

func chooseAppAction(t *testing.T, m *model, operation appOperation) tea.Cmd {
	t.Helper()
	if m.viewOverlay != overlayAppActions {
		m.key(tea.KeyPressMsg{Code: 'x', Text: "x"})
	}
	return chooseInteractionRow(t, m, overlayAppActions, int(operation))
}

func selectAnotherDemoApp(t *testing.T, m *model) {
	t.Helper()
	m.key(tea.KeyPressMsg{Code: 'a', Text: "a"})
	if m.viewOverlay != overlayApps {
		t.Fatal("demo app picker did not open")
	}
	for index, choice := range m.choices() {
		if m.apps[choice.index].Name == m.app.Name {
			continue
		}
		m.choice = index
		if cmd := m.key(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd == nil {
			t.Fatal("no log capture scheduled for the new demo app")
		}
		finishDemoCapture(t, m)
		return
	}
	t.Fatal("demo fixture has no alternative app")
}
