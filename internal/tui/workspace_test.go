package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/adventures92/tapsift/internal/preferences"
	"github.com/charmbracelet/x/ansi"
)

func TestWorkspaceIslandsAndPreviewControlsOnEitherSide(t *testing.T) {
	for _, side := range []preferences.PreviewSide{preferences.PreviewLeft, preferences.PreviewRight} {
		t.Run(string(side), func(t *testing.T) {
			m := demoPreviewModel(t)
			m.setPreviewSide(side)
			m.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
			m.Update(captured{generation: m.generation, events: []logcat.Event{{Message: "second fixture row"}}})
			m.Update(m.togglePreview()())
			for _, size := range []tea.WindowSizeMsg{{Width: 140, Height: 32}, {Width: 120, Height: 24}, {Width: 80, Height: 20}} {
				m.Update(size)
				layout := m.workspaceLayout()
				if left := layout.preview.x < layout.logs.x; left != (side == preferences.PreviewLeft) {
					t.Fatalf("preview assigned wrong side at %dx%d: %+v", size.Width, size.Height, layout)
				}
				if layout.context.width > 0 != (size.Width >= 120) {
					t.Fatalf("context collapsed at wrong width: %+v", layout)
				}
				frame := m.View().Content
				var imageRow string
				for _, row := range m.preview.rendered {
					if strings.Contains(row, "▀") {
						imageRow = row
						break
					}
				}
				if imageRow == "" || !strings.Contains(frame, imageRow) || strings.Contains(frame, "�[38") {
					t.Fatal("panel changed or escaped generated color cells")
				}
				lines := strings.Split(ansi.Strip(frame), "\n")
				if len(lines) != size.Height {
					t.Fatalf("workspace overflows rows at %dx%d", size.Width, size.Height)
				}
				for _, line := range lines {
					if lipgloss.Width(line) > size.Width {
						t.Fatalf("workspace overflows columns at %dx%d", size.Width, size.Height)
					}
				}
				for panel, title := range map[terminalRect]string{layout.logs: "Logs", layout.preview: "Screen", layout.context: "Context"} {
					if panel.width == 0 {
						continue
					}
					if heading := ansi.Cut(lines[panel.y], panel.x, panel.x+panel.width); !strings.HasPrefix(heading, "╭─ "+title) || !strings.HasSuffix(heading, "╮") {
						t.Fatalf("panel border/title does not match layout: %q", heading)
					}
				}
				refresh, automatic := m.screenControls()
				if refreshText := ansi.Cut(lines[refresh.y], refresh.x, refresh.x+refresh.width); !strings.Contains(refreshText, "p shot") {
					t.Fatalf("refresh hit box does not match control: %q", refreshText)
				}
				if automaticText := ansi.Cut(lines[automatic.y], automatic.x, automatic.x+automatic.width); !strings.Contains(automaticText, "v 1fps") {
					t.Fatalf("sampling hit box does not match control: %q", automaticText)
				}
				cursor := m.cursor
				m.click(refresh.x, refresh.y+3)
				m.Update(tea.MouseWheelMsg{X: refresh.x, Y: refresh.y + 3, Button: tea.MouseWheelUp})
				if m.cursor != cursor || !m.follow {
					t.Fatal("pointer over preview moved log selection")
				}
				viewport := m.logViewport()
				m.click(viewport.bounds.x, viewport.bounds.y)
				if m.follow || m.cursor != viewport.start {
					t.Fatal("pointer over log did not select rendered viewport row")
				}
				m.perform(actionFollow)
			}
			m.Update(tea.WindowSizeMsg{Width: 79, Height: 20})
			if l := m.workspaceLayout(); l.context.width != 0 || l.preview.width != 0 || l.logs.width != 79 || m.preview.frame != nil || m.preview.side != side {
				t.Fatalf("compact layout lost logs or changed preferred side: %+v", l)
			}
		})
	}
}

func TestWorkspaceCapsMirrorAndPreservesLogRoomAcrossViewportSizes(t *testing.T) {
	m := demoPreviewModel(t)
	for _, side := range []preferences.PreviewSide{preferences.PreviewLeft, preferences.PreviewRight} {
		m.preview.side = side
		for _, width := range []int{32, 60, 80, 100, 120, 160, 250} {
			for _, height := range []int{7, 20, 32, 100, 200} {
				m.preview.enabled = false
				m.Update(tea.WindowSizeMsg{Width: width, Height: height})
				closed := m.workspaceLayout()
				m.preview.enabled = true
				m.Update(tea.WindowSizeMsg{Width: width, Height: height})
				open := m.workspaceLayout()
				wantPreview := width >= 80 && height >= 20
				if (open.preview.width > 0) != wantPreview || !m.preview.enabled || open.preview.width > min(50, width*3/10) {
					t.Fatalf("invalid mirror dimensions at %dx%d on %s: %+v", width, height, side, open.preview)
				}
				if open.context != closed.context || open.context.x != 0 || open.context.width > 27 {
					t.Fatalf("context shifted at %dx%d on %s: %+v, prior %+v", width, height, side, open.context, closed.context)
				}
				if wantPreview && (m.logBody().width < min(64, max(48, width/2)) || open.logs.width <= open.preview.width) {
					t.Fatalf("mirror crowded logs at %dx%d on %s: %+v", width, height, side, open)
				}
				lines := strings.Split(m.View().Content, "\n")
				if len(lines) != height || m.logRows() < 1 {
					t.Fatalf("rows overflowed or obscured records at %dx%d on %s", width, height, side)
				}
				for _, line := range lines {
					if lipgloss.Width(line) > width {
						t.Fatalf("row overflow at %dx%d on %s: %q", width, height, side, line)
					}
				}
			}
		}
	}
}

