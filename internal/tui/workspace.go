package tui

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/preferences"
)

const (
	islandGap  = 1
	contextMin = 24
	contextMax = 27
	mirrorMin  = 24
	mirrorMax  = 50
)

type workspaceLayout struct {
	logs, context, preview terminalRect
	bordered               bool
}

func (m *model) contextVisible() bool {
	return m.hasLayout() && m.width >= 120 && m.height-2-m.footerRows() >= 8
}

func (m *model) workspaceTop() int {
	if m.contextVisible() {
		return 0
	}
	return 2
}

func (m *model) workspaceLayout() workspaceLayout {
	top := m.workspaceTop()
	rows := max(0, m.height-top-m.footerRows())
	layout := workspaceLayout{bordered: rows >= 5}
	if !m.hasLayout() {
		return layout
	}
	panel := func(x, width int) terminalRect { return terminalRect{x, top, width, rows} }
	start, end := 0, m.width
	if m.contextVisible() {
		contextWidth := min(contextMax, max(contextMin, m.width/5))
		layout.context = panel(0, contextWidth)
		start = contextWidth + islandGap
	}
	if m.preview.enabled && m.previewFits() {
		logMinimum := min(64, max(48, m.width/2))
		// The two log borders are outside the reserved log content width.
		maximum := min(mirrorMax, m.width*3/10, end-start-islandGap-logMinimum-2)
		previewWidth := m.previewFitWidth(rows, maximum)
		if m.preview.side == preferences.PreviewLeft {
			layout.preview = panel(start, previewWidth)
			start += previewWidth + islandGap
		} else {
			layout.preview = panel(end-previewWidth, previewWidth)
			end -= previewWidth + islandGap
		}
		layout.preview.height = m.previewFitHeight(previewWidth, rows)
	}
	layout.logs = panel(start, end-start)
	return layout
}

func (m *model) previewFitWidth(rows, maximum int) int {
	width, height := m.previewFrameSize()
	cw, ch := m.previewCellSize()
	imageRows := max(1, rows-6)
	desired := 2 + math.Ceil(float64(imageRows)*float64(ch)*float64(width)/(float64(cw)*float64(height)))
	if m.wantsPixels() && m.pixels.cellWidth > 0 && m.pixels.cellHeight > 0 && m.pixels.frame.Width > 0 {
		desired = min(desired, 2+math.Ceil(float64(width)/float64(cw)))
	}
	return int(min(float64(maximum), max(mirrorMin, desired)))
}

func (m *model) previewFrameSize() (width, height int) {
	width, height = m.pixels.frame.Width, m.pixels.frame.Height
	if (width < 1 || height < 1) && m.preview.frame != nil {
		width, height = m.preview.frame.Bounds().Dx(), m.preview.frame.Bounds().Dy()
	}
	if width < 1 || height < 1 {
		width, height = 9, 16
	}
	return width, height
}

func (m *model) previewFitHeight(width, maximum int) int {
	fw, fh := m.previewFrameSize()
	cw, ch := m.previewCellSize()
	scale := float64(max(1, width-2)*cw) / float64(fw)
	if !m.wantsPixels() && m.preview.frame != nil || m.pixels.cellWidth > 0 && m.pixels.cellHeight > 0 && m.pixels.frame.Width > 0 {
		scale = min(1, scale)
	}
	imageRows := int(math.Ceil(float64(fh) * scale / float64(ch)))
	chrome := 5 + len(m.previewNotes(max(1, width-2)))
	return min(maximum, max(chrome+1, imageRows+chrome))
}

func (m *model) previewCellSize() (int, int) {
	if !m.wantsPixels() {
		return 1, 2
	}
	cw, ch := m.pixels.cellWidth, m.pixels.cellHeight
	if cw < 1 || ch < 1 {
		return 1, 2
	}
	return cw, ch
}

func (r terminalRect) inset() terminalRect {
	return terminalRect{r.x + 1, r.y + 1, max(0, r.width-2), max(0, r.height-2)}
}

func (m *model) logBody() terminalRect {
	layout := m.workspaceLayout()
	if layout.bordered {
		return layout.logs.inset()
	}
	return layout.logs
}

var (
	contextPanelEdge = lipgloss.NewStyle().Foreground(lipgloss.Color("#62756A"))
	logPanelEdge     = lipgloss.NewStyle().Foreground(lipgloss.Color("#759082"))
	previewPanelEdge = contextPanelEdge
)

func island(r terminalRect, name string, body []string, edge lipgloss.Style) []string {
	inner := r.inset()
	label := cell(name, max(0, inner.width-4))
	lines := make([]string, r.height)
	lines[0] = edge.Render("╭─ ") + accent.Render(label) + edge.Render(" "+strings.Repeat("─", inner.width-3-lipgloss.Width(label))+"╮")
	for index := range inner.height {
		var content string
		if index < len(body) {
			content = body[index]
		}
		lines[index+1] = edge.Render("│") + pad(content, inner.width) + edge.Render("│")
	}
	lines[len(lines)-1] = edge.Render("╰" + strings.Repeat("─", inner.width) + "╯")
	return lines
}

func (m *model) workspaceLines() []string {
	layout := m.workspaceLayout()
	if !layout.bordered {
		return m.logPanel()
	}
	type panel struct {
		x     int
		width int
		lines []string
	}
	panels := []panel{{layout.logs.x, layout.logs.width, island(layout.logs, "Logs", m.logPanel(), logPanelEdge)}}
	if layout.context.width > 0 {
		panels = append(panels, panel{layout.context.x, layout.context.width, island(layout.context, "Context", m.contextPanel(layout.context.inset().width), contextPanelEdge)})
	}
	if layout.preview.width > 0 {
		panels = append(panels, panel{layout.preview.x, layout.preview.width, island(layout.preview, m.previewTitle(), m.previewPanel(layout.preview.inset()), previewPanelEdge)})
	}
	slices.SortFunc(panels, func(a, b panel) int { return cmp.Compare(a.x, b.x) })
	lines := make([]string, layout.logs.height)
	for index := range lines {
		var line strings.Builder
		x := 0
		for _, pane := range panels {
			line.WriteString(strings.Repeat(" ", pane.x-x))
			if index < len(pane.lines) {
				line.WriteString(pane.lines[index])
			} else {
				line.WriteString(strings.Repeat(" ", pane.width))
			}
			x = pane.x + pane.width
		}
		lines[index] = line.String()
	}
	return lines
}
