package tui

import (
	"github.com/adventures92/tapsift/internal/preferences"
	"github.com/adventures92/tapsift/internal/themes"
)

type settingsCategory int

const (
	settingsLayout settingsCategory = iota
	settingsMirror
	settingsLogs
	settingsFiles
	settingsAppearance
	settingsCategoryCount
)

var settingsNames = [...]string{"Layout", "Mirror", "Logs", "Files", "Appearance"}

type settingEntry struct {
	category settingsCategory
	action   action
	name     string
	theme    string
}

var settingsEntries = func() []settingEntry {
	entries := []settingEntry{
		{settingsLayout, actionPreviewRight, "Mirror pane on right", ""},
		{settingsLayout, actionPreviewLeft, "Mirror pane on left", ""},
		{settingsMirror, actionPixelRenderer, "Pixel video (Kitty)", ""},
		{settingsMirror, actionTextRenderer, "Text snapshots", ""},
		{settingsMirror, actionQualitySharp, "Sharp video · 720p · 12 fps target", ""},
		{settingsMirror, actionQualityEconomy, "Economy video · 480p · 12 fps target", ""},
		{settingsLogs, actionLogColorsErrors, "Highlight error rows", ""},
		{settingsLogs, actionLogColorsLevel, "Color severity markers", ""},
		{settingsLogs, actionLogColorsPlain, "Plain log colors", ""},
		{settingsFiles, actionSaveAuto, "Automatic save dialog", ""},
		{settingsFiles, actionSaveNative, "macOS native Save dialog", ""},
		{settingsFiles, actionSaveTerminal, "Terminal destination editor", ""},
	}
	for _, preset := range themes.Presets() {
		entries = append(entries, settingEntry{settingsAppearance, actionThemePreset, preset.Label, preset.Name})
	}
	return append(entries,
		settingEntry{settingsAppearance, actionThemeTerminal, "Use terminal ANSI palette", ""},
		settingEntry{settingsAppearance, actionThemeImport, "Import exported .itermcolors…", ""})
}()

func (m *model) settingsChoices() []listChoice {
	var choices []listChoice
	for index, entry := range settingsEntries {
		if entry.category != m.settingsCategory {
			continue
		}
		label := ""
		if entry.theme != "" && entry.theme == activeTheme || entry.theme == "" && m.settingSelected(entry.action) {
			label = "current"
		}
		choices = append(choices, listChoice{index: index, name: entry.name, label: label})
	}
	return choices
}

func (m *model) settingSelected(action action) bool {
	switch action {
	case actionThemeTerminal:
		return activeTheme == "terminal"
	case actionPreviewRight:
		return m.preview.side == preferences.PreviewRight
	case actionPreviewLeft:
		return m.preview.side == preferences.PreviewLeft
	case actionPixelRenderer:
		return m.wantsPixels()
	case actionTextRenderer:
		return !m.wantsPixels()
	case actionQualitySharp:
		return m.options.MirrorQuality != "economy"
	case actionQualityEconomy:
		return m.options.MirrorQuality == "economy"
	case actionLogColorsErrors:
		return m.logColorMode == "" || m.logColorMode == "errors"
	case actionLogColorsLevel:
		return m.logColorMode == "level"
	case actionLogColorsPlain:
		return m.logColorMode == "plain"
	case actionSaveAuto:
		return m.options.SaveDialog == "" || m.options.SaveDialog == "auto"
	case actionSaveNative:
		return m.options.SaveDialog == "native"
	case actionSaveTerminal:
		return m.options.SaveDialog == "terminal"
	}
	return false
}

func (m *model) setSettingsCategory(category settingsCategory) {
	m.settingsCategory = (category + settingsCategoryCount) % settingsCategoryCount
	m.choice, m.input = 0, ""
}

func (m *model) settingsContext() string {
	switch m.settingsCategory {
	case settingsLayout:
		if m.options.Demo {
			return "Layout · demo placement is session-only; Context stays left"
		}
		return "Layout · placement is remembered; Context stays left"
	case settingsMirror:
		return "Mirror · session options; close Settings and press v to start"
	case settingsLogs:
		return "Logs · session colors; severity letters remain visible"
	case settingsFiles:
		return "Files · Automatic uses native on local macOS, terminal for demo/SSH/Linux"
	case settingsAppearance:
		return "Appearance · shared across tabs for this session; terminal profiles stay unchanged"
	}
	return ""
}

func logLevelWidth(width int) int {
	if width >= 70 {
		return 6
	}
	return 3
}
