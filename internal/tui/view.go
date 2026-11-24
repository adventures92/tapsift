package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/adventures92/tapsift/internal/preferences"
	"github.com/charmbracelet/x/ansi"
)

var (
	ink           = lipgloss.NewStyle()
	muted         = lipgloss.NewStyle().Foreground(lipgloss.Color("#A1AEA0"))
	accent        = lipgloss.NewStyle().Foreground(lipgloss.Color("#BDE487")).Bold(true)
	warning       = lipgloss.NewStyle().Foreground(lipgloss.Color("#EDBC77"))
	failure       = lipgloss.NewStyle().Foreground(lipgloss.Color("#F3A296"))
	selected      = lipgloss.NewStyle().Foreground(lipgloss.Color("#F0F7EC")).Background(lipgloss.Color("#35453B"))
	header        = ink.Bold(true)
	divider       = lipgloss.NewStyle().Foreground(lipgloss.Color("#697E6F"))
	backgroundDim = lipgloss.NewStyle().Foreground(lipgloss.Color("#65746A"))
)

type action int

const (
	actionDevice action = iota
	actionApp
	actionSearch
	actionTag
	actionRegex
	actionSeverity
	actionPause
	actionFollow
	actionExport
	actionHelp
	actionQuit
	actionWake
	actionReconnect
	actionRecord
	actionHistory
	actionPreview
	actionPreviewRefresh
	actionPreviewAuto
	actionPreviewLeft
	actionPreviewRight
	actionPixelRenderer
	actionTextRenderer
	actionLogColorsLevel
	actionLogColorsErrors
	actionLogColorsPlain
	actionScreenshot
	actionClearFilters
	actionSettings
	actionInspectFilters
	actionQualitySharp
	actionQualityEconomy
	actionSaveAuto
	actionSaveNative
	actionSaveTerminal
	actionAppActions
	actionMirrorStatus
	actionThemePreset
	actionThemeTerminal
	actionThemeImport
	actionTabNew
	actionTabNext
	actionTabPrevious
	actionTabClose
)

var actions = []struct {
	id   action
	name string
	key  string
}{
	{actionDevice, "Choose device", "d"},
	{actionApp, "Choose app", "a"},
	{actionAppActions, "App Actions: start, restart and permissions", "x"},
	{actionWake, "Send wake key to selected Android device", "w"},
	{actionReconnect, "Reconnect original target and app", "R"},
	{actionRecord, "Start or stop private session recording", "s"},
	{actionHistory, "Open saved session history", "h"},
	{actionPreview, "Preview whole Android display (experimental)", "m"},
	{actionMirrorStatus, "Inspect mirror status and failure reason", ""},
	{actionPreviewRefresh, "Refresh snapshot / retry video", "p"},
	{actionPreviewAuto, "Start/stop mirror motion", "v"},
	{actionSettings, "Open Settings", ","},
	{actionTabNew, "New session tab", "Ctrl+T"},
	{actionTabNext, "Next session tab", "]"},
	{actionTabPrevious, "Previous session tab", "["},
	{actionTabClose, "Close current session tab", "Ctrl+W"},
	{actionScreenshot, "Save screenshot", "Ctrl+S"},
	{actionSearch, "Search logs", "/"},
	{actionTag, "Filter by exact tag", "t"},
	{actionRegex, "Filter by regular expression", "r"},
	{actionSeverity, "Cycle minimum severity", "l"},
	{actionClearFilters, "Clear log filters", ""},
	{actionInspectFilters, "Inspect applied filters", ""},
	{actionPause, "Pause or resume the view", "Space"},
	{actionFollow, "Follow newest log", "End"},
	{actionExport, "Export filtered logs", "e"},
	{actionHelp, "Keyboard shortcuts", "?"},
	{actionQuit, "Quit", "q"},
}

type listChoice struct {
	index                    int
	name, label              string
	group, kind, searchTerms string
	canFavorite              bool
}

