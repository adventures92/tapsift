package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type previewResume struct {
	wanted                    bool
	generation                uint64
	target, serial, transport string
}

func (m *model) rememberPreviewMotion() {
	if m.preview.resume.wanted || !(m.pixels.video != nil || m.pixels.probing || m.preview.automatic) {
		return
	}
	m.preview.resume = previewResume{true, m.generation, m.activeTargetID, m.device.Serial, m.device.TransportID}
}

func (m *model) suspendPreviewForDialog() {
	m.rememberPreviewMotion()
	m.pausePreview(true)
	if m.preview.resume.wanted {
		m.preview.stateReason = "Paused for dialog; resumes on close"
	}
}

func (m *model) resumePreviewMotion() tea.Cmd {
	if m.hidden || !m.preview.enabled || m.viewOverlay != overlayNone || !m.previewFits() || !m.preview.resume.wanted {
		return nil
	}
	wanted := m.preview.resume
	m.preview.resume = previewResume{}
	if !m.previewAvailable() || wanted.generation != m.generation || wanted.target != m.activeTargetID || wanted.serial != m.device.Serial || wanted.transport != m.device.TransportID {
		m.preview.stateReason = "Source changed; open Mirror again"
		return nil
	}
	m.preview.suspendedForSize, m.preview.stateReason = false, ""
	if m.wantsPixels() {
		return m.startPixelMirror()
	}
	m.preview.automatic = true
	return m.refreshPreview()
}

func (m *model) resizePreview() {
	if !m.preview.enabled {
		return
	}
	if !m.previewFits() {
		m.rememberPreviewMotion()
		m.pausePreview(true)
		m.preview.suspendedForSize = true
		m.preview.stateReason = fmt.Sprintf("Mirror hidden below 80×%d; resumes when it fits", 20+m.originY)
		return
	}
	if m.preview.suspendedForSize && !m.preview.resume.wanted {
		m.preview.stateReason = "Ready · p/v starts"
	}
	m.preview.suspendedForSize = false
	m.preparePreview()
}

func (m *model) finishCaptures() error {
	done := make(chan struct{})
	go func() { m.captureWorkers.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-time.After(3 * time.Second):
		return fmt.Errorf("log capture cleanup did not finish within 3 seconds")
	}
}

func (m *model) mirrorStatusLines(width int) []string {
	state := "Stopped"
	if m.preview.enabled {
		state = "Open"
	}
	if m.pixels.video != nil {
		state = "Streaming"
		if m.pixels.frame.Still {
			state = "Still image; waiting for video"
		}
	}
	if m.pixels.probing {
		state = "Checking terminal support"
	}
	if m.preview.resume.wanted {
		state = "Suspended; resumes for the same source"
	}
	text := fmt.Sprintf("Mirror: %s\nQuality: %s\nTerminal pixel support confirmed: %t\nTerminal: %d×%d (minimum 80×%d)\nSelected source eligible: %t\n\n%s\n%s\n\nHealthy Android recording segments renew automatically. Unexpected exits require an explicit retry. Source changes never resume an old capture.", state, m.options.MirrorQuality, m.pixels.supported, m.width, m.height+m.originY, 20+m.originY, m.previewAvailable(), m.preview.stateReason, m.preview.problem)
	return strings.Split(lipgloss.Wrap(text, max(1, width), ""), "\n")
}
