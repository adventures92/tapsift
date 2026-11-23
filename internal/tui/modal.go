package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/logcat"
)

const (
	scopeY   = 1
	scopeGap = 3
)

type terminalRect struct {
	x, y          int
	width, height int
}

func (r terminalRect) contains(x, y int) bool {
	return x >= r.x && x < r.x+r.width && y >= r.y && y < r.y+r.height
}

type viewport struct {
	bounds terminalRect
	start  int
	rows   int
}

func newViewport(bounds terminalRect, focused, count int) viewport {
	rows := max(0, bounds.height)
	focused = min(max(0, focused), max(0, count-1))
	start := min(max(0, focused-rows/2), max(0, count-rows))
	return viewport{bounds: bounds, start: start, rows: rows}
}

func (v viewport) indexAt(x, y, count int) (int, bool) {
	if !v.bounds.contains(x, y) {
		return 0, false
	}
	index := v.start + y - v.bounds.y
	return index, index < count
}

func (m *model) hasLayout() bool { return m.width >= 32 && m.height >= 7 }

func (m *model) footerRows() int {
	if m.height >= 12 {
		return 4
	}
	if m.height >= 8 {
		return 3
	}
	return 2
}

func (m *model) logRows() int { return m.logViewport().rows }

func (m *model) logViewport() viewport {
	bounds := m.logBody()
	header := m.logHeaderRows()
	bounds.y += header
	bounds.height = max(0, bounds.height-header)
	return newViewport(bounds, m.cursor, len(m.visible))
}

func (m *model) logIndexAt(x, y int) (int, bool) {
	if !m.hasLayout() || m.viewOverlay != overlayNone {
		return 0, false
	}
	return m.logViewport().indexAt(x, y, len(m.visible))
}

func (m *model) scopeRegions() (terminalRect, terminalRect) {
	if m.contextVisible() {
		inner := m.workspaceLayout().context.inset()
		var device, app terminalRect
		y := inner.y
		for index, section := range m.contextSections() {
			if index > 0 {
				y++
			}
			height := 1
			for _, value := range section.values {
				if value != "" {
					height++
				}
			}
			region := terminalRect{inner.x, y, inner.width, max(0, min(height, inner.y+inner.height-y))}
			if section.name == "Device" {
				device = region
			} else if section.name == "App" {
				app = region
			}
			y += height
		}
		return device, app
	}
	width := m.width - scopeGap
	deviceWidth := width / 2
	return terminalRect{0, scopeY, deviceWidth, 1}, terminalRect{deviceWidth + scopeGap, scopeY, width - deviceWidth, 1}
}

func (m *model) headerClick(x, y int) (bool, tea.Cmd) {
	if !m.hasLayout() || m.viewOverlay != overlayNone || m.actionUnavailable(actionDevice) {
		return false, nil
	}
	device, app := m.scopeRegions()
	switch {
	case device.contains(x, y):
		return true, m.perform(actionDevice)
	case app.contains(x, y) && !m.actionUnavailable(actionApp):
		return true, m.perform(actionApp)
	default:
		return false, nil
	}
}

type modalLayout struct {
	bounds   terminalRect
	body     terminalRect
	contextY int
	tabsY    int
	tabCount int
	inputY   int
}

func (l modalLayout) titleY() int     { return l.bounds.y + 1 }
func (l modalLayout) footerY() int    { return l.bounds.y + l.bounds.height - 2 }
func (l modalLayout) innerWidth() int { return l.bounds.width - 2 }

