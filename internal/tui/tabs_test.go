package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/history"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/adventures92/tapsift/internal/mirror"
)

func fixtureTabs(t *testing.T) *tabWorkspace {
	t.Helper()
	w := newTabWorkspace(t.Context(), Options{Demo: true, NoAnimation: true, HistoryDir: filepath.Join(t.TempDir(), "history")})
	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})
	return w
}

func TestWorkspacePreservesBackgroundCaptureAndSeparateHistory(t *testing.T) {
	w := fixtureTabs(t)
	first := *w.current()
	firstEvents, firstCmd := startTabFixtureCapture(t, first, "first")
	w.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	second := *w.current()
	if !first.model.hidden || second.model.hidden || second.model.viewOverlay != overlayDevices || first.model.stream.ctx.Err() != nil {
		t.Fatal("opening a tab did not keep the background capture live")
	}
	second.model.open(overlayNone)
	secondEvents, secondCmd := startTabFixtureCapture(t, second, "second")
	firstEvents <- logcat.Event{Tag: "Fixture", Priority: logcat.Info, Message: "first-tab evidence"}
	secondEvents <- logcat.Event{Tag: "Fixture", Priority: logcat.Info, Message: "second-tab evidence"}
	w.Update(firstCmd())
	w.Update(secondCmd())
	if first.model.store.Len() != 1 || first.model.store.Snapshot()[0].Message != "first-tab evidence" || second.model.store.Len() != 1 || second.model.store.Snapshot()[0].Message != "second-tab evidence" {
		t.Fatal("capture command results crossed tab boundaries")
	}
	if strings.Contains(w.View().Content, "first-tab evidence") || !strings.Contains(w.View().Content, "second-tab evidence") {
		t.Fatal("background log records appeared in the foreground view")
	}
	firstID, secondID := first.model.recording.writer.Metadata().ID, second.model.recording.writer.Metadata().ID
	w.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if w.exitPrompt == nil || first.model.ctx.Err() != nil || second.model.ctx.Err() != nil {
		t.Fatal("quit did not ask before stopping active sessions")
	}
	w.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if !w.quitting || first.model.ctx.Err() == nil || second.model.ctx.Err() == nil {
		t.Fatal("global quit left child contexts running")
	}
	repo, err := history.New(w.options.HistoryDir, history.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	for id, message := range map[string]string{firstID: "first-tab evidence", secondID: "second-tab evidence"} {
		session, err := repo.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		if session.Metadata.Status != history.StatusInterrupted || len(session.Records) != 1 || session.Records[0].Event.Message != message {
			t.Fatalf("wrong history for %s: %+v", message, session)
		}
	}
}

func startTabFixtureCapture(t *testing.T, tab sessionTab, label string) (chan logcat.Event, tea.Cmd) {
	t.Helper()
	m := tab.model
	m.device = adb.Device{Serial: "demo-" + label, State: "device"}
	m.app = adb.Package{Name: "dev.example." + label}
	m.activeTargetID = "demo:" + label
	input := make(chan logcat.Event, 1)
	read := m.startCapture(func(ctx context.Context, emit func(logcat.Event) error) error {
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case event := <-input:
				if err := emit(event); err != nil {
					return err
				}
			}
		}
	})
	if m.beginRecording(nil, 0) == nil {
		t.Fatalf("fixture history did not start: %s", m.problem)
	}
	return input, routeTabCmd(tab.id, read)
}

func TestWorkspaceKeysMouseGeometryAndTabLimit(t *testing.T) {
	w := fixtureTabs(t)
	first := *w.current()
	w.Update(tea.WindowSizeMsg{Width: 112, Height: 31})
	slot, _ := w.tabBarWidths()
	w.Update(tea.MouseClickMsg{X: w.brandWidth() + slot + 2, Y: 0, Button: tea.MouseLeft})
	second := *w.current()
	if len(w.tabs) != 2 || second.id == first.id || first.model.height != 30 || second.model.height != 30 || second.model.originY != 1 {
		t.Fatal("tab click or child viewport offset was wrong")
	}
	second.model.open(overlaySearch)
	w.Update(tea.KeyPressMsg{Code: '[', Text: "["})
	w.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if second.model.input != "[q" || w.quitting || w.current().id != second.id {
		t.Fatal("workspace navigation intercepted log-filter text")
	}
	w.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	w.Update(tea.KeyPressMsg{Code: '['})
	if w.current().id != first.id {
		t.Fatal("previous tab shortcut did not switch")
	}
	w.Update(tea.KeyPressMsg{Code: ']'})
	if w.current().id != second.id {
		t.Fatal("next tab shortcut did not switch")
	}
	second.model.savePicking = true
	w.Update(tea.MouseClickMsg{X: w.brandWidth() + 1, Y: 0, Button: tea.MouseLeft})
	w.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	if w.current().id != second.id || len(w.tabs) != 2 || !strings.Contains(second.model.status, "save") {
		t.Fatal("native path selection allowed another tab to take focus")
	}
	second.model.savePicking = false
	w.Update(tea.MouseClickMsg{X: w.brandWidth() + 1, Y: 0, Button: tea.MouseLeft})
	if w.current().id != first.id {
		t.Fatal("clicking an existing tab did not switch after the save picker ended")
	}
	device, _ := first.model.scopeRegions()
	w.Update(tea.MouseClickMsg{X: device.x, Y: device.y + 1, Button: tea.MouseLeft})
	if first.model.viewOverlay != overlayDevices {
		t.Fatal("workspace did not subtract its tab row from child mouse input")
	}
	w.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	deliverTabCommand(t, w, routeTabCmd(first.id, requestTabAction(tabNew)))
	if len(w.tabs) != 3 {
		t.Fatal("the active tab command did not open a session")
	}
	for range maxSessionTabs {
		w.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	}
	if len(w.tabs) != maxSessionTabs || !strings.Contains(w.current().model.status, "maximum") {
		t.Fatal("workspace exceeded the tab limit or hid its reason")
	}
	for _, size := range []tea.WindowSizeMsg{{Width: 1, Height: 1}, {Width: 32, Height: 8}, {Width: 140, Height: 44}} {
		w.Update(size)
		lines := strings.Split(w.View().Content, "\n")
		if len(lines) > size.Height {
			t.Fatalf("workspace rendered %d rows in %d", len(lines), size.Height)
		}
		for _, line := range lines {
			if lipgloss.Width(line) > size.Width {
				t.Fatalf("workspace rendered a line wider than %d", size.Width)
			}
		}
	}
}

