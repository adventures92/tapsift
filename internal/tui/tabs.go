package tui

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/history"
	"github.com/adventures92/tapsift/internal/mirror"
	"github.com/adventures92/tapsift/internal/preferences"
)

const maxSessionTabs = 4

type tabAction uint8

const (
	tabNew tabAction = iota
	tabNext
	tabPrevious
	tabClose
	tabQuit
)

func requestTabAction(action tabAction) tea.Cmd { return func() tea.Msg { return action } }

type tabMsg struct {
	id  uint64
	msg tea.Msg
}

type sessionTab struct {
	id     uint64
	model  *model
	cancel context.CancelFunc
}

type tabWorkspace struct {
	ctx           context.Context
	options       Options
	tabs          []sessionTab
	active        int
	width, height int
	nextTabID     uint64
	imageID       uint32
	config        preferences.Config
	quitting      bool
	exitPrompt    *exitConfirmation
	exitTrace     *exitTrace
	exitSignals   <-chan os.Signal

	closingTabs     atomic.Int32
	captureGate     sync.Mutex
	appMutationGate chan struct{}
	cleanup         sync.WaitGroup
	cleanupMu       sync.Mutex
	cleanupErr      error
	pendingImage    map[uint32]struct{}
}

func newTabWorkspace(ctx context.Context, options Options) *tabWorkspace {
	w := &tabWorkspace{ctx: ctx, options: options, width: 100, height: 28, imageID: rand.Uint32() | 1<<30, appMutationGate: make(chan struct{}, 1)}
	w.appendTab(options)
	w.config = w.current().model.config
	w.updateSummary()
	return w
}

func (w *tabWorkspace) current() *sessionTab { return &w.tabs[w.active] }

func (w *tabWorkspace) appendTab(options Options) {
	ctx, cancel := context.WithCancel(w.ctx)
	child := newModel(ctx, options)
	child.width, child.height = w.width, max(1, w.height-1)
	child.originY, child.hidden = 1, len(w.tabs) != 0
	child.imageIDAllocator = w.nextImageID
	child.captureGate = &w.captureGate
	child.appMutationGate = w.appMutationGate
	w.nextTabID++
	w.tabs = append(w.tabs, sessionTab{id: w.nextTabID, model: child, cancel: cancel})
}

func (w *tabWorkspace) nextImageID() uint32 {
	w.imageID++
	if w.imageID == 0 {
		w.imageID++
	}
	return w.imageID
}

func (w *tabWorkspace) Init() tea.Cmd {
	tab := w.current()
	cmd := tab.model.Init()
	w.config = tab.model.config
	w.updateSummary()
	return tea.Batch(routeTabCmd(tab.id, cmd), w.waitExitSignal())
}

// Batch commands can contain a mixture of capture, timer, and terminal messages.
// Each result must carry the ID of the tab that started it.
func routeTabCmd(id uint64, cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		switch msg := cmd().(type) {
		case nil:
			return nil
		case tea.BatchMsg:
			cmds := make([]tea.Cmd, 0, len(msg))
			for _, child := range msg {
				if routed := routeTabCmd(id, child); routed != nil {
					cmds = append(cmds, routed)
				}
			}
			return tea.BatchMsg(cmds)
		default:
			return tabMsg{id, msg}
		}
	}
}

func (w *tabWorkspace) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "q", "ctrl+c", "ctrl+w":
			w.traceExit("key_" + key.String())
		}
	}
	if raw, ok := msg.(tea.RawMsg); ok {
		if deletion, ok := raw.Msg.(tabImageDeletes); ok {
			for _, id := range deletion {
				delete(w.pendingImage, id)
			}
		}
		return w, nil
	}
	if w.quitting {
		return w, nil
	}
	cmd := w.update(msg)
	w.updateSummary()
	return w, cmd
}