func (m *model) choices() []listChoice {
	var choices []listChoice
	switch m.viewOverlay {
	case overlayPermissionControl:
		choices = m.permissionControlChoices()
	case overlayAppActions:
		choices = m.appActionChoices()
	case overlayAppPermissions:
		for index, permission := range m.appPermissionChoices() {
			label := "Allow / Revoke"
			if permission.unavailable != "" {
				label = "Disabled · " + permission.unavailable
			}
			choices = append(choices, listChoice{index: index, name: permission.label, label: label})
		}
	case overlaySettings:
		choices = m.settingsChoices()
	case overlayDevices:
		choices = m.deviceChoices()
	case overlayApps:
		for index, app := range m.apps {
			if !m.appVisible(app) {
				continue
			}
			label := "UID unavailable"
			if app.UID != nil || m.isIOS() {
				label = m.appActivityLabel(app)
			}
			if app.Name == m.app.Name {
				label = "current · " + label
			}
			name := "☆ " + app.Name
			if m.config.IsFavorite(app.Name) {
				name = "★ " + app.Name
			}
			choices = append(choices, listChoice{index: index, name: name, label: label, canFavorite: true})
		}
	case overlayPalette:
		for index, command := range actions {
			if m.actionUnavailable(command.id) {
				continue
			}
			label := command.key
			if command.id == actionPreviewLeft && m.preview.side == preferences.PreviewLeft ||
				command.id == actionPreviewRight && m.preview.side == preferences.PreviewRight {
				label = "current"
			}
			switch m.logColorMode {
			case "level":
				if command.id == actionLogColorsLevel {
					label = "current"
				}
			case "plain":
				if command.id == actionLogColorsPlain {
					label = "current"
				}
			default:
				if command.id == actionLogColorsErrors {
					label = "current"
				}
			}
			choices = append(choices, listChoice{index: index, name: command.name, label: label})
		}
	case overlayHistory:
		for index, meta := range m.historyEntries {
			name := meta.StartedAt.Local().Format("01-02 15:04:05") + "  " + meta.ID
			if meta.App != "" {
				name += "  " + meta.App
			} else {
				name += "  " + meta.Source
			}
			label := fmt.Sprintf("%d rows · %s", meta.Saved, meta.Status)
			if meta.Dropped > 0 || meta.LostPrefix > 0 || meta.PartialTail {
				label += " · incomplete"
			}
			choices = append(choices, listChoice{index: index, name: name, label: label})
		}
	}
	query := strings.ToLower(strings.TrimSpace(m.input))
	return slices.DeleteFunc(choices, func(choice listChoice) bool {
		return !strings.Contains(strings.ToLower(choice.name+" "+choice.label+" "+choice.searchTerms), query)
	})
}

func (m *model) View() tea.View {
	content, splash := "", false
	if m.startup.active {
		content, splash = m.startupScreen(m.width, m.height)
	}
	switch {
	case splash: // the logo plays alone; the workspace renders once it ends
	case !m.hasLayout():
		content = cell("TapSift · enlarge terminal", m.width)
	default:
		var lines []string
		if !m.contextVisible() {
			lines = append(lines, m.headerLine(), m.scopeLine())
		}
		lines = append(lines, m.workspaceLines()...)
		if m.viewOverlay != overlayNone {
			for index := range lines {
				lines[index] = backgroundDim.Render(ansi.Strip(lines[index]))
			}
		}
		lines = append(lines, m.footer()...)
		content = strings.Join(lines, "\n")
		if m.viewOverlay != overlayNone {
			layout := m.modalLayout()
			canvas := lipgloss.NewCanvas(m.width, m.height)
			canvas.Compose(lipgloss.NewCompositor(
				lipgloss.NewLayer(content),
				lipgloss.NewLayer(m.modal(layout)).X(layout.bounds.x).Y(layout.bounds.y).Z(1),
			))
			content = canvas.Render()
		}
	}
	view := tea.NewView(content)
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	view.WindowTitle = "TapSift"
	view.BackgroundColor = themeBackground
	return view
}