func TestWorkspaceRejectsClosedTabResultsAndRoutesNestedBatches(t *testing.T) {
	w := fixtureTabs(t)
	first := *w.current()
	w.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	second := *w.current()
	leaf := func() tea.Msg {
		return captured{generation: first.model.generation, events: []logcat.Event{{Tag: "First", Message: "scoped"}}}
	}
	batch := tea.Batch(leaf, tea.Batch(leaf, requestTabAction(tabNew)))
	deliverTabCommand(t, w, routeTabCmd(first.id, batch))
	if first.model.store.Len() != 2 || second.model.store.Len() != 0 || len(w.tabs) != 2 {
		t.Fatal("nested batch lost scope or executed a hidden tab action")
	}
	w.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	if second.model.ctx.Err() == nil || w.current().id != first.id || len(w.tabs) != 1 {
		t.Fatal("closing the selected tab did not retain the neighboring tab")
	}
	w.Update(tabMsg{second.id, leaf()})
	if first.model.store.Len() != 2 {
		t.Fatal("late completion from a closed tab escaped into another capture")
	}
}

func TestWorkspaceBlocksTabChangesDuringAppActionButAllowsQuit(t *testing.T) {
	w := fixtureTabs(t)
	first := *w.current()
	w.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	active := *w.current()
	active.model.open(overlayNone)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	active.model.appOpBusy, active.model.appOpCancel = true, cancel
	for _, msg := range []tea.Msg{
		tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl},
		tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl},
		tea.KeyPressMsg{Code: '['},
		tea.KeyPressMsg{Code: ']'},
		tea.MouseClickMsg{X: 1, Y: 0, Button: tea.MouseLeft},
		tabMsg{active.id, tabNext},
	} {
		_, cmd := w.Update(msg)
		if cmd != nil || len(w.tabs) != 2 || w.current().id != active.id || ctx.Err() != nil {
			t.Fatalf("%T changed tabs or cancelled the running action", msg)
		}
	}
	if !strings.Contains(active.model.status, "app action") {
		t.Fatal("workspace did not explain why tab changes were blocked")
	}
	w.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if w.exitPrompt == nil || ctx.Err() != nil || w.quitting {
		t.Fatal("quit did not preserve the running action until confirmation")
	}
	w.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if !w.quitting || ctx.Err() == nil || first.model.ctx.Err() == nil || active.model.ctx.Err() == nil {
		t.Fatal("global quit did not cancel the running action and both sessions")
	}
}

func deliverTabCommand(t *testing.T, w *tabWorkspace, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, child := range msg {
			deliverTabCommand(t, w, child)
		}
	case tabMsg:
		_, follow := w.Update(msg)
		deliverTabCommand(t, w, follow)
	default:
		t.Fatalf("expected a scoped completion or batch, got %T", msg)
	}
}

func TestWorkspaceOwnsMirrorImagesAcrossTabs(t *testing.T) {
	w := fixtureTabs(t)
	w.Update(tea.WindowSizeMsg{Width: 140, Height: 34})
	first := *w.current()
	first.model.options.MirrorRenderer = "kitty"
	first.model.device = adb.Device{Serial: "demo-first", State: "device"}
	startDemoPixels(t, first.model)
	firstID := first.model.pixels.imageID
	firstPipeline := first.model.pixels.video
	queued := first.model.pixelCommands()().(tea.RawMsg)
	w.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	second := *w.current()
	if !first.model.preview.resume.wanted || first.model.pixels.video != nil || fmt.Sprint(queued.Msg) != "" {
		t.Fatal("changing tabs left foreground pixels active in a hidden tab")
	}
	second.model.options.MirrorRenderer = "kitty"
	second.model.device = adb.Device{Serial: "demo-second", State: "device"}
	second.model.open(overlayNone)
	startDemoPixels(t, second.model)
	secondID := second.model.pixels.imageID
	select {
	case err := <-firstPipeline.done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("previous foreground Mirror ended with %v", err)
		}
	default:
		t.Fatal("the new foreground Mirror published before the old pipeline ended")
	}
	if firstID == secondID {
		t.Fatal("Mirror IDs collided across tabs")
	}
	w.Update(tea.KeyPressMsg{Code: '['})
	if first.model.pixels.video == nil || second.model.pixels.video != nil || !second.model.preview.resume.wanted {
		t.Fatal("returning to a tab did not resume only its foreground Mirror")
	}
	w.Update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
	w.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	deletes := w.TerminalCleanup()
	if !strings.Contains(deletes, mirror.KittyDelete(firstID)) || strings.Contains(deletes, mirror.KittyDelete(secondID)) {
		t.Fatal("closing a tab did not isolate its terminal image deletion")
	}
}
