package tui

import (
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type startupState struct {
	active bool
	frame  int
	until  time.Time
}

type startupTick struct{}

func (m *model) beginStartup() tea.Cmd {
	if m.options.NoAnimation || os.Getenv("TAPSIFT_REDUCED_MOTION") != "" || os.Getenv("TERM") == "dumb" {
		return nil
	}
	m.startup = startupState{active: true, until: time.Now().Add(900 * time.Millisecond)}
	return startupPulse()
}

func startupPulse() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return startupTick{} })
}

func (m *model) advanceStartup(startupTick) tea.Cmd {
	if !m.startup.active {
		return nil
	}
	if !time.Now().Before(m.startup.until) {
		m.startup.active = false
		return nil
	}
	m.startup.frame++
	return startupPulse()
}

func (m *model) startupMark() string {
	if !m.startup.active {
		return "◇"
	}
	return [...]string{"[·  ]", "[·· ]", "[···]", "[ ··]", "[  ·]"}[m.startup.frame%5]
}

func (m *model) brandMark() string {
	if !m.startup.active {
		return "◇"
	}
	return [...]string{"◇", "◈", "◆", "◈"}[m.startup.frame%4]
}

func (m *model) startupView(background string) string {
	width, height := min(56, m.width-4), min(11, m.height-2)
	if width < 24 || height < 7 {
		return background
	}
	body := make([]string, height-2)
	center := func(index int, text string) {
		if index >= 0 && index < len(body) {
			body[index] = lipgloss.PlaceHorizontal(width-2, lipgloss.Center, text)
		}
	}
	center(1, accent.Render("◇  T A P S I F T"))
	center(3, ink.Render(cell("Mobile debugging, in your terminal.", width-4)))
	center(5, accent.Render(m.startupMark()))
	center(len(body)-1, muted.Render(cell("Any key continues · --no-animation skips", width-4)))
	box := strings.Join(island(terminalRect{width: width, height: height}, "", body, divider), "\n")
	canvas := lipgloss.NewCanvas(m.width, m.height)
	canvas.Compose(lipgloss.NewCompositor(lipgloss.NewLayer(background), lipgloss.NewLayer(box).X((m.width-width)/2).Y((m.height-height)/2).Z(2)))
	return canvas.Render()
}
