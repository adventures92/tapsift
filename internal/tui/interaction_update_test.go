package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/brand"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/adventures92/tapsift/internal/simulator"
	"github.com/charmbracelet/x/ansi"
)

func TestInteractionUpdateRevokeRefreshesAndroidGrant(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ADB fixture uses a POSIX shell")
	}
	m := fixtureLiveAppActionModel(t)
	dir := t.TempDir()
	tool, calls := filepath.Join(dir, "fake-adb"), filepath.Join(dir, "calls")
	t.Setenv("TAPSIFT_INTERACTION_CALLS", calls)
	t.Setenv("TAPSIFT_INTERACTION_REVOKED", filepath.Join(dir, "revoked"))
	script := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$TAPSIFT_INTERACTION_CALLS"
case "$*" in
  '-t 7 get-serialno') printf 'fixture\n' ;;
  '-t 7 shell pm list packages --user 0 -U dev.tapsift.fixture') printf 'package:dev.tapsift.fixture uid:10123\n' ;;
  '-t 7 shell dumpsys package dev.tapsift.fixture')
    grant=true
    if [ -e "$TAPSIFT_INTERACTION_REVOKED" ]; then grant=false; fi
    printf 'Packages:\n  Package [dev.tapsift.fixture] (abc):\n    User 0: installed=true\n      runtime permissions:\n        android.permission.RECORD_AUDIO: granted=%s\n' "$grant" ;;
  '-t 7 shell pm revoke --user 0 dev.tapsift.fixture android.permission.RECORD_AUDIO')
    touch "$TAPSIFT_INTERACTION_REVOKED" ;;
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
	read := openInteractionPermission(t, m, "android.permission.RECORD_AUDIO")
	if read == nil || !m.permissionReading || m.permissionState != "unknown" {
		t.Fatal("permission selection did not start with a fresh Android grant read")
	}
	m.Update(read())
	if m.permissionState != "granted" || m.permissionReading || m.permissionControlChoices()[0].label != "current" {
		t.Fatal("verified Android grant did not mark Allow as current")
	}
	mutate := chooseInteractionRow(t, m, overlayPermissionControl, int(appRevoke))
	if mutate == nil || !m.appOpBusy || m.permissionState != "unknown" {
		t.Fatal("explicit Revoke did not start or updated the grant optimistically")
	}
	finished := mutate().(appOperationFinished)
	if finished.err != nil || finished.operation != appRevoke {
		t.Fatalf("revoke failed: %v", finished.err)
	}
	_, refresh := m.Update(finished)
	if refresh == nil || !m.permissionReading || m.permissionState != "unknown" {
		t.Fatal("revoke result did not request a fresh verification")
	}
	m.Update(refresh())
	if m.permissionState != "denied" || m.permissionReading || m.permissionControlChoices()[1].label != "current" {
		t.Fatal("verified Android grant did not mark Revoke as current")
	}
	trace, err := os.ReadFile(calls)
	verify := "-t 7 get-serialno\n-t 7 shell pm list packages --user 0 -U dev.tapsift.fixture\n"
	readArgs := "-t 7 shell dumpsys package dev.tapsift.fixture\n"
	want := verify + readArgs + verify + "-t 7 shell pm revoke --user 0 dev.tapsift.fixture android.permission.RECORD_AUDIO\n" + verify + readArgs
	if err != nil || string(trace) != want {
		t.Fatalf("unexpected scoped read and revoke commands: %q, %v", trace, err)
	}
}

