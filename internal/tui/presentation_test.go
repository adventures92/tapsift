package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/charmbracelet/x/ansi"
)

func TestAppliedFilterHeaderShowsValuesAndSeparatesDraft(t *testing.T) {
	m := demoPreviewModel(t)
	m.minPriority, m.tag, m.query, m.regex = logcat.Warn, "Network", "timeout status 503", "handshak(e|ing)"
	m.open(overlaySearch)
	m.input = "unapplied draft"
	header := ansi.Strip(strings.Join(m.logHeaderLines(132, 10), "\n"))
	for _, text := range []string{"Applied (draft view)", "[Severity=Warn+]", "[Tag=Network]", "[Text=timeout status 503]", "[Regex=handshak(e|ing)]", "MESSAGE"} {
		if !strings.Contains(header, text) {
			t.Fatalf("missing %q in %q", text, header)
		}
	}
	if strings.Contains(header, m.input) {
		t.Fatalf("draft appeared as an applied value: %q", header)
	}
	separator, columns := strings.Index(header, "────"), strings.Index(header, "MESSAGE")
	if separator < strings.Index(header, "[Regex=") || columns < separator {
		t.Fatalf("filter and column regions are not separated: %q", header)
	}
	for _, size := range [][2]int{{32, 7}, {47, 12}, {90, 24}} {
		m.query = strings.Repeat("修正🧪", 50) + "\x1b]52;p;unsafe\a"
		m.regex = strings.Repeat("test-route-", 30)
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		body := m.logBody()
		lines := m.logHeaderLines(body.width, body.height)
		plain := ansi.Strip(strings.Join(lines, ""))
		if len(lines) >= body.height || !strings.Contains(plain, "4 active") || !strings.Contains(plain, "Ctrl+K") {
			t.Fatalf("bounded header concealed omitted filters or left no log row at %v: %q", size, lines)
		}
		for _, line := range lines {
			if lipgloss.Width(line) > body.width || strings.Contains(line, "\x1b]52") {
				t.Fatalf("unsafe or over-wide header at %v: %q", size, line)
			}
		}
		if got := m.logViewport().bounds.y; got != body.y+len(lines) {
			t.Fatalf("log pointer viewport starts at %d, want %d", got, body.y+len(lines))
		}
	}
}

func TestAppliedFilterDetailsWrapWithoutDroppingLongValues(t *testing.T) {
	m := demoPreviewModel(t)
	m.open(overlaySearch)
	m.input = "draft ignored"
	m.tag = "Network"
	m.query = strings.Repeat("abc界🧪", 40)
	m.regex = strings.Repeat(`[a-z]+\d{4}`, 40)
	for _, width := range []int{24, 43, 64} {
		lines := m.appliedFilterDetailLines(width)
		joined := strings.Join(lines, "")
		if strings.Contains(joined, m.input) || !strings.Contains(joined, m.query) || !strings.Contains(joined, m.regex) || !strings.Contains(joined, m.tag) {
			t.Fatalf("full details hid applied values at width %d", width)
		}
		for _, line := range lines {
			if lipgloss.Width(line) > width {
				t.Fatalf("detail exceeded width %d: %q", width, line)
			}
		}
	}
}

func TestRowColorsPreserveSeverityUnderSelectionAndRespectMode(t *testing.T) {
	m := demoPreviewModel(t)
	event := logcat.Event{Priority: logcat.Error, Tag: "HTTPClient", Message: "connection failed"}
	red := "38;2;243;162;150"
	for _, focused := range []bool{false, true} {
		m.logColorMode = "errors"
		row := m.logRow(event, 80, focused)
		if !strings.Contains(row, red) || !strings.Contains(row, "connection failed") || strings.Count(row, "\x1b[") != 2 {
			t.Fatalf("errors-only did not color the complete row: %q", row)
		}
		m.logColorMode = "level"
		row = m.logRow(event, 80, focused)
		redStart, tagStart := strings.Index(row, red), strings.Index(row, "HTTPClient")
		if redStart == -1 || tagStart <= redStart {
			t.Fatalf("level color did not stop after the severity marker: %q", row)
		}
		_, glyph, _ := strings.Cut(row[redStart:tagStart], "m")
		if strings.TrimSpace(ansi.Strip(glyph)) != "E" {
			t.Fatalf("level color did not stop after the severity marker: %q", row)
		}
		m.logColorMode = "plain"
		if row := m.logRow(event, 80, focused); strings.Contains(row, red) || !strings.Contains(strings.Join(strings.Fields(ansi.Strip(row)), " "), "E HTTPClient") {
			t.Fatalf("plain row lost level text or inherited red: %q", row)
		}
	}
	_, compact := logColumns(49)
	_, wide := logColumns(140)
	if compact >= wide || wide < 30 {
		t.Fatalf("log tags did not adapt to wide and compact views: %d / %d", compact, wide)
	}
}

func TestWorkspaceUsesTerminalBackgroundAndReadableContextSections(t *testing.T) {
	m := demoPreviewModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
	view := m.View()
	if view.BackgroundColor != nil {
		t.Fatal("workspace still replaces native terminal background")
	}
	for _, old := range []string{"48;2;32;42;35", "48;2;28;37;30", "48;2;20;28;23", "48;2;39;52;43"} {
		if strings.Contains(view.Content, old) {
			t.Fatalf("workspace still paints a broad background %q", old)
		}
	}
	context := ansi.Strip(strings.Join(m.contextPanel(25), "\n"))
	for _, label := range []string{"Device [d]", "App [a]", "Buffer", "retained", "KiB"} {
		if !strings.Contains(context, label) {
			t.Fatalf("context missing %q: %q", label, context)
		}
	}
}

func TestMirrorExpandsWithHeightAndAspectWithoutCrowdingLogs(t *testing.T) {
	m := demoPreviewModel(t)
	m.preview.enabled = true
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 28})
	short := m.workspaceLayout()
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 64})
	tall := m.workspaceLayout()
	if tall.preview.width <= 42 || tall.preview.width <= short.preview.width || short.context.x != tall.context.x || short.context.width != tall.context.width {
		t.Fatalf("mirror failed to use extra rows or moved context: %+v vs %+v", short, tall)
	}
	m.pixels.frame = adb.VideoFrame{Width: 480, Height: 270}
	landscape := m.workspaceLayout()
	if landscape.preview.width < tall.preview.width || landscape.preview.width > 50 || m.logBody().width < 64 {
		t.Fatalf("wide frame clipped log workspace or exceeded preview width cap: %+v", landscape)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if compact := m.workspaceLayout(); compact.preview.width != 24 || m.logBody().width < 48 || compact.context.width != 0 {
		t.Fatalf("compact layout did not reserve both log and preview space: %+v", compact)
	}
}
