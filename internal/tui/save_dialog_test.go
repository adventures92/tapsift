package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func confirmLogSave(t *testing.T, m *model) saveFinished {
	t.Helper()
	m.options.SaveDialog = "terminal"
	if cmd := m.perform(actionExport); cmd != nil || m.viewOverlay != overlaySave {
		t.Fatal("export did not open destination dialog before writing")
	}
	m.input = filepath.Join(t.TempDir(), "chosen.log")
	msg := m.acceptSave()().(saveFinished)
	m.applySave(msg)
	if err := m.finishSaves(); err != nil {
		t.Fatal(err)
	}
	return msg
}

func TestSaveDialogFreezesDisplayedImageAndRequiresDestinationConfirmation(t *testing.T) {
	m := pixelModel(t)
	startDemoPixels(t, m)
	frame := append([]byte(nil), m.pixels.frame.PNG...)
	m.openImageSave()
	if m.viewOverlay != overlaySave || len(m.pixels.frame.PNG) != 0 || m.pixels.video != nil || len(m.save.image) == 0 {
		t.Fatal("save did not freeze the frame before stopping live output")
	}
	destination := filepath.Join(t.TempDir(), "chosen screen.png")
	m.input = destination
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatal("file existed before save confirmation")
	}
	result := m.acceptSave()().(saveFinished)
	m.applySave(result)
	data, err := os.ReadFile(destination)
	if err != nil || string(data) != string(frame) || m.save.result != destination || m.save.writing || len(m.save.image) != 0 {
		t.Fatalf("confirmed image/result incorrect: %v", err)
	}
	if !strings.Contains(m.View().Content, "Saved successfully") {
		t.Fatal("save success was not retained in the dialog")
	}
	m.acceptSave()
	if m.viewOverlay != overlayNone || m.save.result != "" {
		t.Fatal("closing success retained screenshot state")
	}
}

func TestSaveDialogCancelFailureAndStalePreparedCapture(t *testing.T) {
	m := demoPreviewModel(t)
	cmd := m.openImageSave()
	if cmd == nil || !m.saveCapturing {
		t.Fatal("explicit screenshot without preview did not prepare an image")
	}
	prepared := cmd().(imageSavePrepared)
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.applyPreparedImage(prepared)
	if m.viewOverlay != overlayNone || len(m.save.image) != 0 || m.saveCapturing {
		t.Fatal("late screenshot reopened or populated a cancelled dialog")
	}
	cmd = m.openImageSave()
	prepared = cmd().(imageSavePrepared)
	m.applyPreparedImage(prepared)
	destination := filepath.Join(t.TempDir(), "existing.png")
	if err := os.WriteFile(destination, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.input = destination
	m.applySave(m.acceptSave()().(saveFinished))
	if m.save.err == nil || m.save.writing || m.save.result != "" || m.viewOverlay != overlaySave {
		t.Fatal("collision did not remain a retryable dialog error")
	}
	data, _ := os.ReadFile(destination)
	if string(data) != "preserve" {
		t.Fatal("existing file changed")
	}
	m.open(overlayNone)
	if len(m.save.image) != 0 {
		t.Fatal("cancel retained a prepared image")
	}
	if err := m.finishSaves(); err != nil {
		t.Fatal(err)
	}
}

func TestSaveDialogFitsAndEscapesLongPaths(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	m.setSaveDialog(pendingSave{kind: saveLogs, count: 3})
	m.input = "/tmp/" + strings.Repeat("long folder/", 30) + "fixture.log"
	for _, size := range []tea.WindowSizeMsg{{Width: 36, Height: 7}, {Width: 80, Height: 24}, {Width: 140, Height: 32}} {
		m.Update(size)
		for _, line := range strings.Split(m.View().Content, "\n") {
			if lipgloss.Width(line) > size.Width {
				t.Fatal("save dialog overflowed terminal width")
			}
		}
	}
}

func TestStartupIsBoundedSkippableAndOptional(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true, NoAnimation: true})
	if m.beginStartup() != nil || m.startup.active {
		t.Fatal("animation ignored no-animation option")
	}
	m.options.NoAnimation = false
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("TAPSIFT_REDUCED_MOTION", "")
	if m.beginStartup() == nil || !m.startup.active {
		t.Fatal("animation did not start")
	}
	m.key(tea.KeyPressMsg{Code: '?'})
	if m.startup.active || m.advanceStartup(startupTick{}) != nil {
		t.Fatal("keyboard did not skip the loading mark")
	}
	m.beginStartup()
	m.startup.until = time.Now().Add(-time.Second)
	if m.advanceStartup(startupTick{}) != nil || m.startup.active {
		t.Fatal("animation extended past its deadline")
	}
	t.Setenv("TAPSIFT_REDUCED_MOTION", "1")
	if m.beginStartup() != nil {
		t.Fatal("animation ignored reduced motion")
	}
}
