package tui

import (
	"fmt"
	"os"
	"strings"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type exitConfirmation struct {
	tabID   uint64
	confirm bool
}

type exitSignalMsg struct{ signal os.Signal }

func (w *tabWorkspace) waitExitSignal() tea.Cmd {
	if w.exitSignals == nil {
		return nil
	}
	return func() tea.Msg {
		select {
		case <-w.ctx.Done():
			return nil
		case sig := <-w.exitSignals:
			return exitSignalMsg{sig}
		}
	}
}

func (w *tabWorkspace) handleExitSignal(msg exitSignalMsg) tea.Cmd {
	if msg.signal == syscall.SIGTERM {
		w.traceExit("signal_SIGTERM")
		return w.quit()
	}
	w.traceExit("signal_SIGINT")
	return tea.Batch(w.update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}), w.waitExitSignal())
}

func (m *model) hasActiveWork() bool {
	if m.stream != nil && !m.complete && m.stream.ctx.Err() == nil {
		return true
	}
	if m.appOpBusy || m.lifecycleCancel != nil || m.savePicking || m.saveCapturing || m.save.writing ||
		m.pixels.video != nil || m.pixels.probing || m.preview.automatic || m.preview.busy || m.preview.resume.wanted ||
		!m.offline() && m.loading != "" {
		return true
	}
	for _, recording := range m.recordings {
		select {
		case <-recording.done:
		default:
			return true
		}
	}
	return false
}

func (m *model) requiresExitConfirmation() bool {
	return m.hasActiveWork() || !m.offline() && m.app.Name != ""
}

func (w *tabWorkspace) requestExit(closeTab bool) tea.Cmd {
	if closeTab {
		w.traceExit("request_close_tab")
	} else {
		w.traceExit("request_exit")
	}
	if w.exitPrompt != nil {
		return nil
	}
	confirm := !closeTab
	for index := range w.tabs {
		if (!closeTab || index == w.active) && w.tabs[index].model.requiresExitConfirmation() {
			confirm = true
		}
	}
	if !confirm {
		w.traceExit("exit_without_confirmation")
		if closeTab {
			return w.closeCurrentTab()
		}
		return w.quit()
	}
	w.exitPrompt = &exitConfirmation{}
	w.traceExit("confirmation_opened")
	if closeTab {
		w.exitPrompt.tabID = w.current().id
	}
	child := w.current().model
	child.startup.active = false
	child.hidden = true // Keep queued preview results behind the workspace dialog.
	if child.preview.enabled {
		child.rememberPreviewMotion()
		child.pausePreview(false)
	}
	return routeTabCmd(w.current().id, child.pixelCommands())
}

func (w *tabWorkspace) cancelExit() tea.Cmd {
	w.traceExit("confirmation_canceled")
	w.exitPrompt = nil
	child := w.current().model
	child.hidden = false
	return routeTabCmd(w.current().id, child.resumePreviewMotion())
}

func (w *tabWorkspace) confirmExit() tea.Cmd {
	w.traceExit("confirmation_accepted")
	if w.exitPrompt.tabID == 0 {
		return w.quit()
	}
	if w.current().id != w.exitPrompt.tabID {
		return w.cancelExit()
	}
	w.exitPrompt = nil
	return w.closeCurrentTab()
}

func (w *tabWorkspace) exitKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "n", "N", "ctrl+c":
		return w.cancelExit()
	case "tab", "shift+tab", "left", "right", "up", "down", "ctrl+p", "ctrl+n":
		if w.width >= 24 && w.height >= 9 {
			w.exitPrompt.confirm = !w.exitPrompt.confirm
		} else {
			w.exitPrompt.confirm = false
		}
	case "enter":
		if w.exitPrompt.confirm && w.width >= 24 && w.height >= 9 {
			return w.confirmExit()
		}
		return w.cancelExit()
	case "y", "Y":
		return w.confirmExit()
	}
	return nil
}

func (w *tabWorkspace) exitButtonRegions() (terminalRect, terminalRect) {
	bounds, _, _ := w.exitLayout()
	y := bounds.y + bounds.height - 3
	width := max(0, (bounds.width-2)/2)
	return terminalRect{bounds.x + 1, y, width, 1}, terminalRect{bounds.x + 1 + width, y, bounds.width - 2 - width, 1}
}