func (m *model) modalLayout() modalLayout {
	if !m.hasLayout() || m.viewOverlay == overlayNone {
		return modalLayout{}
	}
	width, height := 74, 18
	switch m.viewOverlay {
	case overlayDevices:
		height = selectorHeight(m.deviceCandidateCount()+3, 7)
	case overlayApps:
		height = selectorHeight(len(m.apps), 7)
	case overlayHistory:
		height = selectorHeight(len(m.historyEntries), 5)
	case overlayHelp:
		width, height = 60, min(22, len(m.helpLines())+4)
	case overlayDetail:
		width, height = 86, 18
	case overlaySearch, overlayTag, overlayRegex, overlayThemePath:
		width, height = 62, 7
	case overlaySave:
		width, height = 92, 18
	case overlaySettings:
		width, height = 86, 18
	case overlayFilters:
		width, height = 86, 18
	case overlayAppActions, overlayAppPermissions, overlayPermissionControl:
		width, height = 86, 16
	case overlayAppReset:
		width, height = 86, 18
	case overlayMirrorStatus:
		width, height = 86, 18
	}
	width = min(m.width-2, width)
	minimum := 7
	if m.viewOverlay == overlayDevices && m.height >= 8 {
		minimum = 8
		height = max(height, minimum)
	}
	height = min(height, max(minimum, m.height-6))
	if m.viewOverlay == overlayDetail {
		height = min(height, max(7, len(m.detailLinesAt(width-4))+4))
	}
	layout := modalLayout{
		bounds:   terminalRect{(m.width - width) / 2, (m.height - height) / 2, width, height},
		contextY: -1,
		tabsY:    -1,
		inputY:   -1,
	}
	y := layout.titleY() + 1
	if m.viewOverlay == overlayAppActions || m.viewOverlay == overlayAppPermissions || m.viewOverlay == overlayPermissionControl {
		if height >= 8 {
			layout.contextY = y
			y++
		}
	} else if m.viewOverlay == overlaySettings {
		if height >= 8 {
			layout.contextY = y
			y++
		}
		layout.tabCount = int(settingsCategoryCount)
	} else if m.viewOverlay == overlayApps {
		if height >= 8 {
			layout.contextY = y
			y++
		}
		layout.tabCount = int(appViewCount)
	} else if m.viewOverlay == overlayDevices {
		if height >= 8 {
			layout.contextY = y
			y++
		}
		layout.tabCount = int(deviceViewCount)
	}
	if layout.tabCount != 0 {
		layout.tabsY = y
		y++
	}
	if m.isSelector() || m.editingFilter() || m.viewOverlay == overlaySave || m.viewOverlay == overlayAppReset || m.viewOverlay == overlayThemePath {
		layout.inputY = y
		y++
	}
	layout.body = terminalRect{layout.bounds.x + 1, y, layout.innerWidth(), layout.footerY() - y}
	return layout
}

func selectorHeight(count, chromeRows int) int {
	return min(18, max(7, count+chromeRows))
}

func (m *model) isSelector() bool {
	switch m.viewOverlay {
	case overlayDevices, overlayApps, overlayHistory, overlayPalette, overlaySettings, overlayAppActions, overlayAppPermissions, overlayPermissionControl:
		return true
	default:
		return false
	}
}

func (m *model) selectorViewport() viewport {
	rows, focus := m.selectorRows(m.choices())
	return newViewport(m.modalLayout().body, focus, len(rows))
}

func (m *model) detailRows() int { return max(1, m.modalLayout().body.height) }

func (l modalLayout) tabRegion(index int) terminalRect {
	size := l.innerWidth() / l.tabCount
	width := size
	if index == l.tabCount-1 {
		width += l.innerWidth() % l.tabCount
	}
	return terminalRect{l.bounds.x + 1 + index*size, l.tabsY, width, 1}
}

func (m *model) modalBounds() terminalRect { return m.modalLayout().bounds }

