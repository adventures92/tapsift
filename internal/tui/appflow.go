package tui

import (
	"context"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
)

type appViewMode int

const (
	appsAll appViewMode = iota
	appsRunning
	appsFavorites
	appViewCount
)

func (mode appViewMode) String() string {
	switch mode {
	case appsRunning:
		return "Running"
	case appsFavorites:
		return "Favorites"
	default:
		return "All"
	}
}

type activityLoaded struct {
	request uint64
	uids    map[uint32]struct{}
	err     error
}

func (m *model) discoverAppActivity(request uint64) tea.Cmd {
	if m.isIOS() {
		return nil
	}
	m.activityPending = true
	ctx, client, serial := m.ctx, m.client, m.device.Serial
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		uids, err := client.RunningUIDs(ctx, serial)
		return activityLoaded{request: request, uids: uids, err: err}
	}
}

func (m *model) applyActivity(msg activityLoaded) tea.Cmd {
	if msg.request != m.discovery {
		return nil
	}
	selected := m.appChoiceName()
	m.activityPending = false
	m.processUIDs = msg.uids
	m.activityProblem = ""
	if msg.err != nil {
		m.processUIDs = nil
		m.activityProblem = "Running state unavailable: " + msg.err.Error()
	}
	m.focusAppChoice(selected, m.choice)
	return nil
}

func (m *model) resetActivity() {
	m.processUIDs = nil
	m.activityPending = false
	m.activityProblem = ""
}

func (m *model) appVisible(app adb.Package) bool {
	switch m.appView {
	case appsRunning:
		return m.appProcessObserved(app)
	case appsFavorites:
		return m.config.IsFavorite(app.Name)
	default:
		return true
	}
}

func (m *model) appProcessObserved(app adb.Package) bool {
	if app.UID == nil {
		return false
	}
	_, observed := m.processUIDs[*app.UID]
	return observed
}

func (m *model) appActivityLabel(app adb.Package) string {
	if m.isIOS() {
		if metadata, ok := m.simulatorApps[app.Name]; !ok || metadata.ProcessPath == "" {
			return "path unavailable"
		}
		return "activity unknown"
	}
	switch {
	case app.UID == nil || m.processUIDs == nil:
		return "unknown"
	case !m.appProcessObserved(app):
		return "not observed"
	case m.packageUIDCounts[*app.UID] > 1:
		return "shared UID active"
	default:
		return "running"
	}
}

func (m *model) setAppView(mode appViewMode) {
	if m.viewOverlay != overlayApps || mode == m.appView {
		return
	}
	selected := m.appChoiceName()
	m.appView = mode
	m.focusAppChoice(selected, 0)
}

func (m *model) toggleFavorite() {
	if m.viewOverlay != overlayApps {
		return
	}
	app := m.appChoiceName()
	if app == "" {
		return
	}
	m.config.SetFavorite(app, !m.config.IsFavorite(app))
	m.savePreferences()
	m.sortApps()
	m.focusAppChoice(app, m.choice)
}

func (m *model) sortApps() {
	slices.SortStableFunc(m.apps, func(a, b adb.Package) int {
		if aFavorite, bFavorite := m.config.IsFavorite(a.Name), m.config.IsFavorite(b.Name); aFavorite != bFavorite {
			if aFavorite {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
}

func (m *model) appChoiceName() string {
	if m.viewOverlay != overlayApps {
		return ""
	}
	choices := m.choices()
	if m.choice < 0 || m.choice >= len(choices) {
		return ""
	}
	return m.apps[choices[m.choice].index].Name
}

func (m *model) focusAppChoice(name string, fallback int) {
	if m.viewOverlay != overlayApps {
		return
	}
	choices := m.choices()
	for i, choice := range choices {
		if m.apps[choice.index].Name == name {
			m.choice = i
			return
		}
	}
	m.choice = min(fallback, max(0, len(choices)-1))
}

func (m *model) openAppPicker() tea.Cmd {
	if m.device.Serial == "" {
		return m.openDevicePicker()
	}
	m.open(overlayApps)
	m.focusAppChoice(m.app.Name, 0)
	return m.discoverApps(false)
}
