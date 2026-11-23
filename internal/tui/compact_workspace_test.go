package tui

import (
	"image"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/preferences"
	"github.com/charmbracelet/x/ansi"
)

func TestScopeMovesIntoVisibleContextAndCompactFallbackStaysUsable(t *testing.T) {
	m := demoPreviewModel(t)
	m.startup.active = false
	for _, size := range []tea.WindowSizeMsg{{Width: 119, Height: 14}, {Width: 120, Height: 14}, {Width: 160, Height: 32}, {Width: 120, Height: 13}} {
		m.Update(size)
		frame := ansi.Strip(m.View().Content)
		device, app := m.scopeRegions()
		lines := strings.Split(frame, "\n")
		if m.contextVisible() {
			workspace := strings.Join(lines[:m.height-m.footerRows()], "\n")
			if m.workspaceLayout().logs.y != 0 || !strings.Contains(lines[0], "Context") || strings.Contains(workspace, "d Device") || strings.Contains(workspace, "a App") {
				t.Fatalf("wide layout kept duplicate source chrome at %+v", size)
			}
			if !strings.Contains(strings.Join(lines[app.y:app.y+app.height], "\n"), m.app.Name) || app.height < 2 || device.height < 2 {
				t.Fatalf("context concealed selected app/device at %+v: app=%+v device=%+v", size, app, device)
			}
			m.click(m.logBody().x+5, 1)
			if m.viewOverlay != overlayNone {
				t.Fatal("old scope row over logs still opened a picker")
			}
		} else if !strings.Contains(frame, "d Device") || !strings.Contains(frame, "a App") || device.y != scopeY || app.y != scopeY {
			t.Fatalf("compact source controls disappeared at %+v", size)
		}
		m.click(device.x, device.y)
		if m.viewOverlay != overlayDevices {
			t.Fatal("visible device section did not open its picker")
		}
		m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
		m.click(app.x, app.y)
		if m.viewOverlay != overlayApps {
			t.Fatal("visible app section did not open its picker")
		}
		m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	}
}

func TestMirrorIslandFitsFrameAndKeepsBlankRowsInertOnEitherSide(t *testing.T) {
	for _, side := range []preferences.PreviewSide{preferences.PreviewLeft, preferences.PreviewRight} {
		for _, size := range [][2]int{{320, 120}, {720, 1280}} {
			m := demoPreviewModel(t)
			m.startup.active = false
			m.options.MirrorRenderer = "kitty"
			m.preview.enabled, m.preview.side = true, side
			m.pixels.frame = adb.VideoFrame{Width: size[0], Height: size[1]}
			m.pixels.cellWidth, m.pixels.cellHeight = 8, 16
			m.preview.notice = "Whole-display fallback. " + strings.Repeat("Display note ", 8)
			m.Update(tea.WindowSizeMsg{Width: 200, Height: 110})
			layout, pixels := m.workspaceLayout(), m.pixelRect()
			if layout.preview.height >= layout.logs.height/2 || pixels.width*8 > size[0] || pixels.height*16 > size[1] {
				t.Fatalf("mirror stretched or upscaled the frame: pane=%+v pixels=%+v source=%v", layout.preview, pixels, size)
			}
			inner := layout.preview.inset()
			if pixels.y < inner.y+1+len(m.previewNotes(inner.width)) || pixels.y+pixels.height > inner.y+inner.height-2 {
				t.Fatalf("frame overlapped notes or footer: %+v in %+v", pixels, inner)
			}
			lines := strings.Split(m.View().Content, "\n")
			expectedLogs := island(layout.logs, "Logs", m.logPanel(), logPanelEdge)
			for index, expected := range expectedLogs {
				got := ansi.Cut(lines[layout.logs.y+index], layout.logs.x, layout.logs.x+layout.logs.width)
				if ansi.Strip(got) != ansi.Strip(expected) || lipgloss.Width(lines[layout.logs.y+index]) > m.width {
					t.Fatalf("short mirror shifted logs on %s at row %d", side, index)
				}
			}
			y := layout.preview.y + layout.preview.height
			if strings.TrimSpace(ansi.Strip(ansi.Cut(lines[y], layout.preview.x, layout.preview.x+layout.preview.width))) != "" {
				t.Fatal("empty space below the frame retained a tall border")
			}
			cursor, follow := m.cursor, m.follow
			m.click(layout.preview.x+1, y)
			m.Update(tea.MouseWheelMsg{X: layout.preview.x + 1, Y: y, Button: tea.MouseWheelDown})
			if m.cursor != cursor || m.follow != follow || m.viewOverlay != overlayNone {
				t.Fatal("blank mirror column handled input as logs or source controls")
			}
		}
	}
}

func TestTextSnapshotHeightIgnoresPixelCellMetrics(t *testing.T) {
	m := demoPreviewModel(t)
	m.startup.active = false
	m.preview.enabled = true
	m.preview.frame = image.NewNRGBA(image.Rect(0, 0, 20, 16))
	m.pixels.cellWidth, m.pixels.cellHeight = 16, 32
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 90})
	layout := m.workspaceLayout()
	if layout.preview.height != 14 || len(m.preview.rendered) != 8 {
		t.Fatalf("text snapshot used pixel-protocol metrics or stretched: pane=%+v rows=%d", layout.preview, len(m.preview.rendered))
	}
}