func (m *model) modalClick(x, y int) (bool, tea.Cmd) {
	if m.viewOverlay == overlayNone {
		return false, nil
	}
	layout := m.modalLayout()
	if !layout.bounds.contains(x, y) {
		return true, nil
	}
	if m.viewOverlay == overlaySave && y == layout.footerY() {
		first, second := m.saveButtonRegions(layout)
		if first.contains(x, y) && !m.save.writing {
			if m.saveCapturing || m.savePicking {
				m.open(overlayNone)
				return true, nil
			}
			return true, m.acceptSave()
		}
		if second.contains(x, y) && !m.save.writing && m.save.result == "" {
			m.open(overlayNone)
		}
		return true, nil
	}
	if m.viewOverlay == overlayApps {
		back := terminalRect{layout.bounds.x + 1, layout.titleY(), lipgloss.Width(" Device"), 1}
		if back.contains(x, y) {
			return true, m.openDevicePicker()
		}
	}
	for index := range layout.tabCount {
		if layout.tabRegion(index).contains(x, y) {
			if m.viewOverlay == overlaySettings {
				m.setSettingsCategory(settingsCategory(index))
			} else if m.viewOverlay == overlayApps {
				m.setAppView(appViewMode(index))
			} else {
				m.setDeviceView(deviceViewMode(index))
			}
			return true, nil
		}
	}
	if !m.isSelector() || m.selectorLoading() {
		return true, nil
	}
	choices := m.choices()
	rows, focus := m.selectorRows(choices)
	viewport := newViewport(layout.body, focus, len(rows))
	if row, ok := viewport.indexAt(x, y, len(rows)); ok && rows[row].group == "" {
		index := rows[row].choice
		if choices[index].canFavorite && layout.favoriteCell(y).contains(x, y) {
			m.choice = index
			if m.viewOverlay == overlayApps {
				m.toggleFavorite()
			} else {
				m.toggleDeviceFavorite()
			}
			return true, nil
		}
		if index == m.choice {
			return true, m.accept()
		}
		m.choice = index
	}
	return true, nil
}

func (l modalLayout) favoriteCell(y int) terminalRect {
	return terminalRect{l.body.x + lipgloss.Width(choiceMarker(true)), y, lipgloss.Width("☆"), 1}
}

func choiceMarker(focused bool) string {
	if focused {
		return "▸ "
	}
	return "  "
}

var modalBackground = lipgloss.Color("#222C25")

