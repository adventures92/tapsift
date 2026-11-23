package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/themes"
	"github.com/charmbracelet/x/ansi"
)

func TestBrandedTabBarFitsAndTargetsMenuTabsAndPlus(t *testing.T) {
	w := fixtureTabs(t)
	for len(w.tabs) < maxSessionTabs {
		w.appendTab(w.options)
	}
	for _, width := range []int{1, 7, 23, 24, 32, 47, 48, 80, 120, 160} {
		w.Update(tea.WindowSizeMsg{Width: width, Height: 32})
		bar := ansi.Strip(w.tabBar())
		if lipgloss.Width(bar) > width || strings.Contains(bar, "Choose device") || width >= 24 && !strings.Contains(bar, "TapSift") {
			t.Fatalf("brand bar overflow or stale placeholder at %d: %q", width, bar)
		}
		if width < 24 {
			continue
		}
		for index := range w.tabs {
			w.tabs[index].model.open(overlayNone)
		}
		w.Update(tea.MouseClickMsg{X: 1, Y: 0, Button: tea.MouseLeft})
		if w.current().model.viewOverlay != overlayPalette || len(w.tabs) != maxSessionTabs {
			t.Fatalf("brand click did not open Commands at %d", width)
		}
		w.Update(tea.MouseClickMsg{X: 1, Y: 0, Button: tea.MouseLeft})
		if w.current().model.viewOverlay != overlayNone {
			t.Fatal("second brand click did not close its menu")
		}
		slot, _ := w.tabBarWidths()
		for index := range w.tabs {
			x := w.brandWidth() + index*(slot+1)
			w.Update(tea.MouseClickMsg{X: x, Y: 0, Button: tea.MouseLeft})
			if w.active != index {
				t.Fatalf("brand offset broke tab %d click at width %d", index, width)
			}
		}
	}
	w.current().model.open(overlaySearch)
	w.current().model.input = "preserved draft"
	w.Update(tea.MouseClickMsg{X: 1, Y: 0, Button: tea.MouseLeft})
	if m := w.current().model; m.viewOverlay != overlaySearch || m.input != "preserved draft" {
		t.Fatal("brand menu replaced an active editor")
	}
	w.current().model.open(overlayNone)
	w.Update(tea.MouseClickMsg{X: w.width - 1, Y: 0, Button: tea.MouseLeft})
	if len(w.tabs) != maxSessionTabs {
		t.Fatal("blank bar area created a tab")
	}
	// Use a fresh workspace so the plus has room to open another session.
	other := fixtureTabs(t)
	other.Update(tea.WindowSizeMsg{Width: 80, Height: 32})
	slot, _ := other.tabBarWidths()
	other.Update(tea.MouseClickMsg{X: other.brandWidth() + slot + 2, Y: 0, Button: tea.MouseLeft})
	if len(other.tabs) != 2 || other.current().label(true) != "New session" {
		t.Fatal("branded plus did not create a clearly labeled empty session")
	}
}

func TestBrandPulseEndsAndRespectsReducedMotion(t *testing.T) {
	w := fixtureTabs(t)
	m := w.current().model
	m.startup = startupState{active: true, until: time.Now().Add(time.Second)}
	first := ansi.Strip(w.tabBar())
	if cmd := m.advanceStartup(startupTick{}); cmd == nil || first == ansi.Strip(w.tabBar()) {
		t.Fatal("startup tick did not animate the fixed-size brand")
	}
	m.startup.until = time.Now().Add(-time.Second)
	if cmd := m.advanceStartup(startupTick{}); cmd != nil || m.startup.active || m.brandMark() != "◇" {
		t.Fatal("brand pulse scheduled idle animation after startup")
	}
	if cmd := m.beginStartup(); cmd != nil || m.startup.active {
		t.Fatal("--no-animation did not leave the brand static")
	}
	m.options.NoAnimation = false
	t.Setenv("TAPSIFT_REDUCED_MOTION", "1")
	if cmd := m.beginStartup(); cmd != nil || m.startup.active {
		t.Fatal("reduced motion did not leave the brand static")
	}
}

func TestAppearanceCatalogMatchesEveryRegisteredPalette(t *testing.T) {
	previous := activeTheme
	t.Cleanup(func() { activeTheme = previous })
	m := demoPreviewModel(t)
	m.open(overlaySettings)
	m.setSettingsCategory(settingsAppearance)
	for _, preset := range themes.Presets() {
		activeTheme = preset.Name
		matches, current := 0, 0
		for _, choice := range m.settingsChoices() {
			entry := settingsEntries[choice.index]
			if choice.label == "current" {
				current++
			}
			if entry.theme == preset.Name && choice.name == preset.Label && choice.label == "current" {
				matches++
			}
		}
		if matches != 1 || current != 1 {
			t.Fatalf("Appearance does not uniquely expose %s", preset.Name)
		}
	}
	m.input = "Solarized Light"
	if choices := m.choices(); len(choices) != 1 || settingsEntries[choices[0].index].theme != "solarized-light" {
		t.Fatal("expanded theme list is not searchable by display name")
	}
}
