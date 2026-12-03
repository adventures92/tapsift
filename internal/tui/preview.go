package tui

import (
	"context"
	"fmt"
	"image"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/adventures92/tapsift/internal/mirror"
	"github.com/adventures92/tapsift/internal/preferences"
	"github.com/charmbracelet/x/ansi"
)

type previewState struct {
	resume                      previewResume
	suspendedForSize            bool
	stateReason                 string
	enabled, automatic, busy    bool
	side                        preferences.PreviewSide
	layoutPath                  string
	layoutProblem               string
	request, epoch              uint64
	cancel                      context.CancelFunc
	frame                       *image.NRGBA
	rendered                    []string
	renderedWidth, renderedRows int
	capturedAt                  time.Time
	problem, notice             string
}

type previewLoaded struct {
	request   uint64
	target    string
	transport string
	frame     *image.NRGBA
	at        time.Time
	notice    string
	err       error
}

type previewTick struct{ epoch uint64 }

func (m *model) previewAvailable() bool {
	if m.replaying || m.options.File != "" || m.isIOS() || m.device.Serial == "" {
		return false
	}
	return m.options.Demo || m.stream != nil && m.device.TransportID != "" && connectedState(m.device.State)
}

func (m *model) previewFits() bool { return m.width >= 80 && m.height >= 20 }

func (m *model) blockTracedPreview() bool {
	if os.Getenv("TEA_TRACE") == "" || m.options.Demo {
		return false
	}
	m.preview.problem = "Screen capture disabled while TEA_TRACE is set: terminal tracing can save screen images."
	return true
}

func (m *model) previewWidth() int {
	return m.workspaceLayout().preview.width
}

func (m *model) loadPreviewSide(path string) error {
	side, err := preferences.LoadPreviewSide(path)
	if err == nil {
		m.preview.side, m.preview.layoutPath = side, path
	}
	return err
}

func (m *model) setPreviewSide(side preferences.PreviewSide) {
	if side == m.preview.side && m.preview.layoutProblem == "" {
		return
	}
	m.preview.side = side
	m.preview.layoutProblem = ""
	m.status = fmt.Sprintf("Preview on %s", side)
	if m.options.Demo {
		return
	}
	if m.preview.layoutPath == "" {
		m.status += " for this session"
		return
	}
	if err := preferences.SavePreviewSide(m.preview.layoutPath, side); err != nil {
		m.preview.layoutProblem = "Save screen layout: " + err.Error()
	}
}

func (m *model) pausePreview(clear bool) {
	m.stopVideo()
	if m.preview.cancel != nil {
		m.preview.cancel()
		m.preview.cancel = nil
	}
	m.preview.request++
	m.preview.epoch++
	m.preview.busy, m.preview.automatic = false, false
	if clear {
		m.preview.frame = nil
		m.preview.rendered = nil
		m.preview.capturedAt = time.Time{}
		m.preview.notice = ""
	}
}

func (m *model) closePreview() {
	m.pausePreview(true)
	m.preview.resume, m.preview.suspendedForSize = previewResume{}, false
	m.preview.enabled, m.preview.problem = false, ""
}

func (m *model) togglePreview() tea.Cmd {
	if m.preview.enabled {
		m.closePreview()
		return nil
	}
	if !m.previewAvailable() {
		m.problem = "Screen preview requires a live Android app with a verified ADB transport, or demo mode."
		return nil
	}
	if !m.previewFits() {
		m.problem = fmt.Sprintf("Screen preview needs at least 80 columns and %d terminal rows.", 20+m.originY)
		return nil
	}
	m.preview.enabled = true
	if m.wantsPixels() {
		return m.startPixelMirror()
	}
	return m.refreshPreview()
}