func TestInteractionUpdateSimulatorPermissionStaysUnknownAndRejectsStaleBinding(t *testing.T) {
	m := fixtureLiveAppActionModel(t)
	m.activeTargetID = "ios:" + testSimulatorUDID
	m.device.Serial, m.device.State = testSimulatorUDID, "booted"
	m.options.XcrunPath = filepath.Join(t.TempDir(), "never-run-xcrun")
	m.simulatorPath = "/Fixture.app/Fixture"
	m.simulatorApps = map[string]simulator.App{m.app.Name: {BundleID: m.app.Name, ProcessPath: m.simulatorPath}}
	if cmd := openInteractionPermission(t, m, "microphone"); cmd != nil || m.permissionReading || m.permissionState != "unknown" {
		t.Fatal("Simulator permission panel attempted a status lookup")
	}
	choices := m.choices()
	if len(choices) != 2 || choices[0].index != int(appGrant) || choices[1].index != int(appRevoke) ||
		choices[0].label != "" || choices[1].label != "" {
		t.Fatal("Simulator permission panel did not offer explicit Allow and Revoke without a current label")
	}
	request := m.appOpRequest
	m.simulatorPath = "/OtherInstallation.app/Fixture"
	if cmd := chooseInteractionRow(t, m, overlayPermissionControl, int(appRevoke)); cmd != nil || m.appOpBusy ||
		m.appOpRequest != request || !strings.Contains(m.permissionError, "app changed") {
		t.Fatal("Revoke accepted an app binding changed after opening the permission panel")
	}
}

