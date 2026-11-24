package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/charmbracelet/x/ansi"
)

func demoPreviewModel(t *testing.T) *model {
	t.Helper()
	m := newModel(context.Background(), Options{Demo: true, NoAnimation: true, DemoLog: []byte("2026-11-18 12:00:00.001 8102 8124 I Network: synthetic log\n")})
	m.options.HistoryDir = filepath.Join(t.TempDir(), "history")
	m.configPath = filepath.Join(t.TempDir(), "preferences.json")
	m.Init()
	finishDemoCapture(t, m)
	return m
}

func TestPreviewOptInDemoIsolationAndLogRetention(t *testing.T) {
	m := demoPreviewModel(t)
	m.options.ADBPath, m.options.EmulatorPath, m.options.XcrunPath = "/must-not-run", "/must-not-run", "/must-not-run"
	m.configPath = filepath.Join(t.TempDir(), "preferences.json")
	before := m.store.Snapshot()[0]
	if m.preview.enabled || strings.Contains(ansi.Strip(m.View().Content), "Whole display") {
		t.Fatal("screen capture was enabled without an explicit action")
	}
	cmd := m.togglePreview()
	if cmd == nil || !m.preview.busy || m.refreshPreview() != nil {
		t.Fatal("preview was not single-flight")
	}
	m.Update(cmd())
	if m.preview.frame == nil || m.preview.frame.Bounds().Dx() > 128 || m.preview.frame.Bounds().Dy() > 256 || m.preview.busy {
		t.Fatal("preview did not retain a bounded frame")
	}
	frame := ansi.Strip(m.View().Content)
	for _, text := range []string{"Screen · SYNTHETIC", "Whole display", "Captured", "synthetic log", "▀"} {
		if !strings.Contains(frame, text) {
			t.Fatalf("preview lost %q", text)
		}
	}
	if m.store.Len() != 1 || m.store.Snapshot()[0] != before || m.lifecycle != nil {
		t.Fatal("screen preview changed log evidence or invoked lifecycle discovery")
	}
	if _, err := os.Stat(m.configPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("screen preview changed preferences")
	}
	m.togglePreview()
	if m.preview.frame != nil || m.preview.enabled || m.previewWidth() != 0 || m.store.Snapshot()[0] != before {
		t.Fatal("closing preview left image data or damaged logs")
	}
}

func TestPreviewStopsOnDialogResizeSourceAndStreamEnd(t *testing.T) {
	for _, stop := range []string{"dialog", "resize", "source", "stream", "quit"} {
		t.Run(stop, func(t *testing.T) {
			m := demoPreviewModel(t)
			cmd := m.togglePreview()
			pending := cmd().(previewLoaded)
			m.preview.automatic = true
			epoch := m.preview.epoch
			switch stop {
			case "dialog":
				m.open(overlayDevices)
			case "resize":
				m.Update(tea.WindowSizeMsg{Width: 79, Height: 20})
			case "source":
				m.resetCapture()
			case "stream":
				m.applyCapture(captured{generation: m.generation, done: true})
			case "quit":
				finishPreviewFixtureQuit(t, m)
			}
			m.applyPreview(pending)
			_, cmd = m.Update(previewTick{epoch})
			if m.preview.frame != nil || m.preview.automatic || m.preview.busy || cmd != nil {
				t.Fatal("stale frame or timer revived a stopped/hidden preview")
			}
		})
	}
}

func TestPreviewSamplingFailureAndStaleIdentity(t *testing.T) {
	m := demoPreviewModel(t)
	m.Update(m.togglePreview()())
	cmd := m.togglePreviewAuto()
	if cmd == nil || !m.preview.automatic {
		t.Fatal("explicit sampling action did not start")
	}
	loaded := cmd().(previewLoaded)
	m.applyPreview(previewLoaded{request: loaded.request, target: "another target", frame: loaded.frame})
	if !m.preview.busy {
		t.Fatal("wrong-target response ended the current capture")
	}
	loaded.err = errors.New("synthetic disconnect")
	m.applyPreview(loaded)
	if m.preview.automatic || m.preview.busy || m.preview.frame != nil || m.preview.problem != "synthetic disconnect" {
		t.Fatal("failed screenshot left sampling or a stale screen active")
	}
	if cmd := m.refreshPreview(); cmd == nil {
		t.Fatal("explicit retry is unavailable")
	}
	m.closePreview()
}