func TestPreviewSideSwitchKeepsCaptureCacheAndSelection(t *testing.T) {
	m := demoPreviewModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
	if m.preview.side != preferences.PreviewRight {
		t.Fatal("preview should default to the right, including in demo")
	}
	m.Update(m.togglePreview()())
	frame, rendered, epoch, cursor := m.preview.frame, &m.preview.rendered[0], m.preview.epoch, m.cursor
	if cmd := m.perform(actionPreviewLeft); cmd != nil || m.preview.side != preferences.PreviewLeft {
		t.Fatal("preview side setting initiated capture or failed to move pane")
	}
	if m.preview.frame != frame || &m.preview.rendered[0] != rendered || m.preview.epoch != epoch || m.cursor != cursor || m.preview.busy {
		t.Fatal("side switch changed capture, render cache, or log selection")
	}
	m.key(tea.KeyPressMsg{Code: ']', Text: "]"})
	if m.preview.side != preferences.PreviewLeft {
		t.Fatal("placement should change through the settings actions only")
	}
	m.open(overlayRegex)
	m.key(tea.KeyPressMsg{Code: ']', Text: "]"})
	if m.preview.side != preferences.PreviewLeft || m.input != "]" || m.preview.frame != nil {
		t.Fatal("regex input toggled side or a cached screen leaked during a dialog")
	}
}

func TestPreviewLayoutPaletteAndPersistenceWithoutStartingCapture(t *testing.T) {
	m := demoPreviewModel(t)
	path := filepath.Join(t.TempDir(), "experiment", "layout.json")
	m.preview.layoutPath = path
	choose := func(verb string) {
		m.open(overlaySettings)
		m.setSettingsCategory(settingsLayout)
		m.appendInput("Mirror pane on " + verb)
		if len(m.choices()) != 1 || m.accept() != nil || m.preview.enabled || m.problem != "" {
			t.Fatalf("placement action unavailable, started capture, or failed to save: %s", m.problem)
		}
	}
	choose("left")
	if m.preview.side != preferences.PreviewLeft {
		t.Fatal("demo did not apply placement in memory")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("demo wrote layout to disk: %v", err)
	}
	m.options.Demo = false
	choose("right")
	choose("left")
	restarted := demoPreviewModel(t)
	if err := restarted.loadPreviewSide(path); err != nil || restarted.preview.side != preferences.PreviewLeft || restarted.preview.enabled {
		t.Fatalf("restart did not load placement without initiating capture: %v", err)
	}
}

func TestContextRemainsAtSameLeftPositionForBothPreviewPlacements(t *testing.T) {
	m := demoPreviewModel(t)
	for _, width := range []int{105, 119, 120, 140, 160} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 32})
		m.preview.enabled = false
		closed := m.workspaceLayout()
		if visible := closed.context.width > 0; visible != (width >= 120) || closed.context.x != 0 {
			t.Fatalf("closed context uses wrong placement at %d columns: %+v", width, closed.context)
		}
		for _, side := range []preferences.PreviewSide{preferences.PreviewRight, preferences.PreviewLeft} {
			m.setPreviewSide(side)
			m.preview.enabled = true
			open := m.workspaceLayout()
			if open.context != closed.context {
				t.Fatalf("context moved opening or changing preview to %s at %d columns: %+v vs %+v", side, width, closed.context, open.context)
			}
			if side == preferences.PreviewRight && open.logs.x+open.logs.width+islandGap != open.preview.x {
				t.Fatalf("preview was not to the right of logs: %+v", open)
			}
			if side == preferences.PreviewLeft && (open.preview.x < open.context.width || open.preview.x+open.preview.width+islandGap != open.logs.x) {
				t.Fatalf("left preview did not sit between context and logs: %+v", open)
			}
		}
	}
}

func TestPreviewFrameNoticeClearsWithInvalidatedFrame(t *testing.T) {
	m := demoPreviewModel(t)
	loaded := m.togglePreview()().(previewLoaded)
	loaded.notice = "Device default display; multiple displays detected"
	m.applyPreview(loaded)
	view := ansi.Strip(m.View().Content)
	for _, word := range []string{"Device default", "display", "multiple", "detected"} {
		if !strings.Contains(view, word) {
			t.Fatal("wrapped default-display notice was not shown alongside the captured frame")
		}
	}
	m.open(overlayPalette)
	m.applyPreview(loaded)
	if m.preview.notice != "" || m.preview.frame != nil {
		t.Fatal("old preview frame or notice escaped dialog invalidation")
	}
}

func TestPreviewLayoutSaveFailurePreservesSourceNoticeAndCanRetry(t *testing.T) {
	m := demoPreviewModel(t)
	m.options.Demo = false
	dir := t.TempDir()
	blockingFile := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blockingFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m.preview.layoutPath = filepath.Join(blockingFile, "layout.json")
	const sourceProblem = "Capture ended: fixture disconnect"
	m.problem = sourceProblem
	m.setPreviewSide(preferences.PreviewLeft)
	if got, _ := m.notice(); got != sourceProblem || m.problem != sourceProblem || m.preview.layoutProblem == "" {
		t.Fatalf("layout save failure masked source notice: %q", got)
	}
	m.problem = ""
	if got, _ := m.notice(); !strings.HasPrefix(got, "Save screen layout: ") {
		t.Fatalf("layout failure was not visible: %q", got)
	}
	m.preview.layoutPath = filepath.Join(dir, "available", "layout.json")
	m.setPreviewSide(preferences.PreviewLeft)
	if side, err := preferences.LoadPreviewSide(m.preview.layoutPath); err != nil || side != preferences.PreviewLeft || m.preview.layoutProblem != "" {
		t.Fatalf("retry did not clear layout failure and save placement: %q, %v", side, err)
	}
}