func TestInteractionUpdateStopIsExplicitAndBound(t *testing.T) {
	m := demoAppActionModel(t)
	generation := m.generation
	m.key(tea.KeyPressMsg{Code: 'x', Text: "x"})
	cmd := chooseInteractionRow(t, m, overlayAppActions, int(appStop))
	if cmd == nil {
		t.Fatal("Stop selected app was unavailable in demo")
	}
	result := cmd().(appOperationFinished)
	m.Update(result)
	if result.err != nil || result.operation != appStop || result.binding.app != m.app.Name ||
		!strings.Contains(m.status, "Simulated: Stopped") || m.generation != generation {
		t.Fatal("Stop did not simulate stopping only the selected app while retaining capture")
	}
	android := fixtureLiveAppActionModel(t)
	android.app.UID = nil
	android.key(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if cmd := chooseInteractionRow(t, android, overlayAppActions, int(appStop)); cmd != nil || android.appOpBusy ||
		!strings.Contains(android.status, "verified app UID") {
		t.Fatal("Stop accepted an Android package without UID verification")
	}
}

func TestInteractionUpdateMacNavigationAndInputClear(t *testing.T) {
	m := demoAppActionModel(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.visible = make([]logcat.Event, 100)
	m.cursor = 32
	ctrl := func(code rune) { m.key(tea.KeyPressMsg{Code: code, Mod: tea.ModCtrl}) }
	page := m.logRows()
	ctrl('d')
	if m.cursor != 32+page || m.follow {
		t.Fatal("Ctrl+D did not page in the log viewport")
	}
	ctrl('u')
	if m.cursor != 32 {
		t.Fatal("Ctrl+U did not reverse log paging")
	}
	m.key(tea.KeyPressMsg{Code: 'x', Text: "x"})
	ctrl('n')
	if m.choice != 1 {
		t.Fatal("Ctrl+N did not move to the next selector row")
	}
	ctrl('p')
	if m.choice != 0 {
		t.Fatal("Ctrl+P did not move to the previous selector row")
	}
	for _, dialog := range []overlay{overlayAppReset, overlayThemePath, overlaySave, overlaySearch} {
		if dialog == overlaySave {
			m.setSaveDialog(pendingSave{kind: saveLogs})
		} else {
			m.open(dialog)
		}
		m.Update(tea.PasteMsg{Content: "synthetic draft"})
		if m.input == "" {
			t.Fatalf("dialog %d did not accept an input draft", dialog)
		}
		ctrl('d')
		if m.input == "" || m.viewOverlay != dialog {
			t.Fatalf("Ctrl+D changed the text draft or dismissed dialog %d", dialog)
		}
		ctrl('u')
		if m.input != "" || m.viewOverlay != dialog {
			t.Fatalf("Ctrl+U did not clear the text draft in dialog %d", dialog)
		}
	}
}

func TestInteractionUpdateStartupRendersWhileDemoCaptureRuns(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("TAPSIFT_REDUCED_MOTION", "")
	m := newModel(t.Context(), Options{Demo: true, DemoLog: []byte("2026-11-18 12:00:00.001 8102 8124 I Network: synthetic log\n")})
	if m.Init() == nil || !m.startup.active || m.stream == nil {
		t.Fatal("startup did not schedule capture and animation together")
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Sifting logs") || !strings.Contains(view, "╔═══") || !strings.Contains(view, "Any key continues") {
		t.Fatal("startup did not render the logo dialog and dismissal guidance")
	}
	rows := strings.Split(view, "\n")
	if strings.TrimSpace(rows[0]) != "" || strings.TrimSpace(rows[len(rows)-1]) != "" {
		t.Fatalf("the workspace showed around the startup logo:\n%s", view)
	}
	m.startup.frame = brand.Frames
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, brand.Wordmark[0]) || !strings.Contains(view, brand.Tagline) {
		t.Fatalf("final startup frame lacks the landed wordmark:\n%s", view)
	}
	m.Update(tea.WindowSizeMsg{Width: 34, Height: 12})
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, brand.Wordmark[0]) || strings.Contains(view, "╔═══") {
		t.Fatalf("a small window should get the static wordmark:\n%s", view)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.startup.frame = 0
	finishDemoCapture(t, m)
	if !m.startup.active {
		t.Fatal("startup animation consumed or blocked the demo capture")
	}
	m.key(tea.KeyPressMsg{Code: 'a', Text: "a"})
	if m.startup.active || m.viewOverlay != overlayApps || strings.Contains(ansi.Strip(m.View().Content), "Any key continues") {
		t.Fatal("first shortcut did not dismiss startup and open the app picker")
	}
	if rows := strings.Split(ansi.Strip(m.View().Content), "\n"); strings.TrimSpace(rows[len(rows)-1]) == "" {
		t.Fatal("the workspace did not render after startup ended")
	}
}

func TestStartupHidesTheTabBarAndPlaysOnlyAtLaunch(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("TAPSIFT_REDUCED_MOTION", "")
	w := newTabWorkspace(t.Context(), Options{Demo: true, HistoryDir: filepath.Join(t.TempDir(), "history")})
	t.Cleanup(func() { _ = w.Close() })
	w.Init()
	w.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if !w.current().model.startup.active {
		t.Fatal("startup did not begin at launch")
	}
	view := ansi.Strip(w.View().Content)
	if strings.Contains(view, "TapSift ▾") || !strings.Contains(view, "Sifting logs") {
		t.Fatalf("the tab bar showed during the startup logo:\n%s", view)
	}
	w.current().model.startup.active = false
	if !strings.Contains(ansi.Strip(w.View().Content), "TapSift ▾") {
		t.Fatal("the tab bar did not return after startup")
	}
	w.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if len(w.tabs) != 2 || w.current().model.startup.active {
		t.Fatalf("a new tab should open without the startup logo (tabs=%d)", len(w.tabs))
	}
}

func openInteractionPermission(t *testing.T, m *model, id string) tea.Cmd {
	t.Helper()
	m.key(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if cmd := chooseInteractionRow(t, m, overlayAppActions, int(appGrant)); cmd != nil || m.viewOverlay != overlayAppPermissions {
		t.Fatal("Manage permissions did not open the chooser without a mutation")
	}
	for index, permission := range m.appPermissionChoices() {
		if permission.id == id {
			cmd := chooseInteractionRow(t, m, overlayAppPermissions, index)
			if m.viewOverlay != overlayPermissionControl {
				t.Fatal("selected permission did not open its controls")
			}
			return cmd
		}
	}
	t.Fatalf("permission %q is missing", id)
	return nil
}

func chooseInteractionRow(t *testing.T, m *model, dialog overlay, index int) tea.Cmd {
	t.Helper()
	if m.viewOverlay != dialog {
		t.Fatalf("expected dialog %d, got %d", dialog, m.viewOverlay)
	}
	for row, choice := range m.choices() {
		if choice.index == index {
			m.choice = row
			return m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
		}
	}
	t.Fatalf("dialog %d has no choice %d", dialog, index)
	return nil
}