func (m *model) modal(layout modalLayout) string {
	width := layout.innerWidth()
	lines := make([]string, layout.bounds.height)
	row := func(y int, content string) { lines[y-layout.bounds.y] = content }
	for y := layout.bounds.y + 1; y < layout.bounds.y+layout.bounds.height-1; y++ {
		row(y, modalLine(ink, "", width))
	}
	title, placeholder, empty, keys := m.modalCopy()
	row(layout.titleY(), modalLine(accent, title, width))
	row(layout.footerY(), modalLine(muted, m.modalFooter(keys, layout), width))
	if layout.contextY >= 0 {
		context := m.focusedDeviceIdentity()
		if m.viewOverlay == overlayPermissionControl {
			context = m.permissionContext()
		} else if m.viewOverlay == overlayAppActions || m.viewOverlay == overlayAppPermissions {
			context = m.currentAppLabel() + " · " + m.currentDeviceLabel()
		} else if m.viewOverlay == overlaySettings {
			context = m.settingsContext()
		} else if m.viewOverlay == overlayApps {
			context = m.currentDeviceLabel()
			if m.options.Demo {
				context += " · simulated"
			}
			if m.activityPending {
				context += " · Checking running state…"
			}
		}
		row(layout.contextY, modalLine(muted, context, width))
	}
	if layout.tabsY >= 0 {
		var tabs strings.Builder
		for index := range layout.tabCount {
			style := muted.Background(modalBackground)
			w := layout.tabRegion(index).width
			label, active := m.tabLabel(index, w)
			if active {
				style = selected.Bold(true)
			}
			text := lipgloss.PlaceHorizontal(w, lipgloss.Center, cell(label, w))
			tabs.WriteString(style.Render(text))
		}
		row(layout.tabsY, tabs.String())
	}
	if layout.inputY >= 0 {
		style, text := muted, " /  "+placeholder
		if m.viewOverlay == overlaySave {
			style, text = ink, " Path › "+pathTail(m.input, max(1, width-10))+"▏"
			if !m.canType() {
				switch {
				case m.save.writing:
					text = " Writing files…"
				case m.saveCapturing:
					text = " Preparing screenshot…"
				case m.savePicking:
					text = " Choose a destination in the macOS Save dialog…"
				case m.save.result != "":
					text = " File saved."
				default:
					text = " Screenshot unavailable."
				}
			}
		} else if m.viewOverlay == overlayThemePath {
			style, text = ink, " Path › "+pathTail(m.input, max(1, width-10))+"▏"
		} else if m.viewOverlay == overlayAppReset {
			style, text = warning, " Confirm › "+m.input+"▏"
		} else if m.input != "" || m.editingFilter() {
			style, text = ink, " /  "+m.input+"▏"
		}
		row(layout.inputY, style.Background(modalBackground).Render(col(text, width)))
	}
	switch {
	case m.viewOverlay == overlayThemePath:
		row(layout.body.y, modalLine(muted, "Exported XML .itermcolors · terminal profiles stay unchanged", width))
	case m.viewOverlay == overlaySave:
		m.renderModalPage(layout, row, m.saveLines(width))
	case m.isSelector():
		m.renderChoices(layout, row, empty)
	case m.editingFilter():
		if m.filterProblem != "" {
			row(layout.body.y, modalLine(failure, "Invalid draft; applied filters retained: "+m.filterProblem, width))
		} else {
			row(layout.body.y, modalLine(muted, fmt.Sprintf("%d draft matches", len(m.visible)), width))
		}
	case m.viewOverlay == overlayHelp:
		m.renderModalPage(layout, row, m.helpLines())
	case m.viewOverlay == overlayDetail:
		m.renderModalPage(layout, row, m.detailLinesAt(width-2))
	case m.viewOverlay == overlayFilters:
		m.renderModalPage(layout, row, m.appliedFilterDetailLines(width-2))
	case m.viewOverlay == overlayAppReset:
		m.renderModalPage(layout, row, m.resetAppLines(width-2))
	case m.viewOverlay == overlayMirrorStatus:
		m.renderModalPage(layout, row, m.mirrorStatusLines(width-2))
	}
	lines[0] = divider.Render("╭" + strings.Repeat("─", width) + "╮")
	lines[len(lines)-1] = divider.Render("╰" + strings.Repeat("─", width) + "╯")
	for index := 1; index < len(lines)-1; index++ {
		lines[index] = divider.Render("│") + lines[index] + divider.Render("│")
	}
	return strings.Join(lines, "\n")
}

func (m *model) tabLabel(index, width int) (string, bool) {
	if m.viewOverlay == overlaySettings {
		return cell(settingsNames[index], width), index == int(m.settingsCategory)
	}
	if m.viewOverlay == overlayApps {
		mode := appViewMode(index)
		return mode.String(), m.appView == mode
	}
	label := deviceViewNames[index]
	if len(label) > width {
		label = deviceViewShortNames[index]
	}
	return label, m.deviceView == deviceViewMode(index)
}

func modalLine(style lipgloss.Style, value string, width int) string {
	return style.Background(modalBackground).Render(" " + col(value, max(0, width-2)) + " ")
}

func (m *model) selectorLoading() bool {
	return m.loading != "" && m.viewOverlay != overlayPalette && m.viewOverlay != overlaySettings
}

type selectorRow struct {
	choice int
	group  string
}

func (m *model) selectorRows(choices []listChoice) ([]selectorRow, int) {
	rows := make([]selectorRow, 0, len(choices))
	var lastGroup string
	focus := 0
	for index, choice := range choices {
		if m.viewOverlay == overlayDevices && m.deviceView == devicesAll && choice.group != lastGroup {
			rows = append(rows, selectorRow{group: choice.group})
			lastGroup = choice.group
		}
		if index == m.choice {
			focus = len(rows)
		}
		rows = append(rows, selectorRow{choice: index})
	}
	return rows, focus
}

