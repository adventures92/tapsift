package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/charmbracelet/x/ansi"
)

var (
	ink           = lipgloss.NewStyle().Foreground(lipgloss.Color("#E4EBDD"))
	muted         = lipgloss.NewStyle().Foreground(lipgloss.Color("#A1AEA0"))
	accent        = lipgloss.NewStyle().Foreground(lipgloss.Color("#BDE487")).Bold(true)
	warning       = lipgloss.NewStyle().Foreground(lipgloss.Color("#EDBC77"))
	failure       = lipgloss.NewStyle().Foreground(lipgloss.Color("#F3A296"))
	selected      = lipgloss.NewStyle().Foreground(lipgloss.Color("#F0F7EC")).Background(lipgloss.Color("#35453B"))
	header        = lipgloss.NewStyle().Foreground(lipgloss.Color("#E4EBDD")).Background(lipgloss.Color("#27342B")).Bold(true)
	divider       = lipgloss.NewStyle().Foreground(lipgloss.Color("#697E6F"))
	scopeBar      = muted.Background(lipgloss.Color("#222C25"))
	statusBar     = ink.Background(lipgloss.Color("#27342B"))
	statusKeys    = muted.Background(lipgloss.Color("#222C25"))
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
)

var actions = []struct {
	id   action
	name string
	key  string
}{
	{actionDevice, "Choose device", "d"},
	{actionApp, "Choose app", "a"},
	{actionWake, "Send wake key to selected Android device", "w"},
	{actionReconnect, "Reconnect original target and app", "R"},
	{actionRecord, "Start or stop private session recording", "s"},
	{actionHistory, "Open saved session history", "h"},
	{actionSearch, "Search logs", "/"},
	{actionTag, "Filter by exact tag", "t"},
	{actionRegex, "Filter by regular expression", "r"},
	{actionSeverity, "Cycle minimum severity", "l"},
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
			choices = append(choices, listChoice{index: index, name: command.name, label: command.key})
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
	var content string
	if !m.hasLayout() {
		content = cell("TapSift · enlarge terminal", m.width)
	} else {
		lines := append([]string{m.headerLine(), m.scopeLine()}, m.logPanel()...)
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
	view.BackgroundColor = lipgloss.Color("#181F1A")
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
	if m.options.Demo && !m.replaying {
		name += "  ·  Demo"
	}
	return header.Render(col(" "+name, m.width))
}

func (m *model) scopeLine() string {
	device, app := m.currentDeviceLabel(), m.currentAppLabel()
	if m.actionUnavailable(actionDevice) {
		return scopeBar.Render(col(" Source  "+m.source, m.width))
	}
	deviceRegion, appRegion := m.scopeRegions()
	deviceStyle, appStyle := scopeBar, scopeBar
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
	width := viewport.bounds.width
	sideWidth := viewport.bounds.x - logSidebarGap
	filter := "All levels"
	if m.minPriority != "" {
		filter = levelName(m.minPriority) + "+"
	}
	left := " Logs  ·  " + filter
	if m.query != "" {
		left += "  ·  text=" + m.query
	}
	if m.tag != "" {
		left += "  ·  tag=" + m.tag
	}
	if m.regex != "" {
		left += "  ·  regex=" + m.regex
	}
	logs := []string{accent.Render(cell(left, width)), m.columns(width)}
	if len(m.visible) == 0 {
		logs = append(logs, muted.Render(cell("  "+m.emptyText(), width)))
	} else {
		for index := viewport.start; index < min(viewport.start+viewport.rows, len(m.visible)); index++ {
			logs = append(logs, m.logRow(m.visible[index], width, index == m.cursor))
		}
	}
	for len(logs) < viewport.rows+logHeadingRows {
		logs = append(logs, "")
	}
	if sideWidth <= 0 {
		return logs
	}
	contextLines := m.contextPanel(sideWidth)
	for index := range logs {
		var info string
		if index < len(contextLines) {
			info = contextLines[index]
		}
		logs[index] = pad(info, sideWidth) + divider.Render(" │ ") + logs[index]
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

func (m *model) contextPanel(width int) []string {
	label := func(value string) string { return muted.Render(cell(" "+value, width)) }
	value := func(value string) string { return ink.Render(cell(" "+value, width)) }
	lines := []string{accent.Render(" Source"), ""}
	if m.options.Demo {
		lines = append(lines, value("Demo fixture"), label("Simulated targets"))
	} else if m.offline() {
		lines = append(lines, value(m.source), label("Recorded Logcat"))
	} else {
		device := m.device.Serial
		if device == "" {
			device = "Choose a device  d"
		}
		app := m.app.Name
		if app == "" {
			app = "Choose an app  a"
		}
		lines = append(lines, label("DEVICE"), value(device))
		if m.device.Model != "" {
			lines = append(lines, label(m.device.Model))
		}
		lines = append(lines, "", label("APP"), value(app))
		if m.app.UID != nil {
			lines = append(lines, label(fmt.Sprintf("UID %d", *m.app.UID)))
		} else if m.isIOS() && m.app.Name != "" {
			lines = append(lines, label("Main executable · UTC"))
		}
	}
	if bytes := m.store.Bytes(); bytes > 0 {
		lines = append(lines, "", label("BUFFER"), value(fmt.Sprintf("%.1f KiB retained", float64(bytes)/1024)))
	}
	return lines
}

func (m *model) columns(width int) string {
	title := "  L  TAG               MESSAGE"
	if width >= 64 {
		title = "  TIME           L  TAG               MESSAGE"
	}
	return muted.Render(cell(title, width))
}

func (m *model) logRow(event logcat.Event, width int, active bool) string {
	const levelWidth, tagWidth = 3, 18
	prefix := "  "
	if active {
		prefix = "▸ "
	}
	if width >= 64 {
		timestamp := event.Timestamp
		if _, after, found := strings.Cut(timestamp, " "); found {
			timestamp = after
		}
		prefix += col(timestamp, 15)
	}
	level := col(string(event.Priority), levelWidth)
	tail := col(event.Tag, tagWidth) + cell(event.Message, max(0, width-lipgloss.Width(prefix)-levelWidth-tagWidth))
	if active {
		return selected.Render(pad(prefix+level+tail, width))
	}
	levelStyle := muted
	switch event.Priority {
	case logcat.Warn:
		levelStyle = warning
	case logcat.Error, logcat.Fatal, logcat.Assert:
		levelStyle = failure
	case logcat.Info:
		levelStyle = accent
	}
	return muted.Render(prefix) + levelStyle.Render(level) + ink.Render(tail)
}

func (m *model) footer() []string {
	var lines []string
	if m.footerRows() == 3 {
		lines = append(lines, divider.Render(strings.Repeat("─", m.width)))
	}
	return append(lines, m.statusLine(), m.keysLine())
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
	return splitLine(statusBar, " "+count, state+" ", m.width)
}

func (m *model) keysLine() string {
	notice, style := m.notice()
	if notice != "" {
		return splitLine(style.Background(modalBackground), " "+notice, "? shortcuts ", m.width)
	}
	keys := " / search  t tag  r regex  Space pause  h history  Ctrl+K commands  ? shortcuts"
	if m.width < 80 {
		keys = " / search  Ctrl+K commands  ? shortcuts"
	}
	if m.width < 46 {
		keys = " Ctrl+K commands   ? shortcuts"
	}
	return statusKeys.Render(col(keys, m.width))
}

func (m *model) notice() (string, lipgloss.Style) {
	switch {
	case m.filterProblem != "":
		return m.filterProblem, failure
	case m.problem != "":
		return m.problem, failure
	case m.lifecycleStatus != "":
		return m.lifecycleStatus, accent
	case m.loading != "":
		return m.loading + "…", muted
	case m.status != "":
		return m.status, accent
	default:
		return "", muted
	}
}

func (m *model) actionUnavailable(id action) bool {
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