func (m *model) togglePreviewAuto() tea.Cmd {
	if !m.preview.enabled {
		return nil
	}
	if m.preview.resume.wanted {
		m.preview.resume = previewResume{}
		m.pausePreview(true)
		m.preview.stateReason = "Stopped by you · v starts"
		return nil
	}
	if m.wantsPixels() {
		if m.pixels.video != nil || m.pixels.probing {
			m.pausePreview(true)
			m.preview.stateReason = "Stopped by you · v starts"
			return nil
		}
		return m.startPixelMirror()
	}
	if m.preview.automatic {
		m.pausePreview(false)
		return nil
	}
	m.preview.automatic = true
	return m.refreshPreview()
}

func (m *model) refreshPreview() tea.Cmd {
	if m.wantsPixels() {
		return m.startPixelMirror()
	}
	if !m.preview.enabled || m.preview.busy || m.viewOverlay != overlayNone {
		return nil
	}
	if !m.previewAvailable() || !m.previewFits() {
		m.closePreview()
		return nil
	}
	if m.blockTracedPreview() {
		m.preview.automatic = false
		return nil
	}
	m.preview.request++
	m.preview.epoch++ // A manual refresh replaces any pending sampling tick.
	m.preview.busy, m.preview.problem = true, ""
	ctx, cancel := context.WithTimeout(m.ctx, 4*time.Second)
	m.preview.cancel = cancel
	request, target, transport := m.preview.request, m.activeTargetID, m.device.TransportID
	client, serial, demo := m.client, m.device.Serial, m.options.Demo
	return func() tea.Msg {
		defer cancel()
		var img image.Image
		var notice string
		var err error
		if demo {
			img = mirror.DemoImage()
		} else {
			img, notice, err = client.ScreenshotWithInfo(ctx, serial)
		}
		var frame *image.NRGBA
		if err == nil {
			frame = mirror.NewFrame(img, 128, 256)
		}
		return previewLoaded{request, target, transport, frame, time.Now(), notice, err}
	}
}

func (m *model) applyPreview(msg previewLoaded) tea.Cmd {
	if msg.request != m.preview.request || !m.preview.enabled || !m.previewAvailable() || m.viewOverlay != overlayNone ||
		msg.target != m.activeTargetID || msg.transport != m.device.TransportID {
		return nil
	}
	m.preview.cancel = nil
	m.preview.busy = false
	if msg.err != nil || msg.frame == nil {
		m.pausePreview(true)
		m.preview.problem = "Screen unavailable; p retries."
		if msg.err != nil {
			m.preview.problem = msg.err.Error()
		}
		return nil
	}
	m.preview.frame, m.preview.capturedAt, m.preview.notice = msg.frame, msg.at, msg.notice
	m.preview.rendered = nil
	m.preparePreview()
	if m.preview.automatic {
		epoch := m.preview.epoch
		return tea.Tick(time.Second, func(time.Time) tea.Msg { return previewTick{epoch} })
	}
	return nil
}

func (m *model) preparePreview() {
	pane := m.workspaceLayout().preview.inset()
	if m.preview.frame == nil || pane.width == 0 {
		m.preview.rendered = nil
		return
	}
	width, rows := pane.width, max(0, pane.height-len(m.previewNotes(pane.width))-3)
	if m.preview.rendered != nil && width == m.preview.renderedWidth && rows == m.preview.renderedRows {
		return
	}
	m.preview.rendered = nil
	m.preview.renderedWidth, m.preview.renderedRows = width, rows
	rendered := mirror.RenderANSI(m.preview.frame, width, rows)
	if rendered == "" {
		return
	}
	lines := strings.Split(rendered, "\n")
	for _, line := range lines {
		padding := max(0, (width-lipgloss.Width(line))/2)
		m.preview.rendered = append(m.preview.rendered, pad(strings.Repeat(" ", padding)+line, width))
	}
}

func (m *model) screenControls() (terminalRect, terminalRect) {
	panel := m.workspaceLayout().preview
	if panel.width == 0 {
		return terminalRect{}, terminalRect{}
	}
	inner := panel.inset()
	width := inner.width / 3
	return terminalRect{inner.x, inner.y, width, 1}, terminalRect{inner.x + width, inner.y, width, 1}
}

func (m *model) screenshotControl() terminalRect {
	inner := m.workspaceLayout().preview.inset()
	width := inner.width / 3
	return terminalRect{inner.x + 2*width, inner.y, inner.width - 2*width, 1}
}