func (m *model) renderChoices(layout modalLayout, row func(int, string), empty string) {
	choices := m.choices()
	width := layout.innerWidth()
	if m.selectorLoading() {
		row(layout.body.y, modalLine(muted, m.loading+"…", width))
		return
	}
	if len(choices) == 0 {
		if m.input != "" {
			empty = "No matches."
		}
		row(layout.body.y, modalLine(muted, empty, width))
		return
	}
	rows, focus := m.selectorRows(choices)
	viewport := newViewport(layout.body, focus, len(rows))
	for index := viewport.start; index < min(viewport.start+viewport.rows, len(rows)); index++ {
		y := viewport.bounds.y + index - viewport.start
		if group := rows[index].group; group != "" {
			row(y, modalLine(muted.Bold(true), group, width))
			continue
		}
		choice, style := choices[rows[index].choice], ink.Background(modalBackground)
		focused := index == focus
		if focused {
			style = selected
		}
		label := choiceLabel(choice, width)
		row(y, splitLine(style, choiceMarker(focused)+choice.name, label+" ", width))
	}
}

func choiceLabel(choice listChoice, width int) string {
	if choice.kind == "" {
		return cell(choice.label, width/3)
	}
	kind, separator := choice.kind, " · "
	if width < 48 {
		separator = " "
		if kind == "Android" {
			kind = "ADB"
		}
	}
	return cell(kind+separator+choice.label, width/2)
}

func (m *model) modalFooter(keys string, layout modalLayout) string {
	width := layout.innerWidth() - 2
	if m.viewOverlay == overlaySave {
		return m.saveKeys()
	}
	if width < 45 {
		if m.viewOverlay == overlaySettings {
			return "Tab category · Enter apply · Esc"
		}
		if m.viewOverlay == overlayApps {
			return "Tab  F star  Enter  Esc"
		}
		if m.viewOverlay == overlayDevices {
			return "Tab  F star  Enter  Esc"
		}
		if m.editingFilter() {
			return "Enter apply  Esc cancel"
		}
		if m.isSelector() {
			return "↑↓ select  Enter open  Esc"
		}
		return "↑↓ navigate   Esc close"
	}
	return keys
}

