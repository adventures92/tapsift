package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/charmbracelet/x/ansi"
)

func finishPreviewFixtureQuit(t *testing.T, m *model) {
	t.Helper()
	w := &tabWorkspace{ctx: m.ctx, tabs: []sessionTab{{id: 1, model: m, cancel: func() {}}}}
	w.quit() // Test final teardown after the workspace has accepted exit.
	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})
}

func TestExitRequestsKeepActiveCaptureUntilConfirmation(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{{Code: 'q', Text: "q"}, {Code: 'c', Mod: tea.ModCtrl}, {Code: 'w', Mod: tea.ModCtrl}} {
		t.Run(key.String(), func(t *testing.T) {
			w := fixtureTabs(t)
			tab := *w.current()
			startTabFixtureCapture(t, tab, "active")
			w.Update(key)
			if w.exitPrompt == nil || w.exitPrompt.confirm || w.quitting || tab.model.stream.ctx.Err() != nil || tab.model.recording.isStopped() {
				t.Fatal("exit request stopped active work or defaulted to exit")
			}
			w.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
			if w.exitPrompt == nil || w.quitting {
				t.Fatal("repeated quit bypassed confirmation")
			}
			w.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if w.exitPrompt != nil || w.quitting || tab.model.hidden || tab.model.stream.ctx.Err() != nil || tab.model.recording.isStopped() {
				t.Fatal("default Enter did not keep the capture running")
			}
			w.Update(key)
			w.Update(tea.KeyPressMsg{Code: tea.KeyTab})
			w.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if !w.quitting || tab.model.ctx.Err() == nil || !tab.model.recording.isStopped() {
				t.Fatal("confirmed exit did not stop the capture and recording")
			}
		})
	}
}

func TestRepeatedInterruptSignalsKeepCaptureUntilConfirmation(t *testing.T) {
	w := fixtureTabs(t)
	tab := *w.current()
	startTabFixtureCapture(t, tab, "signals")
	signals := make(chan os.Signal, 1)
	w.exitSignals = signals
	wait := w.waitExitSignal()
	for index := range 4 {
		signals <- os.Interrupt
		_, wait = w.Update(wait())
		if (w.exitPrompt != nil) != (index%2 == 0) || w.quitting || tab.model.stream.ctx.Err() != nil || tab.model.recording.isStopped() {
			t.Fatal("interrupt stopped work or failed to alternate confirmation and cancel")
		}
		if wait == nil {
			t.Fatal("interrupt listener was not rearmed")
		}
	}
	signals <- syscall.SIGTERM
	w.Update(wait())
	if !w.quitting || tab.model.ctx.Err() == nil || !tab.model.recording.isStopped() {
		t.Fatal("termination signal did not clean up the workspace")
	}
}

func TestExitIncludesBackgroundCaptureAndPreservesEditorOnCancel(t *testing.T) {
	w := fixtureTabs(t)
	background := *w.current()
	startTabFixtureCapture(t, background, "background")
	w.performTabAction(tabNew)
	current := w.current()
	current.model.open(overlaySearch)
	current.model.input = "draft filter"
	w.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if w.exitPrompt == nil || !strings.Contains(ansi.Strip(w.View().Content), "1 active session") {
		t.Fatal("background capture was omitted from exit warning")
	}
	w.Update(tabMsg{background.id, captured{generation: background.model.generation, events: []logcat.Event{{Message: "during confirmation"}}}})
	w.Update(tea.PasteMsg{Content: "should not reach editor"})
	w.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	w.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if len(w.tabs) != 2 || current.model.viewOverlay != overlaySearch || current.model.input != "draft filter" || background.model.store.Len() != 1 || background.model.stream.ctx.Err() != nil {
		t.Fatal("confirmation stopped background capture, changed tabs or altered the editor")
	}
}

func TestCloseActiveTabConfirmsOnlyThatTab(t *testing.T) {
	w := fixtureTabs(t)
	first := *w.current()
	startTabFixtureCapture(t, first, "first")
	w.performTabAction(tabNew)
	second := *w.current()
	second.model.open(overlayNone)
	startTabFixtureCapture(t, second, "second")
	w.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	w.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	if w.exitPrompt == nil || w.exitPrompt.tabID != second.id || len(w.tabs) != 2 {
		t.Fatal("closing an active tab skipped confirmation")
	}
	w.Update(tea.MouseClickMsg{X: 1, Y: 0, Button: tea.MouseLeft})
	if w.current().id != second.id {
		t.Fatal("tab bar click escaped confirmation")
	}
	_, confirm := w.exitButtonRegions()
	w.Update(tea.MouseClickMsg{X: confirm.x, Y: confirm.y, Button: tea.MouseLeft})
	if len(w.tabs) != 1 || w.current().id != first.id || first.model.ctx.Err() != nil || second.model.ctx.Err() == nil || w.quitting {
		t.Fatal("confirmed tab close affected another session")
	}
}

