package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/devices"
	"github.com/adventures92/tapsift/internal/history"
	"github.com/adventures92/tapsift/internal/logcat"
)

func fixtureLiveModel() *model {
	m := newModel(context.Background(), Options{Demo: true})
	m.options = Options{}
	m.source = "Android Logcat"
	return m
}

func TestRememberedMissingTargetDoesNotChooseReplacement(t *testing.T) {
	m := fixtureLiveModel()
	m.config.SelectedTarget = "avd:Alpha"
	beta := devices.Target{ID: "avd:Beta", Kind: devices.KindAndroidAVD, Serial: "emulator-5554", State: "device"}
	cmd := m.applyDevices(devicesLoaded{initial: true, targets: []devices.Target{beta}, devices: []adb.Device{{Serial: beta.Serial, State: beta.State}}})
	if cmd != nil || m.device.Serial != "" || m.viewOverlay != overlayDevices {
		t.Fatal("missing target was replaced automatically")
	}
}

func TestUnknownEmulatorAliasCannotAutoRestoreOrReconnect(t *testing.T) {
	for _, reconnect := range []bool{false, true} {
		m := fixtureLiveModel()
		m.config.SelectedTarget = "android:emulator-5554"
		target := devices.Target{ID: m.config.SelectedTarget, Kind: devices.KindAndroidDevice, Serial: "emulator-5554", State: "device", TransportID: "2"}
		msg := devicesLoaded{initial: !reconnect, targets: []devices.Target{target}, devices: []adb.Device{{Serial: target.Serial, State: target.State, TransportID: "2"}}}
		if reconnect {
			msg.reconnect = target.ID
		}
		if cmd := m.applyDevices(msg); cmd != nil || m.device.Serial != "" {
			t.Fatal("unidentified emulator alias selected automatically")
		}
	}
}

func TestInvalidLiveHandoffPreservesReplay(t *testing.T) {
	for _, id := range []string{"avd:missing-transport", "android:emulator-5554"} {
		for _, direct := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/direct=%v", id, direct), func(t *testing.T) {
				m := fixtureLiveModel()
				m.replaying = true
				m.source = "Saved session"
				m.options.Session = "saved-id"
				m.activeTargetID = "android:original"
				m.config.SelectedTarget = m.activeTargetID
				m.store.Add(logcat.Event{Message: "keep"})
				generation := m.generation
				target := devices.Target{ID: id, Kind: devices.KindAndroidAVD, Serial: "emulator-5554", State: "device"}
				var cmd tea.Cmd
				if direct {
					cmd = m.selectDeviceWithID(adb.Device{Serial: target.Serial, State: target.State}, id, false)
				} else {
					cmd = m.chooseTarget(target)
				}
				if cmd != nil || !m.replaying || m.store.Len() != 1 || m.source != "Saved session" || m.options.Session != "saved-id" || m.generation != generation || m.activeTargetID != "android:original" || m.config.SelectedTarget != "android:original" {
					t.Fatal("unverified emulator handoff changed replay or capture identity")
				}
				if !strings.Contains(m.problem, "transport") {
					t.Fatalf("missing actionable transport error: %q", m.problem)
				}
			})
		}
	}
}

func TestBootCompletionKeepsExplicitAVDWhenSerialIsReused(t *testing.T) {
	m := fixtureLiveModel()
	m.targets = []devices.Target{{ID: "avd:Alpha", Kind: devices.KindAndroidAVD, Serial: "emulator-5554", State: "device"}, {ID: "avd:Beta", Kind: devices.KindAndroidAVD, State: "stopped"}}
	beta := devices.Target{ID: "avd:Beta", Kind: devices.KindAndroidAVD, Serial: "emulator-5554", State: "ready", TransportID: "7"}
	m.applyTargetFinished(targetFinished{target: beta})
	if m.activeTargetID != beta.ID || m.config.SelectedTarget != beta.ID {
		t.Fatalf("boot selected wrong AVD: %q", m.activeTargetID)
	}
	if m.targets[0].Serial != "" {
		t.Fatal("stale AVD still claims the recycled serial")
	}
}

func TestInvalidIOSBootIdentityPreservesCapture(t *testing.T) {
	m := fixtureLiveModel()
	m.device = adb.Device{Serial: "phone"}
	m.activeTargetID = "android:phone"
	m.store.Add(logcat.Event{Message: "retained"})
	old := devices.Target{ID: "ios:ABC", Kind: devices.KindIOSSimulator, State: "shutdown", CanBoot: true}
	m.targets = []devices.Target{old}
	ready := old
	ready.State = "ready"
	if cmd := m.applyTargetFinished(targetFinished{target: ready}); cmd != nil {
		t.Fatal("simulator boot started log capture")
	}
	if m.targets[0].State != "ready" || m.device.Serial != "phone" || m.store.Len() != 1 || m.activeTargetID != "android:phone" {
		t.Fatal("simulator operation changed Android scope or failed to update state")
	}
}