func (m *model) modalCopy() (title, placeholder, empty, keys string) {
	switch m.viewOverlay {
	case overlayThemePath:
		title, keys = "Import iTerm color preset", "Enter import   Ctrl+U clear   Esc cancel"
	case overlaySettings:
		title, placeholder, empty, keys = "Settings · "+settingsNames[m.settingsCategory], "Find a setting in this category", "No matching settings.", "Tab category   ↑↓ option   Enter apply   Esc close"
	case overlayAppActions:
		title, placeholder, empty, keys = "App Actions", "Find an app action", "No matching actions", "↑↓ choose   Enter run   Esc close"
	case overlayAppPermissions:
		title, placeholder, empty, keys = "Manage permissions · selected app", "Find a permission", "No matching permissions", "Enter manage   Esc cancel"
	case overlayPermissionControl:
		title, placeholder, empty, keys = m.permissionSelected.label+" · "+m.currentAppLabel(), "Find Allow or Revoke", "No matching actions", "Enter apply   Ctrl+R read state   Esc back"
	case overlayMirrorStatus:
		title, keys = "Mirror status", "↑↓ or Ctrl+U/D scroll   Enter or Esc close"
	case overlayAppReset:
		title, keys = "Clear app data and restart", "Type RESET then Enter   Esc cancel"
	case overlayFilters:
		title, keys = "Applied filters", "↑↓ scroll   Enter or Esc close"
	case overlaySave:
		title, keys = m.saveTitle(), m.saveKeys()
	case overlayDevices:
		title, placeholder, empty, keys = "Devices · ● current", "Filter name, type or ID", "No targets in this view. Ctrl+R refreshes.", "Tab view   F (Shift+F) star   Enter select/boot   Esc close"
		if m.options.Demo {
			title = "Devices · simulated · ● current"
		}
		if m.deviceView == devicesFavorites {
			empty = "No favorite targets. Press F on a device to star it."
		}
	case overlayApps:
		title, placeholder, empty, keys = "Device › Apps", "Filter package names", "No apps in this view.", "Tab view   F (Shift+F) star   Ctrl+B devices   Enter capture   Esc close"
		if m.activityPending {
			if m.appView == appsRunning {
				empty = "Checking running state…"
			}
		} else if m.activityProblem != "" {
			if m.appView == appsRunning {
				empty = m.activityProblem
			}
			placeholder += " · activity unavailable"
		}
	case overlayPalette:
		title, placeholder, empty, keys = "Commands", "Find a command", "No matching commands.", "Enter run   Esc close"
	case overlayHistory:
		title, placeholder, empty, keys = "Saved sessions", "Filter session ID, app or date", "No saved sessions. Press s in a capture to save it.", "Enter replay   Ctrl+R refresh   Esc close"
	case overlayHelp:
		title, keys = "Keyboard shortcuts", "↑↓ scroll   Esc close"
	case overlayDetail:
		title, keys = "Log entry", "↑↓ scroll   Esc close"
		if m.detail.Tag != "" {
			title += " · " + m.detail.Tag + " · " + levelName(m.detail.Priority)
		}
	case overlaySearch:
		title, keys = "Text contains", "Enter apply   Ctrl+U clear   Esc cancel"
	case overlayTag:
		title, keys = "Exact tag", "Enter apply   Ctrl+U clear   Esc cancel"
	case overlayRegex:
		title, keys = "Regular expression", "Enter apply   Ctrl+U clear   Esc cancel"
	}
	return
}

func (m *model) renderModalPage(layout modalLayout, row func(int, string), lines []string) {
	start := min(m.detailOffset, max(0, len(lines)-layout.body.height))
	for index, line := range lines[start:min(len(lines), start+layout.body.height)] {
		row(layout.body.y+index, modalLine(ink, line, layout.innerWidth()))
	}
}

func (m *model) helpLines() []string {
	var lines []string
	for _, binding := range [][2]string{{"Ctrl+K", "Open commands"}, {"↑/↓ j/k", "Move logs (also Ctrl+P/N)"}, {"Ctrl+U/D", "Page logs/help; Ctrl+U clears text editors"}, {"g / G", "First log / newest and follow"}, {"Enter", "Inspect selected row"}, {"[ / ]", "Previous / next session tab"}} {
		lines = append(lines, col(binding[0], 9)+binding[1])
	}
	for _, command := range actions {
		if command.id != actionHelp && command.key != "" && !m.actionUnavailable(command.id) {
			lines = append(lines, col(command.key, 9)+command.name)
		}
	}
	return lines
}

func (m *model) detailLines() []string {
	return m.detailLinesAt(max(1, m.modalLayout().innerWidth()-2))
}

func (m *model) detailLinesAt(width int) []string {
	event := m.detail
	info := event.Timestamp + "  ·  PID " + strconv.Itoa(event.PID) + "  ·  TID " + strconv.Itoa(event.TID)
	if event.Buffer != "" {
		info += "  ·  " + event.Buffer
	}
	if event.Truncated {
		info += "  ·  record truncated"
	}
	message := logcat.SafeText(event.Message)
	if message == "" {
		message = "(Empty message)"
	}
	lines := []string{info, ""}
	return append(lines, strings.Split(lipgloss.Wrap(message, width, ""), "\n")...)
}
