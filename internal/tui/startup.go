package tui

import (
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/brand"
)

type startupState struct {
	active bool
	frame  int
	until  time.Time
}

type startupTick struct{}

// startupDuration plays the whole logo animation, then holds the final frame briefly.
const startupDuration = brand.Frames*brand.FrameInterval + 400*time.Millisecond

const startupHint = "Any key continues · --no-animation skips"

func (m *model) beginStartup() tea.Cmd {
	if m.options.NoAnimation || os.Getenv("TAPSIFT_REDUCED_MOTION") != "" || os.Getenv("TERM") == "dumb" {
		return nil
	}
	m.startup = startupState{active: true, until: time.Now().Add(startupDuration)}
	return startupPulse()
}

func startupPulse() tea.Cmd {
	return tea.Tick(brand.FrameInterval, func(time.Time) tea.Msg { return startupTick{} })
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
	return [...]string{"[·  ]", "[·· ]", "[···]", "[ ··]", "[  ·]"}[m.startup.frame/2%5]
}

func (m *model) brandMark() string {
	if !m.startup.active {
		return "◇"
	}
	return [...]string{"◇", "◈", "◆", "◈"}[m.startup.frame%4]
}

// startupScreen draws the animated logo alone on a blank width x height screen; the
// workspace appears only after it ends. Small windows get the static wordmark, and
// windows too small for that report false so the workspace shows straight away.
func (m *model) startupScreen(screenWidth, screenHeight int) (string, bool) {
	var lines []string
	width := max(brand.DialogWidth, lipgloss.Width(startupHint))
	if screenWidth >= width+2 && screenHeight >= brand.DialogHeight+2 {
		for _, line := range brand.Dialog(m.startup.frame) {
			lines = append(lines, lipgloss.PlaceHorizontal(width, lipgloss.Center, renderBrandLine(line)))
		}
		lines = append(lines, "", lipgloss.PlaceHorizontal(width, lipgloss.Center, muted.Render(cell(startupHint, width))))
	} else {
		width = lipgloss.Width(brand.Wordmark[0])
		if screenWidth < width+2 || screenHeight < len(brand.Wordmark)+4 {
			return "", false
		}
		for _, row := range brand.Wordmark {
			lines = append(lines, accent.Render(row))
		}
		lines = append(lines,
			lipgloss.PlaceHorizontal(width, lipgloss.Center, ink.Render(brand.Tagline)),
			"",
			lipgloss.PlaceHorizontal(width, lipgloss.Center, muted.Render(cell(startupHint, width))))
	}
	for i, line := range lines { // opaque, so the workspace does not show through gaps
		lines[i] = pad(line, width)
	}
	top := (screenHeight - len(lines)) / 2
	left := strings.Repeat(" ", (screenWidth-width)/2)
	screen := make([]string, screenHeight)
	for i := range screen {
		row := ""
		if i >= top && i < top+len(lines) {
			row = left + lines[i-top]
		}
		screen[i] = pad(row, screenWidth)
	}
	return strings.Join(screen, "\n"), true
}

func renderBrandLine(line brand.Line) string {
	var b strings.Builder
	for _, span := range line {
		style := ink
		switch span.Kind {
		case brand.Border:
			style = divider
		case brand.Shadow, brand.Dust, brand.Floor, brand.Track:
			style = muted
		case brand.Signal, brand.Bar:
			style = accent
		}
		b.WriteString(style.Render(span.Text))
	}
	return b.String()
}
