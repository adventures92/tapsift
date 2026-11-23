package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/charmbracelet/x/ansi"
)

type destinationChosen struct {
	request   uint64
	path      string
	cancelled bool
	err       error
}

func (m *model) nativeSaveEnabled() bool {
	if m.options.SaveDialog == "terminal" {
		return false
	}
	if m.options.SaveDialog == "native" {
		return true
	}
	return runtime.GOOS == "darwin" && !m.options.Demo && os.Getenv("SSH_CONNECTION") == "" && os.Getenv("SSH_TTY") == "" && os.Getenv("SSH_CLIENT") == ""
}

func (m *model) pickSaveDestination() tea.Cmd {
	if !m.nativeSaveEnabled() {
		return nil
	}
	m.savePicking = true
	ctx, cancel := context.WithTimeout(m.ctx, 5*time.Minute)
	m.saveCancel = cancel
	suggested, kind, request, executable := m.input, m.save.kind, m.saveRequest, m.pickerExecutable
	return m.runSaveCommand(func() tea.Msg {
		path, cancelled, err := chooseSavePath(ctx, suggested, kind, executable)
		return destinationChosen{request, path, cancelled, err}
	})
}

func (m *model) applyDestination(msg destinationChosen) tea.Cmd {
	if m.viewOverlay != overlaySave || !m.savePicking || msg.request != m.saveRequest {
		return nil
	}
	if m.saveCancel != nil {
		m.saveCancel()
		m.saveCancel = nil
	}
	m.savePicking = false
	if msg.cancelled {
		m.open(overlayNone)
		m.status = "Save cancelled"
		return nil
	}
	if msg.err != nil {
		m.save.err = fmt.Errorf("native Save dialog unavailable; edit the destination below: %w", msg.err)
		return nil
	}
	m.input = msg.path
	return m.acceptSave()
}

func (m *model) setSaveDialog(save pendingSave) {
	m.open(overlaySave)
	m.saveRequest++
	save.request = m.saveRequest
	m.save, m.input = save, save.path
	m.detailOffset = 0
}

func (m *model) openLogSave() tea.Cmd {
	save, err := m.beginLogSave()
	if err != nil {
		m.problem = "Export logs: " + err.Error()
		return nil
	}
	m.setSaveDialog(save)
	return m.pickSaveDestination()
}

func (m *model) openImageSave() tea.Cmd {
	if !m.previewAvailable() {
		m.problem = "Screenshot requires a live Android target or demo."
		return nil
	}
	if m.blockTracedPreview() {
		m.problem = m.preview.problem
		return nil
	}
	if save, err := m.beginImageSave(); err == nil {
		m.setSaveDialog(save)
		return m.pickSaveDestination()
	}
	m.setSaveDialog(pendingSave{kind: saveImage})
	m.saveCapturing = true
	ctx, cancel := context.WithTimeout(m.ctx, 4*time.Second)
	m.saveCancel = cancel
	return m.runSaveCommand(m.prepareImageSave(ctx, m.saveRequest))
}

func (m *model) applyPreparedImage(msg imageSavePrepared) tea.Cmd {
	if m.viewOverlay != overlaySave || msg.request != m.saveRequest {
		return nil
	}
	if m.saveCancel != nil {
		m.saveCancel()
		m.saveCancel = nil
	}
	m.saveCapturing = false
	if !m.previewAvailable() || msg.generation != m.generation || msg.target != m.activeTargetID || msg.transport != m.device.TransportID {
		m.save.err = errors.New("capture source changed. Close and take another screenshot")
		return nil
	}
	if msg.err != nil {
		m.save.err = msg.err
		return nil
	}
	m.save, m.input = msg.save, msg.save.path
	m.save.request = m.saveRequest
	return m.pickSaveDestination()
}

func (m *model) acceptSave() tea.Cmd {
	if m.save.writing || m.saveCapturing || m.savePicking {
		return nil
	}
	if m.save.result != "" {
		m.open(overlayNone)
		return nil
	}
	if m.save.kind == saveImage && len(m.save.image) == 0 {
		if m.save.err != nil {
			m.open(overlayNone)
		}
		return nil
	}
	m.save.writing, m.save.err = true, nil
	return m.runSaveCommand(m.save.write(m.input))
}

func (m *model) applySave(msg saveFinished) {
	if m.viewOverlay != overlaySave || msg.request != m.saveRequest {
		return
	}
	m.save.writing = false
	if msg.err != nil {
		m.save.err = msg.err
		return
	}
	m.save.result, m.input = msg.path, msg.path
	m.save.events, m.save.image = nil, nil
	m.status = "Saved " + msg.path
}

