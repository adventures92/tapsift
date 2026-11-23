package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/charmbracelet/x/ansi"
)

func TestModalViewportFitsAndStaysCentered(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	m.detail = logcat.Event{Tag: "标签\x1b]52;x;unsafe\a", Message: strings.Repeat("🧪 日志资料\n", 30)}
	m.apps = []adb.Package{{Name: "com.example.示例🧪"}}
	for _, size := range []tea.WindowSizeMsg{{Width: 32, Height: 7}, {Width: 40, Height: 10}, {Width: 80, Height: 24}, {Width: 160, Height: 40}} {
		m.Update(size)
		for _, mode := range []overlay{overlayDevices, overlayApps, overlayPalette, overlayHistory, overlayHelp, overlayDetail, overlaySearch, overlayTag, overlayRegex} {
			m.open(mode)
			bounds := m.modalBounds()
			if left, right := bounds.x, size.Width-bounds.x-bounds.width; left < 1 || right < left || right-left > 1 {
				t.Fatalf("overlay %d not horizontally centered at %dx%d: %+v", mode, size.Width, size.Height, bounds)
			}
			if top, bottom := bounds.y, size.Height-bounds.y-bounds.height; top < 0 || bottom < top || bottom-top > 1 {
				t.Fatalf("overlay %d not vertically centered at %dx%d: %+v", mode, size.Width, size.Height, bounds)
			}
			frame := m.View().Content
			lines := strings.Split(frame, "\n")
			if len(lines) != size.Height || strings.Contains(frame, "\x1b]52") {
				t.Fatalf("overlay %d at %dx%d has %d rows or contains an unsafe escape", mode, size.Width, size.Height, len(lines))
			}
			for _, line := range lines {
				if width := lipgloss.Width(line); width > size.Width {
					t.Fatalf("overlay %d at %dx%d overflows to %d cells", mode, size.Width, size.Height, width)
				}
			}
			top := ansi.Cut(lines[bounds.y], bounds.x, bounds.x+bounds.width)
			if !strings.HasPrefix(ansi.Strip(top), "╭") || !strings.HasSuffix(ansi.Strip(top), "╮") {
				t.Fatalf("overlay %d border does not match its hit region at %dx%d: %q", mode, size.Width, size.Height, top)
			}
		}
	}
}

func TestHelpOverlayKeepsBackgroundAndFooter(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 36})
	m.Update(captured{events: []logcat.Event{{Timestamp: "12:34:56.789", Message: "Background fixture"}}})
	m.open(overlayHelp)
	frame := strings.Split(ansi.Strip(m.View().Content), "\n")
	if !strings.Contains(frame[m.logViewport().bounds.y], "12:34:56.789") {
		t.Fatal("dialog replaced the entire background log view")
	}
	if rule := frame[m.height-m.footerRows()]; rule != strings.Repeat("─", m.width) {
		t.Fatalf("footer separation is missing: %q", rule)
	}
	if status := frame[m.height-3]; !strings.Contains(status, "1 shown") || !strings.Contains(status, "1 retained") || !strings.Contains(status, "DEMO") {
		t.Fatalf("status did not show counts and capture state: %q", status)
	}
}

func TestModalViewportMouseSelectionAfterResize(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	for index := range 30 {
		m.apps = append(m.apps, adb.Package{Name: fmt.Sprintf("com.example.app%02d", index)})
	}
	m.open(overlayApps)
	m.choice = len(m.apps) - 1
	m.Update(tea.WindowSizeMsg{Width: 42, Height: 8})
	v := m.selectorViewport()
	if v.rows != 1 || v.start != len(m.apps)-1 {
		t.Fatalf("last row was clipped after resize: %+v", v)
	}
	if handled, cmd := m.modalClick(0, v.bounds.y); !handled || cmd != nil || m.choice != len(m.apps)-1 {
		t.Fatal("a background click reached the underlying selection")
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	v = m.selectorViewport()
	if handled, cmd := m.modalClick(v.bounds.x, v.bounds.y); !handled || cmd != nil || m.choice != v.start {
		t.Fatalf("click hit wrong row: choice %d, want %d", m.choice, v.start)
	}
	tab := m.modalLayout().tabRegion(2)
	if handled, _ := m.modalClick(tab.x, tab.y); !handled || m.appView != appsFavorites {
		t.Fatal("favorite tab could not be selected with the pointer")
	}
}

func TestLogClickUsesRenderedViewport(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 16})
	m.Update(captured{events: []logcat.Event{{Message: "first"}, {Message: "second"}}})
	v := m.logViewport()
	if index, ok := m.logIndexAt(v.bounds.x, v.bounds.y); !ok || index != 0 {
		t.Fatalf("first log row was not selectable: index %d, ok %t", index, ok)
	}
	if _, ok := m.logIndexAt(v.bounds.x-1, v.bounds.y); ok {
		t.Fatal("sidebar clicked a log row")
	}
	if _, ok := m.logIndexAt(v.bounds.x, v.bounds.y+v.rows); ok {
		t.Fatal("footer clicked a log row")
	}
	m.open(overlayPalette)
	if _, ok := m.logIndexAt(v.bounds.x, v.bounds.y); ok {
		t.Fatal("dialog did not isolate the background log rows")
	}
}

func TestClickFavoriteKeepsAppFocusWithoutSelectingCapture(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	uidA, uidB := uint32(10101), uint32(10102)
	m.apps = []adb.Package{{Name: "dev.example.first", UID: &uidA}, {Name: "dev.example.second", UID: &uidB}}
	m.open(overlayApps)
	initialGeneration := m.generation
	layout := m.modalLayout()
	star := layout.favoriteCell(layout.body.y + 1)
	if handled, cmd := m.modalClick(star.x, star.y); !handled || cmd != nil {
		t.Fatal("favorite click did not stay in the app picker")
	}
	if !m.config.IsFavorite("dev.example.second") || m.appChoiceName() != "dev.example.second" || m.choice != 0 {
		t.Fatalf("favorite reorder lost focus: row %d app %q", m.choice, m.appChoiceName())
	}
	star = layout.favoriteCell(layout.body.y)
	if handled, cmd := m.modalClick(star.x, star.y); !handled || cmd != nil {
		t.Fatal("clicking the star on the focused row started selection")
	}
	if m.config.IsFavorite("dev.example.second") || m.appChoiceName() != "dev.example.second" || m.viewOverlay != overlayApps || m.generation != initialGeneration || m.stream != nil {
		t.Fatal("unfavorite affected capture or lost the selected app")
	}
}
