package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/logcat"
	"github.com/charmbracelet/x/ansi"
)

func (m *model) logHeaderRows() int {
	body := m.logBody()
	return len(m.logHeaderLines(body.width, body.height))
}

func (m *model) logHeaderLines(width, height int) []string {
	if width <= 0 || height <= 1 {
		return nil
	}
	// Keep a real log row available even when the filters are long.
	limit := height - 1
	columns := height >= 3
	if columns {
		limit--
	}
	rule := height >= 5
	if rule {
		limit--
	}
	bottomRule := height >= 6
	if bottomRule {
		limit--
	}
	limit = min(3, limit)
	lines := m.appliedFilterLines(width, limit)
	for index := range lines {
		for _, label := range []string{"[Severity=", "[Tag=", "[Text=", "[Regex="} {
			lines[index] = strings.ReplaceAll(lines[index], label, accent.Render(label))
		}
		lines[index] = ink.Render(lines[index])
	}
	if rule {
		lines = append(lines, divider.Render(strings.Repeat("─", width)))
	}
	if columns {
		lines = append(lines, m.columns(width))
	}
	if bottomRule {
		lines = append(lines, divider.Render(strings.Repeat("─", width)))
	}
	return lines
}

func (m *model) appliedFilterLines(width, limit int) []string {
	caption := "Applied"
	if m.editingFilter() && m.filterProblem == "" {
		if width < 46 && limit == 1 {
			caption = "Applied/draft"
		} else {
			caption = "Applied (draft view)"
		}
	}
	fields := m.appliedFilters()
	parts := []string{caption}
	for _, field := range fields {
		parts = append(parts, "["+field.label+"="+field.value+"]")
	}
	lines := strings.Split(lipgloss.Wrap(" "+strings.Join(parts, "  "), width, ""), "\n")
	if len(lines) <= limit {
		return lines
	}
	lines = lines[:limit]
	active := len(fields)
	if m.minPriority == "" {
		active--
	}
	hint := fmt.Sprintf(" … %d active · Ctrl+K inspect", active)
	if limit == 1 {
		// At minimum size, retain the draft indicator and make overflow explicit.
		hint = fmt.Sprintf(" …%d active Ctrl+K", active)
	}
	lines[limit-1] = ansi.Truncate(lines[limit-1], max(0, width-lipgloss.Width(hint)), "") + hint
	return lines
}

type appliedFilter struct{ label, value string }

func (m *model) appliedFilters() []appliedFilter {
	severity := "All"
	if m.minPriority != "" {
		severity = levelName(m.minPriority) + "+"
	}
	fields := []appliedFilter{{"Severity", severity}}
	for _, field := range []appliedFilter{{"Tag", m.tag}, {"Text", m.query}, {"Regex", m.regex}} {
		if field.value != "" {
			field.value = inlineWhitespace.Replace(logcat.SafeText(field.value))
			fields = append(fields, field)
		}
	}
	return fields
}

func (m *model) appliedFilterDetailLines(width int) []string {
	width = max(1, width)
	var lines []string
	for _, field := range m.appliedFilters() {
		text := field.label + "  " + field.value
		lines = append(lines, strings.Split(lipgloss.Wrap(text, width, ""), "\n")...)
	}
	return lines
}

type contextSection struct {
	name, key string
	values    []string
}

func (m *model) contextSections() []contextSection {
	var sections []contextSection
	section := func(name, key string, values ...string) {
		sections = append(sections, contextSection{name, key, values})
	}
	if m.replaying {
		section("Device", "d", m.currentDeviceLabel(), m.source)
		section("App", "", m.currentAppLabel())
	} else if m.options.File != "" {
		section("Device", "", "Capture file", m.source)
		section("App", "", "Scope unavailable")
	} else {
		device := m.device.Model
		if device == "" && m.device.Serial == "" {
			device = "Choose a device"
		}
		origin := ""
		if m.options.Demo {
			origin = "Simulated target"
		}
		section("Device", "d", device, m.device.Serial, origin)
		scope := ""
		if m.app.UID != nil {
			scope = fmt.Sprintf("UID %d", *m.app.UID)
		} else if m.isIOS() && m.app.Name != "" {
			scope = "Main executable · UTC"
		}
		section("App", "a", m.currentAppLabel(), scope)
	}
	records := fmt.Sprintf("%d retained", m.store.Len())
	if loss := m.store.Evicted(); loss != 0 {
		records += fmt.Sprintf(" · %d evicted", loss)
	}
	section("Buffer", "", records, fmt.Sprintf("%.1f KiB", float64(m.store.Bytes())/1024))
	if len(m.tabSummary) > 0 {
		section("Sessions", "[ ]", m.tabSummary...)
	}
	return sections
}

func (m *model) contextPanel(width int) []string {
	var lines []string
	for index, section := range m.contextSections() {
		if index > 0 {
			lines = append(lines, divider.Render(" "+strings.Repeat("─", max(0, width-2))))
		}
		name := section.name
		if section.key != "" {
			name += " [" + section.key + "]"
		}
		lines = append(lines, accent.Render(cell(" "+name, width)))
		for _, value := range section.values {
			if value != "" {
				lines = append(lines, ink.Render(cell(" "+value, width)))
			}
		}
	}
	return lines
}