func (m *model) headerLine() string {
	name := "TapSift  /  Logcat"
	if m.width >= 55 {
		name = "TapSift   │   Android Logcat"
	}
	if m.isIOS() {
		name = "TapSift   │   iOS Simulator logs"
	}
	if m.originY > 0 {
		name = "Android Logcat"
		if m.isIOS() {
			name = "iOS Simulator logs"
		}
	}
	if m.options.Demo && !m.replaying {
		name += "  ·  Demo"
	}
	return header.Render(col(" "+m.startupMark()+" "+name, m.width))
}

func (m *model) scopeLine() string {
	device, app := m.currentDeviceLabel(), m.currentAppLabel()
	if m.actionUnavailable(actionDevice) {
		return muted.Render(col(" Source  "+m.source, m.width))
	}
	deviceRegion, appRegion := m.scopeRegions()
	deviceStyle, appStyle := muted, muted
	appPrefix := " a App  "
	if m.replaying {
		appPrefix = " Replay app  "
	}
	if m.viewOverlay == overlayDevices {
		deviceStyle = selected
	} else if m.viewOverlay == overlayApps {
		appStyle = selected
	}
	return deviceStyle.Render(col(" d Device  "+device, deviceRegion.width)) +
		divider.Render(" │ ") + appStyle.Render(col(appPrefix+app, appRegion.width))
}

func (m *model) currentDeviceLabel() string {
	if m.replaying && m.replayMetadata != nil {
		if m.replayMetadata.Device != "" {
			return m.replayMetadata.Device + " (saved)"
		}
		return "Choose a live device"
	}
	if m.device.Model != "" {
		return m.device.Model + " · " + m.device.Serial
	}
	if m.device.Serial != "" {
		return m.device.Serial
	}
	return "Choose a device"
}

func (m *model) currentAppLabel() string {
	if m.replaying && m.replayMetadata != nil {
		if m.replayMetadata.App != "" {
			return m.replayMetadata.App
		}
		return "—"
	}
	if m.app.Name != "" {
		return m.app.Name
	}
	return "Choose an app"
}

func (m *model) captureLabel() string {
	switch {
	case m.replaying:
		return "REPLAY"
	case m.options.Demo:
		return "DEMO"
	case m.options.File != "":
		return "FILE"
	case m.stream != nil && m.status == "Starting capture":
		return "CONNECTING"
	case m.stream != nil:
		return "● LIVE"
	case m.loading != "":
		return "LOADING"
	case m.complete:
		return "ENDED"
	default:
		return "SETUP"
	}
}

func (m *model) logPanel() []string {
	viewport := m.logViewport()
	body := m.logBody()
	width := body.width
	logs := m.logHeaderLines(width, body.height)
	if len(m.visible) == 0 {
		logs = append(logs, muted.Render(cell("  "+m.emptyText(), width)))
	} else {
		for index := viewport.start; index < min(viewport.start+viewport.rows, len(m.visible)); index++ {
			logs = append(logs, m.logRow(m.visible[index], width, index == m.cursor))
		}
	}
	for len(logs) < body.height {
		logs = append(logs, "")
	}
	return logs
}

func (m *model) emptyText() string {
	switch {
	case m.loading != "":
		return m.loading + "…"
	case m.editingFilter() || m.store.Len() > 0:
		return "No logs match this filter."
	case m.offline() && m.complete:
		return "No parsed logs in this capture."
	case m.offline():
		return "Reading captured logs…"
	case m.device.Serial == "":
		return "Press d to choose a device."
	case m.app.Name == "":
		return "Press a to choose an app."
	case m.stream != nil:
		return "Waiting for app logs…"
	default:
		return "Press a to reconnect to an app."
	}
}

