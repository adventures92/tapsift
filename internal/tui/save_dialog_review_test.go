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
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/adventures92/tapsift/internal/mirror"
	"github.com/charmbracelet/x/ansi"
)

func TestSaveReviewRejectsPreparedScreenshotAfterLiveEOF(t *testing.T) {
	m := reviewLiveSaveModel(t)
	m.setSaveDialog(pendingSave{kind: saveImage})
	m.saveCapturing = true
	data, err := encodeSaveImage(t.Context(), mirror.DemoImage(), maxSavedPNGSize)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := newPendingImageSave(data, time.Now(), "")
	if err != nil {
		t.Fatal(err)
	}
	msg := imageSavePrepared{
		request: m.saveRequest, generation: m.generation, target: m.activeTargetID,
		transport: m.device.TransportID, save: prepared,
	}
	m.Update(captured{generation: m.generation, done: true})
	if m.stream != nil || m.generation != msg.generation || m.activeTargetID != msg.target || m.device.TransportID != msg.transport {
		t.Fatal("fixture did not simulate stream EOF with unchanged source identity")
	}
	m.Update(msg)
	if m.viewOverlay != overlaySave || m.save.err == nil || !strings.Contains(m.save.err.Error(), "capture source changed") {
		t.Fatalf("stale screenshot was not rejected in the open dialog: %v", m.save.err)
	}
	if m.saveCapturing || len(m.save.image) != 0 || m.save.path != "" || m.input != "" || m.canType() {
		t.Fatal("stale screenshot populated a writable destination")
	}
}

func TestSaveReviewFailedFreshCaptureHasCloseOnly(t *testing.T) {
	t.Setenv("TEA_TRACE", "")
	m := reviewLiveSaveModel(t)
	cmd := m.openImageSave()
	if cmd == nil || !m.saveCapturing {
		t.Fatal("fresh screenshot capture was not started")
	}
	msg := cmd().(imageSavePrepared)
	if msg.err == nil {
		t.Fatal("the intentionally missing ADB executable did not fail")
	}
	m.Update(msg)
	rendered := ansi.Strip(m.View().Content)
	if !strings.Contains(rendered, "Screenshot unavailable") || !strings.Contains(rendered, "[ Close ]") {
		t.Fatal("capture failure did not show a closeable error")
	}
	for _, unwanted := range []string{"0×0", "Destination", "Path ›", "[ Save ]"} {
		if strings.Contains(rendered, unwanted) {
			t.Errorf("capture failure exposed an inactive field: %q", unwanted)
		}
	}
	m.Update(tea.PasteMsg{Content: "fixture.png"})
	if m.input != "" || m.canType() {
		t.Fatal("failed capture accepted a destination")
	}
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || m.viewOverlay != overlayNone {
		t.Fatal("Enter did not close the failed capture dialog")
	}
}

func TestSaveReviewEveryRenderedButtonCellHasItsAction(t *testing.T) {
	for _, test := range []struct {
		name, label string
		setup       func(*model)
	}{
		{name: "save", label: "[ Save ]"},
		{name: "cancel draft", label: "[ Cancel ]"},
		{name: "cancel capture", label: "[ Cancel ]", setup: func(m *model) {
			m.save.kind, m.saveCapturing = saveImage, true
		}},
		{name: "close success", label: "[ Close ]", setup: func(m *model) {
			m.save.result = m.input
		}},
		{name: "close failure", label: "[ Close ]", setup: func(m *model) {
			m.save.kind = saveImage
			m.save.err = fmt.Errorf("synthetic capture failure")
			m.input = ""
		}},
	} {
		for cell := range lipgloss.Width(test.label) {
			t.Run(fmt.Sprintf("%s/%d", test.name, cell), func(t *testing.T) {
				m := newModel(t.Context(), Options{Demo: true})
				m.Update(tea.WindowSizeMsg{Width: 36, Height: 18})
				path := filepath.Join(t.TempDir(), "fixture.log")
				m.setSaveDialog(pendingSave{kind: saveLogs, path: path, count: 1, events: []logcat.Event{{Raw: "synthetic"}}})
				if test.setup != nil {
					test.setup(m)
				}
				t.Cleanup(func() {
					if err := m.finishSaves(); err != nil {
						t.Error(err)
					}
				})
				layout := m.modalLayout()
				rendered := ansi.Strip(m.modal(layout))
				if got := strings.Count(rendered, test.label); got != 1 {
					t.Fatalf("rendered %d copies of mouse action %q, want one", got, test.label)
				}
				footer := strings.Split(rendered, "\n")[layout.footerY()-layout.bounds.y]
				index := strings.Index(footer, test.label)
				if index < 0 {
					t.Fatal("mouse label was outside the clickable footer")
				}
				column := layout.bounds.x + lipgloss.Width(footer[:index]) + cell
				handled, cmd := m.modalClick(column, layout.footerY())
				if !handled {
					t.Fatalf("click on rendered label %q was not handled", test.label)
				}
				if test.name == "save" {
					if cmd == nil || !m.save.writing || m.viewOverlay != overlaySave {
						t.Fatal("click on Save did not start the pending write")
					}
					result := cmd().(saveFinished)
					m.Update(result)
					if result.err != nil || m.save.result != path {
						t.Fatalf("click on Save did not complete the selected file: %v", result.err)
					}
					return
				}
				if cmd != nil || m.viewOverlay != overlayNone || m.save.kind != 0 || m.saveCapturing {
					t.Fatalf("click on %q did not dismiss the dialog", test.label)
				}
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("click on %q wrote a file: %v", test.label, err)
				}
			})
		}
	}
}

func reviewLiveSaveModel(t *testing.T) *model {
	t.Helper()
	m := fixtureLiveModel()
	m.ctx = t.Context()
	m.device = adb.Device{Serial: "fixture", State: "device", TransportID: "7"}
	m.activeTargetID = "android:fixture"
	client, err := adb.New(filepath.Join(t.TempDir(), "missing-adb")).WithTransportID("7")
	if err != nil {
		t.Fatal(err)
	}
	m.client = client
	ctx, cancel := context.WithCancel(t.Context())
	m.stream = &capture{ctx: ctx, cancel: cancel}
	t.Cleanup(cancel)
	t.Cleanup(func() {
		if err := m.finishSaves(); err != nil {
			t.Error(err)
		}
	})
	return m
}