func (m *model) runSaveCommand(cmd tea.Cmd) tea.Cmd {
	result := make(chan tea.Msg, 1)
	m.saveWorkers.Add(1)
	go func() {
		defer m.saveWorkers.Done()
		result <- cmd()
	}()
	return func() tea.Msg { return <-result }
}

func (m *model) finishSaves() error {
	done := make(chan struct{})
	go func() { m.saveWorkers.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-time.After(3 * time.Second):
		return errors.New("file save cleanup did not finish within 3 seconds")
	}
}

func (m *model) saveTitle() string {
	if m.save.result != "" {
		return "Saved successfully"
	}
	if m.save.kind == saveImage {
		return "Save screenshot · PNG"
	}
	return "Export filtered logs"
}

func (m *model) saveKeys() string {
	if m.save.writing {
		return "Writing…"
	}
	if m.savePicking {
		return " [ Cancel ] macOS Save dialog…"
	}
	if m.saveCapturing {
		return " [ Cancel ] Capturing…"
	}
	if m.save.result != "" || m.save.kind == saveImage && len(m.save.image) == 0 && m.save.err != nil {
		return " [ Close ] Enter or Esc"
	}
	return " [ Save ] [ Cancel ] ↑↓ scroll · Ctrl+U path"
}

func (m *model) saveLines(width int) []string {
	var lines []string
	add := func(style lipgloss.Style, text string) {
		for _, line := range strings.Split(lipgloss.Wrap(logcat.SafeText(text), max(1, width-2), ""), "\n") {
			lines = append(lines, style.Render(" "+line))
		}
	}
	if m.saveCapturing {
		add(muted, "Capturing the selected Android display…")
		return lines
	}
	if m.savePicking {
		add(muted, "Choose a folder and file name in the macOS Save dialog. Nothing is written until you choose Save there.")
		if m.save.kind == saveImage {
			add(warning, fmt.Sprintf("Whole display · %d×%d PNG, including visible notifications", m.save.width, m.save.height))
		} else {
			add(muted, fmt.Sprintf("Frozen snapshot · %d matching rows plus companion .meta.json", m.save.count))
		}
		return lines
	}
	if m.save.err != nil {
		label := "Could not save: "
		if m.save.kind == saveImage && len(m.save.image) == 0 {
			label = "Screenshot unavailable: "
		}
		add(failure, label+m.save.err.Error())
		if m.save.kind == saveImage && len(m.save.image) == 0 {
			return lines
		}
	}
	if m.save.result != "" {
		add(accent, "Saved to:")
		add(ink, m.save.result)
		if m.save.kind == saveLogs {
			add(muted, "Metadata: "+m.save.result+".meta.json")
		}
		return lines
	}
	if m.save.kind == saveImage {
		add(muted, fmt.Sprintf("Whole display · %d×%d PNG · %s", m.save.width, m.save.height, m.save.capturedAt.Local().Format("15:04:05")))
		add(warning, "Includes other apps and notifications visible in this frame.")
		if m.save.notice != "" {
			add(warning, m.save.notice)
		}
	} else {
		add(muted, fmt.Sprintf("Frozen snapshot · %d matching rows + .meta.json", m.save.count))
	}
	add(muted, "Destination (existing files are never replaced):")
	add(ink, m.input)
	return lines
}

func pathTail(path string, width int) string {
	safe := logcat.SafeText(path)
	return ansi.TruncateLeft(safe, max(0, lipgloss.Width(safe)-width), "")
}

func (m *model) saveButtonRegions(layout modalLayout) (terminalRect, terminalRect) {
	text := " " + m.saveKeys() // modalLine's leading inset.
	var buttons []terminalRect
	for position := 0; position < len(text); {
		start := strings.Index(text[position:], "[")
		if start < 0 {
			break
		}
		start += position
		end := strings.Index(text[start:], "]")
		if end < 0 {
			break
		}
		end += start + 1
		buttons = append(buttons, terminalRect{layout.bounds.x + 1 + lipgloss.Width(text[:start]), layout.footerY(), lipgloss.Width(text[start:end]), 1})
		position = end
	}
	var first, second terminalRect
	if len(buttons) > 0 {
		first = buttons[0]
	}
	if len(buttons) > 1 {
		second = buttons[1]
	}
	return first, second
}