func (w *tabWorkspace) update(msg tea.Msg) tea.Cmd {
	if sig, ok := msg.(exitSignalMsg); ok {
		return w.handleExitSignal(sig)
	}
	if w.exitPrompt != nil {
		switch input := msg.(type) {
		case tea.KeyPressMsg:
			return w.exitKey(input)
		case tea.MouseClickMsg:
			return w.exitClick(input)
		case tea.MouseWheelMsg, tea.PasteMsg:
			return nil
		}
	}
	switch msg := msg.(type) {
	case tabMsg:
		index := slices.IndexFunc(w.tabs, func(tab sessionTab) bool { return tab.id == msg.id })
		if index < 0 {
			return nil
		}
		switch inner := msg.msg.(type) {
		case tea.RawMsg:
			// The child payload revalidates its epoch and visibility at delivery.
			return func() tea.Msg { return inner }
		case tabAction:
			if index == w.active && w.exitPrompt == nil {
				return w.performTabAction(inner)
			}
			return nil
		default:
			return w.updateChild(&w.tabs[index], inner)
		}
	case tea.WindowSizeMsg:
		w.width, w.height = max(1, msg.Width), max(1, msg.Height)
		msg.Width, msg.Height = w.width, max(1, w.height-1)
		var cmds []tea.Cmd
		for i := range w.tabs {
			cmds = append(cmds, w.updateChild(&w.tabs[i], msg))
		}
		return tea.Batch(cmds...)
	case tea.MouseClickMsg:
		if msg.Y == 0 {
			if msg.Button == tea.MouseLeft {
				return w.clickTabBar(msg.X)
			}
			return nil
		}
		msg.Y--
		return w.updateChild(w.current(), msg)
	case tea.MouseWheelMsg:
		if msg.Y == 0 {
			return nil
		}
		msg.Y--
		return w.updateChild(w.current(), msg)
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c":
			return w.requestExit(false)
		case "ctrl+t":
			return w.performTabAction(tabNew)
		case "ctrl+w":
			return w.performTabAction(tabClose)
		}
		if w.current().model.viewOverlay == overlayNone {
			switch msg.String() {
			case "q":
				return w.requestExit(false)
			case "]":
				return w.performTabAction(tabNext)
			case "[":
				return w.performTabAction(tabPrevious)
			}
		}
	}
	return w.updateChild(w.current(), msg)
}

func (w *tabWorkspace) updateChild(tab *sessionTab, msg tea.Msg) tea.Cmd {
	child := tab.model
	child.config = w.config
	_, cmd := child.Update(msg)
	w.config = child.config
	if child.quitting {
		return w.quit()
	}
	return routeTabCmd(tab.id, cmd)
}

func (w *tabWorkspace) tabChangeAllowed() bool {
	m := w.current().model
	if m.savePicking || m.saveCapturing || m.save.writing {
		m.status = "Finish or cancel the current save before changing tabs"
		return false
	}
	if m.appOpBusy {
		m.status = "Wait for the current app action before changing tabs"
		return false
	}
	return true
}

func (w *tabWorkspace) performTabAction(action tabAction) tea.Cmd {
	if w.exitPrompt != nil {
		return nil
	}
	if action == tabQuit || action == tabClose && len(w.tabs) == 1 {
		return w.requestExit(false)
	}
	if !w.tabChangeAllowed() {
		return nil
	}
	switch action {
	case tabNew:
		m := w.current().model
		if len(w.tabs) >= maxSessionTabs {
			m.status = "Four tabs maximum · Ctrl+W closes the current tab"
			return nil
		}
		if len(w.tabs)+int(w.closingTabs.Load()) >= maxSessionTabs {
			m.status = "A tab is still closing · try again when it finishes"
			return nil
		}
		options := w.options
		options.App, options.Device, options.Save = "", "", false
		w.appendTab(options)
		switching := w.activate(len(w.tabs) - 1)
		tab := w.current()
		child := tab.model
		var init tea.Cmd
		if options.File != "" || options.Session != "" {
			init = child.Init()
		} else {
			init = child.openDevicePicker() // the logo plays once, at launch, not per tab
		}
		return tea.Batch(switching, routeTabCmd(tab.id, init))
	case tabNext:
		return w.activate((w.active + 1) % len(w.tabs))
	case tabPrevious:
		return w.activate((w.active + len(w.tabs) - 1) % len(w.tabs))
	case tabClose:
		return w.requestExit(true)
	}
	return nil
}