func TestQuitCommandDoesNotStopPreviewBeforeConfirmation(t *testing.T) {
	w := fixtureTabs(t)
	m := pixelModel(t)
	startDemoPixels(t, m)
	w.tabs[0].model = m
	stream := m.pixels.video
	raw := m.pixelCommands()().(tea.RawMsg)
	w.Update(routeTabCmd(w.current().id, m.perform(actionQuit))())
	if w.exitPrompt == nil || w.quitting || m.quitting || !m.preview.enabled || !m.preview.resume.wanted || stream.ctx.Err() == nil || fmt.Sprint(raw.Msg) != "" {
		t.Fatal("command quit skipped confirmation or failed to suspend preview safely")
	}
	w.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if w.exitPrompt != nil || m.hidden || m.pixels.video == nil || m.pixels.video == stream {
		t.Fatal("cancel did not resume preview on the same source")
	}
}

func TestExitProtectsPendingWorkAndFitsSmallWindows(t *testing.T) {
	for _, size := range []tea.WindowSizeMsg{{Width: 1, Height: 1}, {Width: 23, Height: 8}, {Width: 40, Height: 12}, {Width: 80, Height: 24}} {
		w := fixtureTabs(t)
		m := w.current().model
		m.appOpBusy = true
		w.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
		w.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		w.Update(size)
		if w.exitPrompt == nil {
			t.Fatal("in-flight app action did not request confirmation")
		}
		lines := strings.Split(w.View().Content, "\n")
		if len(lines) > size.Height {
			t.Fatal("confirmation exceeded terminal height")
		}
		for _, line := range lines {
			if lipgloss.Width(line) > size.Width {
				t.Fatal("confirmation exceeded terminal width")
			}
		}
		w.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		if w.exitPrompt != nil || w.quitting || !m.appOpBusy {
			t.Fatal("Ctrl+C inside confirmation did not keep work running")
		}
	}
}

func TestWorkspaceExitAlwaysConfirms(t *testing.T) {
	for _, source := range []string{"empty", "demo", "file", "history"} {
		for _, key := range []tea.KeyPressMsg{{Code: 'q', Text: "q"}, {Code: 'c', Mod: tea.ModCtrl}, {Code: 'w', Mod: tea.ModCtrl}} {
			t.Run(source+"/"+key.String(), func(t *testing.T) {
				w := fixtureTabs(t)
				m := w.current().model
				m.options.Demo = source == "demo"
				m.replaying = source == "history"
				if source == "file" {
					m.options.File = "synthetic.log"
				}
				if source != "empty" {
					m.complete = true
					m.store.Add(logcat.Event{Message: "completed evidence"})
				}
				w.Update(key)
				if w.quitting || w.exitPrompt == nil {
					t.Fatal("workspace exited without confirmation")
				}
				w.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				if w.quitting || w.exitPrompt != nil {
					t.Fatal("default Enter did not keep workspace open")
				}
				w.Update(key)
				w.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
				if !w.quitting {
					t.Fatal("confirmed exit did not close workspace")
				}
			})
		}
	}
}

func TestExitProtectsDeviceSessionAfterCaptureStops(t *testing.T) {
	for _, state := range []string{"ended with logs", "ended without logs", "canceled stream"} {
		for _, key := range []tea.KeyPressMsg{{Code: 'q', Text: "q"}, {Code: 'c', Mod: tea.ModCtrl}, {Code: 'w', Mod: tea.ModCtrl}} {
			t.Run(state+"/"+key.String(), func(t *testing.T) {
				w := fixtureTabs(t)
				m := w.current().model
				m.options.Demo = false
				m.device = adb.Device{Serial: "synthetic-usb", State: "device"}
				m.app = adb.Package{Name: "com.example.synthetic"}
				ctx, cancel := context.WithCancel(m.ctx)
				t.Cleanup(cancel)
				m.stream = &capture{ctx: ctx, cancel: cancel}
				if state == "canceled stream" {
					cancel()
				} else {
					msg := captured{generation: m.generation, done: true, err: errors.New("synthetic disconnect")}
					if state == "ended with logs" {
						msg.events = []logcat.Event{{Message: "retained evidence"}}
					}
					m.applyCapture(msg)
				}
				if m.hasActiveWork() {
					t.Fatal("fixture still has active work")
				}
				w.Update(key)
				if w.quitting || w.exitPrompt == nil {
					t.Fatal("stopped device session exited without confirmation")
				}
				if text := ansi.Strip(w.View().Content); strings.Contains(text, "0 active sessions will stop") {
					t.Fatal("stopped session warning claims active work")
				}
				w.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				if w.quitting || w.exitPrompt != nil || state == "ended with logs" && m.store.Len() != 1 {
					t.Fatal("cancel did not preserve stopped session")
				}
				w.Update(key)
				w.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
				if !w.quitting {
					t.Fatal("confirmed exit did not close the stopped session")
				}
			})
		}
	}
}