func TestOldAsyncResultsCannotReplaceNewSource(t *testing.T) {
	m := fixtureLiveModel()
	m.device = adb.Device{Serial: "phone", State: "device"}
	m.activeTargetID = "android:phone"
	_, cancel := context.WithCancel(context.Background())
	m.lifecycleCancel = cancel
	m.lifecycleRequest = 7
	m.historyRequest = 9
	m.discovery = 3
	m.resetCapture()
	m.replaying = true
	m.source = "Saved session"
	m.store.Add(logcat.Event{Message: "correct"})
	m.applyTargetFinished(targetFinished{request: 7, target: devices.Target{ID: "avd:old", Serial: "emulator-5554", State: "ready"}})
	m.applyApps(appsLoaded{request: 3, initial: true, apps: []adb.Package{{Name: "wrong"}}})
	m.applyHistoryLoaded(historyLoaded{request: 9, session: history.Session{Metadata: history.Metadata{ID: "old"}}})
	if m.source != "Saved session" || m.store.Len() != 1 || !m.replaying || m.app.Name != "" {
		t.Fatal("stale result overwrote current source")
	}
}

func TestCancelPendingHistoryIgnoresLateLoad(t *testing.T) {
	m := fixtureLiveModel()
	m.open(overlayHistory)
	m.historyRequest = 4
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.applyHistoryLoaded(historyLoaded{request: 4, session: history.Session{Metadata: history.Metadata{ID: "old"}}})
	if m.replaying || m.source != "Android Logcat" {
		t.Fatal("cancelled history load changed source")
	}
}

func TestReconnectIntentDoesNotLeakIntoOrdinaryRefresh(t *testing.T) {
	m := fixtureLiveModel()
	m.device = adb.Device{Serial: "phone", State: "device"}
	m.activeTargetID = "android:phone"
	m.app = adb.Package{Name: "com.example.current"}
	m.requestReconnect()
	oldRequest := m.discovery
	m.discoverDevices(false)
	currentRequest := m.discovery
	target := devices.Target{ID: "android:phone", Serial: "phone", Kind: devices.KindAndroidDevice, State: "device"}
	m.applyDevices(devicesLoaded{request: oldRequest, reconnect: "android:phone", targets: []devices.Target{target}})
	cmd := m.applyDevices(devicesLoaded{request: currentRequest, targets: []devices.Target{target}})
	if cmd != nil || m.loading != "" || m.options.App != "com.example.current" {
		t.Fatal("stale reconnect affected refresh")
	}
	m.applyDevices(devicesLoaded{request: currentRequest, reconnect: "avd:missing", targets: []devices.Target{target}})
	if !strings.Contains(m.problem, "Reconnect refused") {
		t.Fatal("missing original target was not refused")
	}
}

func TestMouseSelectsLogAndSelectorRows(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	m.Update(captured{events: []logcat.Event{{Message: "one"}, {Message: "two"}, {Message: "three"}}})
	logs := m.logViewport()
	m.click(logs.bounds.x, logs.bounds.y)
	if m.follow || m.cursor != 0 {
		t.Fatal("mouse did not choose log row")
	}
	m.open(overlayPalette)
	choices := m.selectorViewport()
	m.click(choices.bounds.x, choices.bounds.y+1)
	if m.choice != 1 {
		t.Fatalf("mouse chose command %d, want 1", m.choice)
	}
}

func TestUIAppLookupAndStreamStayOnSelectedTransport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fake-adb")
	script := `#!/bin/sh
case "$*" in
  '-t 7 shell pm list packages -U --user current') printf 'package:com.example.app uid:10101\n' ;;
  '-t 7 logcat -v threadtime -v year --uid=10101 *:V') printf '2026-11-18 12:00:00.000  101  102 I Marker: selected transport\n' ;;
  *) exit 17 ;;
esac
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newModel(ctx, Options{Demo: true, ADBPath: path})
	m.options.Demo = false
	target := devices.Target{ID: "avd:Alpha", Kind: devices.KindAndroidAVD, Serial: "emulator-5554", State: "device", TransportID: "7"}
	m.targets = []devices.Target{target}
	cmd := m.chooseTarget(target)
	if cmd == nil {
		t.Fatalf("target selection failed: %s", m.problem)
	}
	loaded := cmd().(appsLoaded)
	if loaded.err != nil || len(loaded.apps) != 1 {
		t.Fatalf("lookup was not transport-bound: %+v", loaded)
	}
	m.selectApp(loaded.apps[0])
	defer m.stream.cancel()
	select {
	case e := <-m.stream.items:
		if e.Message != "selected transport" {
			t.Fatalf("wrong source: %+v", e)
		}
	case <-time.After(time.Second):
		t.Fatal("bound stream did not emit")
	}
}