func (w *tabWorkspace) closeCurrentTab() tea.Cmd {
	index := w.active
	closed := w.tabs[index]
	w.tabs = slices.Delete(w.tabs, index, index+1)
	w.active = min(index, len(w.tabs)-1)
	return tea.Batch(w.closeTab(closed), w.showCurrent())
}

func (w *tabWorkspace) activate(index int) tea.Cmd {
	if index == w.active {
		return nil
	}
	old := w.current()
	child := old.model
	child.hidden = true
	if child.preview.enabled {
		child.rememberPreviewMotion()
		child.pausePreview(true)
	}
	suspend := routeTabCmd(old.id, child.pixelCommands())
	w.active = index
	return tea.Batch(suspend, w.showCurrent())
}

func (w *tabWorkspace) showCurrent() tea.Cmd {
	tab := w.current()
	tab.model.hidden, tab.model.config = false, w.config
	return routeTabCmd(tab.id, tab.model.resumePreviewMotion())
}

func (w *tabWorkspace) quit() tea.Cmd {
	w.traceExit("quit")
	cmd := w.stopAll()
	return tea.Sequence(cmd, tea.Quit)
}

func (w *tabWorkspace) stopAll() tea.Cmd {
	w.quitting = true
	w.exitPrompt = nil
	var deletes tabImageDeletes
	for _, tab := range w.tabs {
		deletes = append(deletes, w.stopTab(tab)...)
	}
	w.tabs = nil
	return w.queueDeletes(deletes)
}

func (w *tabWorkspace) closeTab(tab sessionTab) tea.Cmd { return w.queueDeletes(w.stopTab(tab)) }

func (w *tabWorkspace) stopTab(tab sessionTab) tabImageDeletes {
	child := tab.model
	child.hidden = true
	tab.cancel()
	child.closePreview()
	child.cancelAppOperation()
	child.cancelTargetWait()
	if child.saveCancel != nil {
		child.saveCancel()
	}
	if child.recording != nil {
		child.recording.stop(history.StatusInterrupted)
	}
	ids := tabImageDeletes(child.pixels.ownedIDs)
	child.pixels.ownedIDs = nil
	w.closingTabs.Add(1)
	w.cleanup.Go(func() {
		defer w.closingTabs.Add(-1)
		w.finishTab(child)
	})
	return ids
}

func (w *tabWorkspace) finishTab(child *model) {
	for _, finish := range []func() error{child.finishCaptures, child.finishVideo, child.finishSaves, child.finishAppOperations, child.finishRecordings} {
		if err := finish(); err != nil {
			w.cleanupMu.Lock()
			if w.cleanupErr == nil {
				w.cleanupErr = err
			}
			w.cleanupMu.Unlock()
		}
	}
}

// Close finishes tab-owned workers after the Bubble Tea program exits.
func (w *tabWorkspace) Close() error {
	w.stopAll()
	w.cleanup.Wait()
	return w.cleanupErr
}

type tabImageDeletes []uint32

func (ids tabImageDeletes) String() string {
	var out strings.Builder
	for _, id := range ids {
		out.WriteString(mirror.KittyDelete(id))
	}
	return out.String()
}

func (w *tabWorkspace) queueDeletes(ids tabImageDeletes) tea.Cmd {
	if len(ids) == 0 {
		return nil
	}
	if w.pendingImage == nil {
		w.pendingImage = make(map[uint32]struct{})
	}
	for _, id := range ids {
		w.pendingImage[id] = struct{}{}
	}
	return tea.Raw(ids)
}

// TerminalCleanup returns deletions that Bubble Tea did not deliver before exit.
func (w *tabWorkspace) TerminalCleanup() string {
	ids := make(tabImageDeletes, 0, len(w.pendingImage))
	for id := range w.pendingImage {
		ids = append(ids, id)
	}
	return ids.String()
}

