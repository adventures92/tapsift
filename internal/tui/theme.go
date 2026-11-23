package tui

import (
	"image/color"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/themes"
)

var activeTheme = "terminal"
var themeBackground color.Color

func (m *model) selectTheme(name string) tea.Cmd {
	if err := applyTheme(name, ""); err != nil {
		m.problem = err.Error()
		return nil
	}
	m.problem, m.status = "", "Theme: "+name
	return nil
}

func applyTheme(name, file string) error {
	if name == "terminal" && file == "" {
		activeTheme, themeBackground = "terminal", nil
		ink = lipgloss.NewStyle()
		muted = lipgloss.NewStyle().Faint(true)
		accent = lipgloss.NewStyle().Foreground(lipgloss.Color("4")).Bold(true)
		failure = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
		warning = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
		selected = lipgloss.NewStyle().Reverse(true)
		divider, backgroundDim = muted, muted
		modalBackground = lipgloss.NoColor{}
	} else {
		palette, err := themes.Builtin(name)
		if file != "" {
			palette, err = themes.Load(file)
		}
		if err != nil {
			return err
		}
		activeTheme, themeBackground = palette.Name, lipgloss.Color(palette.Background)
		ink = lipgloss.NewStyle().Foreground(lipgloss.Color(palette.Foreground))
		muted = lipgloss.NewStyle().Foreground(lipgloss.Color(palette.Muted))
		accent = lipgloss.NewStyle().Foreground(lipgloss.Color(palette.Accent)).Bold(true)
		failure = lipgloss.NewStyle().Foreground(lipgloss.Color(palette.Error))
		warning = lipgloss.NewStyle().Foreground(lipgloss.Color(palette.Warning))
		selected = ink.Background(lipgloss.Color(palette.Selection))
		divider = lipgloss.NewStyle().Foreground(lipgloss.Color(palette.Border))
		backgroundDim, modalBackground = muted, lipgloss.Color(palette.Background)
	}
	header = ink.Bold(true)
	contextPanelEdge, logPanelEdge, previewPanelEdge = divider, divider, divider
	return nil
}