func (m *model) columns(width int) string {
	timeWidth, tagWidth := logColumns(width)
	level := "LEVEL"
	if logLevelWidth(width) < 6 {
		level = "L"
	}
	title := "  " + col("TIME", timeWidth) + col(level, logLevelWidth(width)) + col("TAG", tagWidth) + "MESSAGE"
	return accent.Render(cell(title, width))
}

func (m *model) logRow(event logcat.Event, width int, active bool) string {
	levelWidth := logLevelWidth(width)
	timeWidth, tagWidth := logColumns(width)
	prefix := "  "
	if active {
		prefix = "▸ "
	}
	if timeWidth != 0 {
		timestamp := event.Timestamp
		if _, after, found := strings.Cut(timestamp, " "); found {
			timestamp = after
		}
		prefix += col(timestamp, timeWidth-1) + " "
	}
	level := col(string(event.Priority), levelWidth)
	tailWidth := max(0, width-lipgloss.Width(prefix)-levelWidth)
	tail := col(event.Tag, tagWidth-1) + " " + cell(event.Message, max(0, tailWidth-tagWidth))
	base := ink
	if active {
		base = selected
		tail = pad(tail, tailWidth)
	}
	alert := event.Priority == logcat.Error || event.Priority == logcat.Fatal || event.Priority == logcat.Assert
	switch m.logColorMode {
	case "plain":
		return base.Render(prefix + level + tail)
	case "level":
		style := base
		switch {
		case alert:
			style = base.Foreground(failure.GetForeground())
		case event.Priority == logcat.Warn:
			style = base.Foreground(warning.GetForeground())
		case event.Priority == logcat.Info:
			style = base.Foreground(accent.GetForeground())
		default:
			style = base.Foreground(muted.GetForeground())
		}
		return base.Render(prefix) + style.Render(level) + base.Render(tail)
	default:
		if alert {
			base = base.Foreground(failure.GetForeground())
		}
		return base.Render(prefix + level + tail)
	}
}

func logColumns(width int) (timeWidth, tagWidth int) {
	if width >= 64 {
		timeWidth = 15
	} else if width >= 50 {
		timeWidth = 13
	}
	return timeWidth, min(36, max(11, width/4))
}

func (m *model) footer() []string {
	var lines []string
	if m.footerRows() >= 3 {
		lines = append(lines, divider.Render(strings.Repeat("─", m.width)))
	}
	lines = append(lines, m.statusLine())
	if m.footerRows() == 4 {
		notice, style := m.notice()
		lines = append(lines, style.Render(col(" "+notice, m.width)))
	}
	return append(lines, m.keysLine())
}

func (m *model) statusLine() string {
	view := "FOLLOW"
	if m.paused {
		view = "PAUSED"
	} else if !m.follow {
		view = "BROWSE"
	}
	state := m.captureLabel() + "  │  " + view
	if m.recording != nil && !m.recording.isStopped() {
		state += "  │  RECORDING"
	}
	count := fmt.Sprintf("%d shown  │  %d retained", len(m.visible), m.store.Len())
	if lost := m.store.Evicted(); lost > 0 {
		count += fmt.Sprintf("  │  %d evicted", lost)
	}
	if m.width < 58 {
		state = m.captureLabel() + "/" + view
		if m.recording != nil && !m.recording.isStopped() {
			state += " REC"
		}
		count = fmt.Sprintf("%d/%d shown", len(m.visible), m.store.Len())
		if lost := m.store.Evicted(); lost > 0 {
			count += fmt.Sprintf(" +%d lost", lost)
		}
	}
	return splitLine(ink, " "+count, state+" ", m.width)
}