func (w *tabWorkspace) View() tea.View {
	if len(w.tabs) == 0 {
		view := tea.NewView("")
		view.AltScreen = true
		return view
	}
	current := w.current().model
	if current.startup.active {
		if splash, ok := current.startupScreen(w.width, w.height); ok {
			view := current.View()
			view.Content, view.Cursor = splash, nil
			if w.exitPrompt != nil {
				view.Content = w.exitView(view.Content)
			}
			return view
		}
	}
	view := current.View()
	bar := w.tabBar()
	if w.height <= 1 {
		view.Content, view.Cursor = bar, nil
	} else {
		view.Content = bar + "\n" + view.Content
		if view.Cursor != nil {
			cursor := *view.Cursor
			cursor.Y++
			view.Cursor = &cursor
		}
	}
	if w.exitPrompt != nil {
		view.Content = w.exitView(view.Content)
		view.Cursor = nil
	}
	return view
}

func (w *tabWorkspace) tabBar() string {
	width, plus := w.tabBarWidths()
	brand := w.brandWidth()
	var out strings.Builder
	if brand > 0 {
		label := " " + w.current().model.brandMark() + " TapSift ▾"
		if brand < 14 {
			label = w.current().model.brandMark() + "TapSift ▾"
		}
		out.WriteString(accent.Render(col(label, brand)))
	}
	if width == 0 {
		return out.String() + accent.Render(col("+", plus))
	}
	for index, tab := range w.tabs {
		text := col(fmt.Sprintf(" %d %s ", index+1, tab.label(true)), width)
		if index == w.active {
			out.WriteString(selected.Render(text))
		} else {
			out.WriteString(muted.Render(text))
		}
		out.WriteByte(' ')
	}
	if plus > 0 {
		out.WriteString(accent.Render(col(" + ", plus)))
	}
	return out.String()
}

func (w *tabWorkspace) tabBarWidths() (width, plus int) {
	available := max(0, w.width-w.brandWidth())
	plus = min(3, available)
	width = min(34, max(0, (available-plus)/len(w.tabs)-1))
	return width, plus
}

func (w *tabWorkspace) brandWidth() int {
	if w.width >= 48 {
		return 14
	}
	if w.width >= 24 {
		return 10
	}
	return 0
}

func (w *tabWorkspace) clickTabBar(x int) tea.Cmd {
	width, plus := w.tabBarWidths()
	if !w.tabChangeAllowed() || x < 0 || x >= w.width {
		return nil
	}
	if x < w.brandWidth() {
		key := tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}
		if w.current().model.viewOverlay == overlayPalette {
			key = tea.KeyPressMsg{Code: tea.KeyEscape}
		} else if w.current().model.viewOverlay != overlayNone {
			return nil
		}
		return w.updateChild(w.current(), key)
	}
	x -= w.brandWidth()
	if width == 0 {
		if x < plus {
			return w.performTabAction(tabNew)
		}
		return nil
	}
	end := (width + 1) * len(w.tabs)
	if x >= end && x < end+plus {
		return w.performTabAction(tabNew)
	}
	if x < end && x%(width+1) < width {
		return w.activate(x / (width + 1))
	}
	return nil
}

func (tab sessionTab) label(compact bool) string {
	m := tab.model
	device := strings.ReplaceAll(m.device.Model, "_", " ")
	if device == "" {
		device = m.device.Serial
	}
	app := m.app.Name
	if compact {
		app = app[strings.LastIndex(app, ".")+1:]
	}
	switch {
	case m.replaying:
		return "Replay " + app
	case m.options.File != "":
		return filepath.Base(m.options.File)
	case device != "" && app != "":
		if compact {
			return app + " · " + device
		}
		return device + " · " + app
	case device != "":
		return device
	default:
		return "New session"
	}
}

func (w *tabWorkspace) updateSummary() {
	if len(w.tabs) == 0 {
		return
	}
	summaries := make([]string, 0, len(w.tabs))
	for index, tab := range w.tabs {
		marker := " "
		if index == w.active {
			marker = "▸"
		}
		summaries = append(summaries, fmt.Sprintf("%s %d %s · %s", marker, index+1, tab.label(false), tab.model.captureLabel()))
	}
	w.current().model.tabSummary = summaries
}