func (m *model) previewClick(x, y int) (bool, tea.Cmd) {
	if m.viewOverlay != overlayNone || m.previewWidth() == 0 {
		return false, nil
	}
	refresh, automatic := m.screenControls()
	switch {
	case refresh.contains(x, y):
		if m.wantsPixels() && (m.pixels.video != nil || m.pixels.probing) {
			return true, nil
		}
		return true, m.refreshPreview()
	case automatic.contains(x, y):
		return true, m.togglePreviewAuto()
	case m.screenshotControl().contains(x, y):
		return true, m.perform(actionScreenshot)
	case m.workspaceLayout().preview.contains(x, y):
		return true, nil // This experiment never turns screen pixels into input.
	default:
		return false, nil
	}
}

func (m *model) previewTitle() string {
	if m.wantsPixels() {
		if m.options.Demo {
			return "Mirror · SYNTHETIC VIDEO"
		}
		return "Mirror"
	}
	if m.options.Demo {
		return "Screen · SYNTHETIC"
	}
	return "Screen · snapshot"
}

func (m *model) previewNotes(width int) []string {
	scope := "Whole display · view only"
	if width < 26 {
		scope = "Whole display · view"
	}
	lines := []string{muted.Render(cell(" "+scope, width))}
	if m.preview.notice != "" {
		notice := logcat.SafeText(m.preview.notice)
		for _, line := range strings.Split(lipgloss.Wrap(notice, width-1, ""), "\n") {
			lines = append(lines, warning.Render(cell(" "+line, width)))
		}
	}
	return lines
}

func (m *model) previewPanel(pane terminalRect) []string {
	width, height := pane.width, pane.height
	lines := make([]string, 0, height)
	left, right := m.screenControls()
	auto := "1fps"
	refresh := "shot"
	if m.wantsPixels() {
		auto, refresh = "start", "retry"
	}
	if m.preview.automatic || m.pixels.video != nil || m.pixels.probing {
		auto = "stop"
	}
	first := mirrorButton("p", refresh, left.width)
	if m.wantsPixels() && (m.pixels.video != nil || m.pixels.probing) {
		label := " Live"
		if m.preview.busy {
			label = " Starting"
		} else if m.pixels.frame.Still {
			label = " Still"
		}
		first = accent.Render(col(label, left.width))
	}
	lines = append(lines, first+mirrorButton("v", auto, right.width)+mirrorButton("^S", "save", m.screenshotControl().width))
	lines = append(lines, m.previewNotes(width)...)
	if m.viewOverlay == overlayNone && !m.wantsPixels() {
		lines = append(lines, m.preview.rendered...)
	}
	for len(lines) < height-2 {
		lines = append(lines, strings.Repeat(" ", width))
	}
	status := "p refresh · m close"
	switch {
	case m.viewOverlay != overlayNone:
		status = "Paused for dialog"
	case m.pixels.probing:
		status = "Checking pixel support…"
	case m.preview.busy:
		status = "Capturing…"
	case m.preview.problem != "":
		status = "Capture failed · p retry"
	case m.preview.stateReason != "":
		status = m.preview.stateReason
	case !m.preview.capturedAt.IsZero():
		status = "Captured " + m.preview.capturedAt.Local().Format("15:04:05")
	}
	if m.pixels.video != nil && !m.preview.busy {
		status = "Video · 12 fps target"
		if m.pixels.frame.Still {
			status = "Still image · waiting for video"
		}
	}
	lines = append(lines, muted.Render(cell(" "+status, width)))
	mode := ", settings · m close"
	if m.preview.automatic {
		mode = "Sampled ≤1 fps"
	}
	lines = append(lines, muted.Render(cell(" "+mode, width)))
	return lines[:min(len(lines), height)]
}

func mirrorButton(key, label string, width int) string {
	chip := accent.Render(key)
	return pad(ansi.Truncate(" "+chip+" "+muted.Render(label), width, ""), width)
}