func TestPreviewPointerGeometryAndResize(t *testing.T) {
	m := demoPreviewModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
	m.Update(m.togglePreview()())
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	_, control := m.screenControls()
	if !strings.Contains(ansi.Cut(lines[control.y], control.x, control.x+control.width), "v 1fps") {
		t.Fatal("missing sampling control")
	}
	cmd := m.click(control.x, control.y)
	if cmd == nil || !m.preview.automatic {
		t.Fatal("clicking displayed auto control did not target sampling")
	}
	m.Update(cmd())
	cursor := m.cursor
	m.click(2, 10)
	m.Update(tea.MouseWheelMsg{X: 2, Y: 10, Button: tea.MouseWheelDown})
	if m.cursor != cursor || !m.follow || m.viewOverlay != overlayNone {
		t.Fatal("view-only screen clicks/wheel modified log navigation")
	}
	for _, size := range [][2]int{{80, 24}, {120, 32}, {160, 40}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		content := m.View().Content
		if len(strings.Split(content, "\n")) != size[1] {
			t.Fatal("preview changed the terminal height")
		}
		for _, line := range strings.Split(content, "\n") {
			if lipgloss.Width(line) > size[0] {
				t.Fatal("preview overflowed terminal width")
			}
		}
		if !strings.Contains(content, "synthetic log") || len(m.preview.rendered) == 0 {
			t.Fatal("resizing lost the frame or log row")
		}
	}
	m.closePreview()
}

func TestPreviewRefusesUnsupportedSourcesAndRequiresActiveBoundTransport(t *testing.T) {
	for _, source := range []string{"setup", "file", "history", "ios", "unbound", "ended"} {
		t.Run(source, func(t *testing.T) {
			m := fixtureLiveModel()
			m.options.ADBPath = "/must-not-run"
			m.device = adb.Device{Serial: "fixture", State: "device", TransportID: "7"}
			m.activeTargetID = "android:fixture"
			ctx, cancel := context.WithCancel(m.ctx)
			defer cancel()
			m.stream = &capture{ctx: ctx, cancel: cancel}
			switch source {
			case "setup":
				m.device.Serial = ""
			case "file":
				m.options.File = "fixture.log"
			case "history":
				m.replaying = true
			case "ios":
				m.activeTargetID = "ios:" + testSimulatorUDID
			case "unbound":
				m.device.TransportID = ""
			case "ended":
				m.stream = nil
			}
			if cmd := m.togglePreview(); cmd != nil || m.preview.enabled || m.preview.frame != nil {
				t.Fatal("unsupported preview attempted capture")
			}
		})
	}
}

func TestPreviewPixelsNeverEnterHistory(t *testing.T) {
	m := demoPreviewModel(t)
	m.options.HistoryDir = filepath.Join(t.TempDir(), "history")
	m.Update(m.togglePreview()())
	cmd := m.beginRecording(m.store.Snapshot(), 0)
	if cmd == nil {
		t.Fatalf("history recording was refused: %s", m.problem)
	}
	finished := cmd().(recordingFinished)
	m.applyRecordingFinished(finished)
	repo, _ := m.historyRepository()
	saved, err := repo.Load(finished.metadata.ID)
	if err != nil || len(saved.Records) != 1 || saved.Records[0].Event.Message != "synthetic log" || saved.Metadata.Source != "demo" {
		t.Fatalf("screen preview changed saved log evidence: %+v, %v", saved, err)
	}
	if m.preview.frame == nil {
		t.Fatal("test failed to retain the independent in-memory screen")
	}
	m.closePreview()
}

func TestPreviewManualRefreshInvalidatesPendingTimer(t *testing.T) {
	m := demoPreviewModel(t)
	m.Update(m.togglePreview()())
	m.preview.automatic = true
	epoch := m.preview.epoch
	cmd := m.refreshPreview()
	if cmd == nil {
		t.Fatal("manual refresh unavailable")
	}
	if _, stale := m.Update(previewTick{epoch}); stale != nil {
		t.Fatal("old timer started a duplicate screenshot")
	}
	loaded := cmd().(previewLoaded)
	if next := m.applyPreview(loaded); next == nil {
		t.Fatal("sampling did not schedule the next bounded tick")
	}
	m.closePreview()

}