func (m *model) keysLine() string {
	notice, style := m.notice()
	if notice != "" && m.footerRows() < 4 {
		return splitLine(style, " "+notice, "? shortcuts ", m.width)
	}
	hints := [][2]string{{"d", "Device"}, {"a", "App"}, {"x", "Actions"}, {"m", "Mirror"}, {"/", "Filter"}, {"e", "Export"}, {"Ctrl+S", "PNG"}, {",", "Settings"}, {"Ctrl+K", "Commands"}, {"?", "Help"}}
	if m.width >= 140 {
		hints = append([][2]string{{"L", "Start"}, {"Ctrl+R", "Restart"}}, hints...)
	}
	if m.width < 120 {
		hints = [][2]string{{"x", "Actions"}, {"m", "Mirror"}, {"/", "Filter"}, {"e", "Export"}, {",", "Settings"}, {"?", "Help"}}
	}
	if m.width < 80 {
		hints = [][2]string{{"x", "Actions"}, {"/", "Filter"}, {",", "Settings"}, {"?", "Help"}}
	}
	if m.width < 46 {
		hints = [][2]string{{"x", "Actions"}, {",", "Settings"}, {"?", "Help"}}
	}
	var keys strings.Builder
	for index, hint := range hints {
		if index > 0 {
			keys.WriteString("  ")
		}
		keys.WriteString(accent.Render(hint[0]))
		keys.WriteString(muted.Render(" " + hint[1]))
	}
	return pad(ansi.Truncate(" "+keys.String(), m.width, ""), m.width)
}

func (m *model) notice() (string, lipgloss.Style) {
	switch {
	case m.filterProblem != "":
		return m.filterProblem, failure
	case m.problem != "":
		return m.problem, failure
	case m.lifecycleStatus != "":
		return m.lifecycleStatus, accent
	case m.appOpStatus != "":
		return m.appOpStatus, accent
	case m.loading != "":
		return m.loading + "…", muted
	case m.preview.enabled && m.preview.problem != "":
		return "Screen preview: " + m.preview.problem, failure
	case m.preview.layoutProblem != "":
		return m.preview.layoutProblem, failure
	case m.status != "":
		return m.status, accent
	default:
		return "", muted
	}
}

func (m *model) actionUnavailable(id action) bool {
	if id == actionScreenshot {
		return !m.previewAvailable()
	}
	if id == actionPreview || id == actionPreviewRefresh || id == actionPreviewAuto {
		return !m.previewAvailable() || id != actionPreview && !m.preview.enabled
	}
	if m.options.Demo && !m.replaying && (id == actionDevice || id == actionApp) {
		return false
	}
	if id == actionDevice {
		return !m.canManageDevices()
	}
	if id == actionApp || id == actionWake || id == actionReconnect {
		return m.offline() || id == actionWake && m.isIOS()
	}
	if id == actionRecord {
		return m.replaying
	}
	return false
}

func levelName(priority logcat.Priority) string {
	switch priority {
	case logcat.Verbose:
		return "Verbose"
	case logcat.Debug:
		return "Debug"
	case logcat.Info:
		return "Info"
	case logcat.Warn:
		return "Warn"
	case logcat.Error:
		return "Error"
	case logcat.Fatal:
		return "Fatal"
	case logcat.Assert:
		return "Assert"
	default:
		return string(priority)
	}
}

var inlineWhitespace = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ")

func cell(text string, width int) string {
	if width <= 0 {
		return ""
	}
	text = inlineWhitespace.Replace(logcat.SafeText(text))
	if len(text) <= width || lipgloss.Width(text) <= width {
		return text
	}
	if width == 1 {
		return "…"
	}
	return lipgloss.NewStyle().MaxWidth(width-1).Render(text) + "…"
}

func pad(text string, width int) string {
	return text + strings.Repeat(" ", max(0, width-lipgloss.Width(text)))
}

func col(text string, width int) string { return pad(cell(text, width), width) }

func splitLine(style lipgloss.Style, left, right string, width int) string {
	right = cell(right, max(0, width-4))
	leftWidth := width - lipgloss.Width(right) - 1
	return style.Render(col(left, leftWidth) + " " + right)
}