func TestExitProtectsStoppedDeviceSessionInBackground(t *testing.T) {
	w := fixtureTabs(t)
	m := w.current().model
	m.options.Demo = false
	m.app = adb.Package{Name: "com.example.synthetic"}
	m.complete = true
	w.performTabAction(tabNew)
	w.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if w.quitting || w.exitPrompt == nil {
		t.Fatal("stopped background device session was ignored")
	}
	w.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	w.performTabAction(tabPrevious)
	w.current().model.open(overlayNone)
	w.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	if w.exitPrompt == nil || w.exitPrompt.tabID != w.current().id || len(w.tabs) != 2 {
		t.Fatal("closing a stopped device tab skipped confirmation")
	}
	w.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if len(w.tabs) != 1 || w.quitting {
		t.Fatal("closing the stopped tab affected another session")
	}
}

func TestPendingRecordingFlushRequiresConfirmation(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	done := make(chan struct{})
	m.recordings = []*recording{{done: done, stopped: true}}
	if !m.hasActiveWork() {
		t.Fatal("pending history flush was ignored")
	}
	close(done)
	if m.hasActiveWork() {
		t.Fatal("completed history flush was treated as active")
	}
}

func TestLastTabCloseConfirmsPendingOperations(t *testing.T) {
	for _, operation := range []string{"app action", "save picker", "screenshot", "file write"} {
		t.Run(operation, func(t *testing.T) {
			w := fixtureTabs(t)
			m := w.current().model
			var busy *bool
			switch operation {
			case "app action":
				busy = &m.appOpBusy
			case "save picker":
				busy = &m.savePicking
			case "screenshot":
				busy = &m.saveCapturing
			case "file write":
				busy = &m.save.writing
			}
			*busy = true
			w.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
			if w.exitPrompt == nil || w.quitting || m.ctx.Err() != nil {
				t.Fatal("last-tab close did not confirm pending work")
			}
			w.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if w.exitPrompt != nil || w.quitting || !*busy || m.ctx.Err() != nil {
				t.Fatal("default Enter interrupted pending work")
			}
			w.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
			w.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
			if !w.quitting || m.ctx.Err() == nil {
				t.Fatal("confirmed last-tab close did not exit")
			}
		})
	}
}

func TestCancelExitPreservesManualSnapshot(t *testing.T) {
	w := fixtureTabs(t)
	m := demoPreviewModel(t)
	w.tabs[0].model = m
	m.Update(m.togglePreview()())
	frame, rendered, capturedAt := m.preview.frame, m.preview.rendered, m.preview.capturedAt
	m.appOpBusy = true
	w.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if w.exitPrompt == nil {
		t.Fatal("pending action did not ask for confirmation")
	}
	_, cmd := w.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd != nil || m.preview.frame != frame || !m.preview.capturedAt.Equal(capturedAt) || len(m.preview.rendered) != len(rendered) || m.preview.busy || m.preview.resume.wanted {
		t.Fatal("cancel discarded or recaptured the manual screenshot")
	}
}

func TestSmallExitDialogCannotConfirmHiddenSelection(t *testing.T) {
	w := fixtureTabs(t)
	tab := *w.current()
	startTabFixtureCapture(t, tab, "live")
	w.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	w.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	w.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if !w.exitPrompt.confirm {
		t.Fatal("fixture did not select Exit")
	}
	w.Update(tea.WindowSizeMsg{Width: 20, Height: 6})
	w.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if w.quitting || w.exitPrompt != nil || tab.model.stream.ctx.Err() != nil {
		t.Fatal("Enter confirmed an invisible Exit selection")
	}
	w.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	w.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if w.exitPrompt.confirm {
		t.Fatal("tiny dialog allowed an invisible selection")
	}
	w.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if !w.quitting {
		t.Fatal("advertised Y confirmation did not work in the tiny dialog")
	}
}
