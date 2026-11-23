package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/devices"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/charmbracelet/x/ansi"
)

func TestDevicePickerGroupsTabsAndFavorites(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	m.configPath = filepath.Join(t.TempDir(), "preferences.json")
	m.openDevicePicker()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	frame := ansi.Strip(m.View().Content)
	for _, want := range []string{"Android devices", "Android emulators", "iOS simulators", "AVD · stopped", "AVD · boot-ready", "iOS · booted", "iOS · shutdown", "F (Shift+F)"} {
		if !strings.Contains(frame, want) {
			t.Errorf("device picker lacks %q", want)
		}
	}
	for index, count := range []int{3, 2, 2, 0, 5} {
		m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		if len(m.choices()) != count {
			t.Fatalf("tab %d: got %d choices, want %d", index, len(m.choices()), count)
		}
	}
	m.focusDeviceID("demo:iphone16", 0)
	m.Update(tea.KeyPressMsg{Code: 'f', Mod: tea.ModShift})
	if !m.config.IsTargetFavorite("demo:iphone16") || m.focusedDeviceID() != "demo:iphone16" {
		t.Fatal("Shift+F moved focus to a different device after sorting")
	}
	region := m.modalLayout().tabRegion(int(devicesFavorites))
	m.click(region.x, region.y)
	if m.deviceView != devicesFavorites || len(m.choices()) != 1 || m.focusedDeviceID() != "demo:iphone16" {
		t.Fatal("click did not open the focused favorite target")
	}
	sendText(m, "f")
	if m.input != "f" || !m.config.IsTargetFavorite("demo:iphone16") {
		t.Fatal("lowercase f was consumed as a favorite shortcut")
	}
	if _, err := os.Stat(m.configPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("demo favorites wrote preferences: %v", err)
	}
}

func TestDevicePickerMouseCannotFavoriteAReusedEmulatorSerial(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	m.targets = []devices.Target{
		{ID: "android:emulator-5554", Name: "Unknown emulator", Kind: devices.KindAndroidDevice, Serial: "emulator-5554", State: "device"},
		{ID: "avd:Pixel_7", Name: "Pixel 7", Kind: devices.KindAndroidAVD, Serial: "emulator-5556", State: "device"},
	}
	m.open(overlayDevices)
	m.focusDeviceID("android:emulator-5554", 0)
	sendText(m, "F")
	if len(m.config.FavoriteTargets) != 0 {
		t.Fatal("generic emulator serial was stored as a favorite")
	}
	m.focusDeviceID("avd:Pixel_7", 0)
	layout, viewport := m.modalLayout(), m.selectorViewport()
	rows, focus := m.selectorRows(m.choices())
	star := layout.favoriteCell(viewport.bounds.y + focus - viewport.start)
	if cmd := m.click(star.x, star.y); cmd != nil || !m.config.IsTargetFavorite("avd:Pixel_7") || m.viewOverlay != overlayDevices {
		t.Fatal("clicking a device star started selection or failed to favorite")
	}
	groupRow := viewport.bounds.y - viewport.start
	if rows[0].group == "" {
		t.Fatal("missing group separator")
	}
	if cmd := m.click(star.x, groupRow); cmd != nil || m.focusedDeviceID() != "avd:Pixel_7" {
		t.Fatal("clicking a group heading selected a target")
	}
}

func TestDemoSimulatorChoiceBootsOnlyTheSyntheticTarget(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	m.activeTargetID = "demo:pixel9"
	m.Update(captured{events: []logcat.Event{{Message: "original synthetic capture"}}})
	m.openDevicePicker()
	m.setDeviceView(devicesSimulators)
	m.focusDeviceID("demo:iphone15", 0)
	if cmd := m.accept(); cmd != nil || m.lifecycle != nil || m.activeTargetID != "demo:pixel9" || m.store.Len() != 1 {
		t.Fatal("choosing a demo simulator changed the Android capture or invoked lifecycle")
	}
	if !m.demoBooted["demo:iphone15"] || !strings.Contains(m.status, "booted (simulated)") {
		t.Fatalf("demo boot did not update simulated state: %q", m.status)
	}
	m.setDeviceView(devicesActive)
	if m.focusedDeviceID() != "demo:iphone15" || len(m.choices()) != 4 {
		t.Fatal("booted simulator was not present in Active")
	}
}