func (w *tabWorkspace) exitClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft || w.width < 24 || w.height < 9 {
		return nil
	}
	keep, confirm := w.exitButtonRegions()
	if keep.contains(msg.X, msg.Y) {
		return w.cancelExit()
	}
	if confirm.contains(msg.X, msg.Y) {
		return w.confirmExit()
	}
	return nil
}

func (w *tabWorkspace) exitLayout() (terminalRect, string, []string) {
	title := "Exit TapSift?"
	active := 0
	for _, tab := range w.tabs {
		if tab.model.hasActiveWork() {
			active++
		}
	}
	plural := ""
	if active != 1 {
		plural = "s"
	}
	text := fmt.Sprintf("%d active session%s will stop. Unsaved logs will be lost. Saved history is kept.", active, plural)
	if active == 0 {
		text = "Exit will close this workspace. Unsaved logs will be lost. Saved history is kept."
	}
	if len(w.tabs) > 1 {
		text += " This includes background tabs."
	}
	if w.exitPrompt.tabID != 0 {
		title = "Close this session?"
		text = "This session is running. Its capture and recording will stop. Unsaved logs will be lost. Other tabs keep running."
		if !w.current().model.hasActiveWork() {
			text = "This device/app session is still open. Unsaved logs will be lost. Saved history is kept. Other tabs keep running."
		}
	}
	width := min(70, max(1, w.width-2))
	lines := strings.Split(lipgloss.Wrap(text, max(1, width-4), ""), "\n")
	height := min(max(1, w.height-2), 7+len(lines))
	return terminalRect{(w.width - width) / 2, (w.height - height) / 2, width, height}, title, lines
}

func (w *tabWorkspace) exitView(background string) string {
	lines := strings.Split(ansi.Strip(background), "\n")
	for index := range lines {
		lines[index] = backgroundDim.Render(lines[index])
	}
	canvas := lipgloss.NewCanvas(w.width, w.height)
	if w.width < 24 || w.height < 9 {
		content := warning.Render(col("Exit? y confirm · Esc keep", w.width))
		canvas.Compose(lipgloss.NewCompositor(lipgloss.NewLayer(strings.Join(lines, "\n")), lipgloss.NewLayer(content).Y(w.height/2).Z(1)))
		return canvas.Render()
	}
	bounds, title, body := w.exitLayout()
	inner := bounds.width - 2
	box := make([]string, bounds.height)
	box[0] = divider.Render("╭" + strings.Repeat("─", inner) + "╮")
	for row := 1; row < len(box)-1; row++ {
		box[row] = modalLine(ink, "", inner)
	}
	box[1] = modalLine(accent, title, inner)
	for index, line := range body[:min(len(body), max(0, len(box)-6))] {
		box[index+3] = modalLine(ink, line, inner)
	}
	keepStyle, confirmStyle := selected.Bold(true), ink.Background(modalBackground)
	if w.exitPrompt.confirm {
		keepStyle, confirmStyle = ink.Background(modalBackground), selected.Bold(true)
	}
	keep, confirm := w.exitButtonRegions()
	label := "Exit"
	if w.exitPrompt.tabID != 0 {
		label = "Close session"
	}
	box[len(box)-3] = keepStyle.Render(col(" Keep running", keep.width)) + confirmStyle.Render(col(" "+label, confirm.width))
	box[len(box)-2] = modalLine(muted, "Tab choose · Enter select · Esc cancel", inner)
	for row := 1; row < len(box)-1; row++ {
		box[row] = divider.Render("│") + box[row] + divider.Render("│")
	}
	box[len(box)-1] = divider.Render("╰" + strings.Repeat("─", inner) + "╯")
	canvas.Compose(lipgloss.NewCompositor(lipgloss.NewLayer(strings.Join(lines, "\n")), lipgloss.NewLayer(strings.Join(box, "\n")).X(bounds.x).Y(bounds.y).Z(1)))
	return canvas.Render()
}
