package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/simulator"
)

type appOperation int

const (
	appStart appOperation = iota
	appRestart
	appReset
	appGrant
	appStop
	appRevoke
)

type appBinding struct {
	generation                     uint64
	target, serial, transport, app string
	avd                            string
	uid                            uint32
	ios, demo                      bool
	simulatorApp                   simulator.App
}

type appOperationFinished struct {
	request    uint64
	binding    appBinding
	operation  appOperation
	permission string
	err        error
}

type permissionChoice struct{ id, label, unavailable string }

func (m *model) selectedAppBinding() (appBinding, string) {
	b := appBinding{generation: m.generation, target: m.activeTargetID, serial: m.device.Serial,
		transport: m.device.TransportID, app: m.app.Name, demo: m.options.Demo && !m.replaying,
		ios: strings.HasPrefix(m.activeTargetID, "ios:")}
	if m.app.UID != nil {
		b.uid = *m.app.UID
	}
	if m.replaying || m.options.File != "" || b.serial == "" || b.app == "" {
		return b, "Select a live device and app first"
	}
	if b.demo {
		return b, ""
	}
	if b.ios {
		if m.device.State != "booted" && m.device.State != "ready" {
			return b, "Boot the selected Simulator first"
		}
		app, ok := m.simulatorApps[b.app]
		if !ok || app.ProcessPath == "" {
			return b, "Refresh the selected Simulator app first"
		}
		if m.simulatorPath != "" && m.simulatorPath != app.ProcessPath {
			return b, "The Simulator app install changed; reselect it to rebind capture"
		}
		b.simulatorApp = app
	} else {
		if b.transport == "" || !connectedState(m.device.State) || m.app.UID == nil {
			return b, "A connected Android transport and verified app UID are required"
		}
		b.uid = *m.app.UID
		if strings.HasPrefix(b.serial, "emulator-") {
			var found bool
			b.avd, found = strings.CutPrefix(b.target, "avd:")
			if !found || b.avd == "" {
				return b, "Refresh targets to identify this emulator's AVD before app actions"
			}
		}
	}
	return b, ""
}

func (m *model) appActionChoices() []listChoice {
	_, unavailable := m.selectedAppBinding()
	reset := unavailable
	if strings.HasPrefix(m.activeTargetID, "ios:") {
		reset = "Unavailable on iOS Simulator"
	} else if m.width < 60 || m.height < 20 {
		reset = fmt.Sprintf("Needs a 60×%d terminal for confirmation", 20+m.originY)
	}
	choices := []listChoice{
		{index: int(appStart), name: "Start selected app", label: "L"},
		{index: int(appRestart), name: "Restart selected app", label: "Ctrl+R"},
		{index: int(appStop), name: "Stop selected app", label: "no data deletion"},
		{index: int(appReset), name: "Clear data and restart", label: "confirmation required"},
		{index: int(appGrant), name: "Manage permissions…", label: "allow / revoke"},
	}
	for index := range choices {
		reason := unavailable
		if choices[index].index == int(appReset) {
			reason = reset
		}
		if m.appOpBusy {
			reason = "An app action is already running"
		}
		if reason != "" {
			choices[index].label = "Disabled · " + reason
		}
	}
	return choices
}

func (m *model) appPermissionChoices() []permissionChoice {
	var result []permissionChoice
	if strings.HasPrefix(m.activeTargetID, "ios:") {
		for _, permission := range simulator.AppPermissions() {
			result = append(result, permissionChoice{id: permission.ID, label: permission.Label})
		}
		return append(result, permissionChoice{label: "Camera", unavailable: "Unsupported by simctl privacy"}, permissionChoice{label: "Notifications", unavailable: "Unsupported by simctl privacy"})
	}
	for _, permission := range adb.AppPermissions() {
		result = append(result, permissionChoice{id: permission.ID, label: permission.Label})
	}
	return result
}

func (m *model) acceptAppAction(operation appOperation) tea.Cmd {
	if m.appOpBusy {
		return nil
	}
	binding, reason := m.selectedAppBinding()
	if reason != "" {
		m.status = reason
		return nil
	}
	if operation == appGrant {
		m.permissionBinding = binding
		m.open(overlayAppPermissions)
		return nil
	}
	if operation == appReset {
		if binding.ios {
			m.status = "App data reset is unavailable on iOS Simulator"
			return nil
		}
		if m.width < 60 || m.height < 20 {
			m.status = fmt.Sprintf("Enlarge the terminal to 60×%d to review the data reset confirmation", 20+m.originY)
			return nil
		}
		m.resetBinding = binding
		m.detailOffset = 0
		m.open(overlayAppReset)
		return nil
	}
	m.open(overlayNone)
	return m.runAppOperation(operation, "")
}

func (m *model) confirmAppReset() tea.Cmd {
	if m.width < 60 || m.height < 20 {
		m.status = fmt.Sprintf("Enlarge the terminal to 60×%d to review the data reset confirmation", 20+m.originY)
		return nil
	}
	if m.input != "RESET" {
		return nil
	}
	current, reason := m.selectedAppBinding()
	if reason != "" || current != m.resetBinding || current.ios {
		m.problem = "Selected app changed; reopen App Actions before resetting data"
		m.open(overlayNone)
		return nil
	}
	m.open(overlayNone)
	return m.runAppOperation(appReset, "")
}

func (m *model) cancelAppOperation() {
	m.cancelPermissionRead()
	if m.appOpCancel != nil {
		m.appOpCancel()
		m.appOpCancel = nil
	}
	m.appOpRequest++
	m.appOpBusy, m.appOpStatus = false, ""
}

func (m *model) runAppOperation(operation appOperation, permission string) tea.Cmd {
	binding, reason := m.selectedAppBinding()
	if reason != "" {
		m.problem = reason
		return nil
	}
	if m.appOpBusy {
		return nil
	}
	if operation == appReset && binding.ios {
		m.problem = "App data reset is unavailable on iOS Simulator"
		return nil
	}
	if m.appMutationGate == nil {
		m.appMutationGate = make(chan struct{}, 1)
	}
	gate := m.appMutationGate
	select {
	case gate <- struct{}{}:
	default:
		m.problem = "Previous app action is still finishing; retry when it completes"
		return nil
	}
	m.appOpRequest++
	request := m.appOpRequest
	ctx, cancel := context.WithTimeout(m.ctx, 25*time.Second)
	m.appOpCancel, m.appOpBusy, m.problem = cancel, true, ""
	m.appOpStatus = "Running app action for " + binding.app
	client, sim := m.client, simulator.New(m.options.XcrunPath)
	result := make(chan tea.Msg, 1)
	m.appWorkers.Add(1)
	go func() {
		defer m.appWorkers.Done()
		defer cancel()
		msg := appOperationFinished{request: request, binding: binding, operation: operation, permission: permission}
		defer func() {
			<-gate
			result <- msg
		}()
		if !binding.demo {
			if binding.ios {
				switch operation {
				case appStart:
					msg.err = sim.StartApp(ctx, binding.serial, binding.simulatorApp)
				case appRestart:
					msg.err = sim.RestartApp(ctx, binding.serial, binding.simulatorApp)
				case appGrant:
					msg.err = sim.GrantPermission(ctx, binding.serial, binding.simulatorApp, permission)
				case appStop:
					msg.err = sim.StopApp(ctx, binding.serial, binding.simulatorApp)
				case appRevoke:
					msg.err = sim.RevokePermission(ctx, binding.serial, binding.simulatorApp, permission)
				}
			} else {
				msg.err = client.VerifyAppDevice(ctx, binding.serial, binding.avd)
				if msg.err == nil {
					switch operation {
					case appStart:
						msg.err = client.StartApp(ctx, binding.serial, binding.app, binding.uid)
					case appRestart:
						msg.err = client.RestartApp(ctx, binding.serial, binding.app, binding.uid)
					case appReset:
						msg.err = client.ClearAndRestartApp(ctx, binding.serial, binding.app, binding.uid)
					case appGrant:
						msg.err = client.GrantPermission(ctx, binding.serial, binding.app, permission, binding.uid)
					case appStop:
						msg.err = client.StopApp(ctx, binding.serial, binding.app, binding.uid)
					case appRevoke:
						msg.err = client.RevokePermission(ctx, binding.serial, binding.app, permission, binding.uid)
					}
				}
			}
		}
	}()
	return func() tea.Msg { return <-result }
}

func (m *model) applyAppOperation(msg appOperationFinished) tea.Cmd {
	if msg.request != m.appOpRequest {
		return nil
	}
	current, _ := m.selectedAppBinding()
	m.appOpBusy, m.appOpCancel, m.appOpStatus = false, nil, ""
	if current != msg.binding {
		return nil
	}
	if msg.err != nil {
		m.problem = "App action: " + msg.err.Error()
		return nil
	}
	verb := [...]string{"Started", "Restarted", "Cleared data and restarted", "Allowed permission for", "Stopped", "Revoked permission for"}[msg.operation]
	if msg.binding.demo {
		verb = "Simulated: " + verb
	}
	m.status = verb + " " + msg.binding.app
	if msg.operation == appGrant || msg.operation == appRevoke {
		m.status += "; some privacy changes may stop the app"
		if m.viewOverlay == overlayPermissionControl {
			return m.readPermissionState()
		}
	}
	return nil
}

func (m *model) finishAppOperations() error {
	done := make(chan struct{})
	go func() { m.appWorkers.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-time.After(3 * time.Second):
		return errors.New("app action cleanup did not finish within 3 seconds")
	}
}

func (m *model) resetAppLines(width int) []string {
	text := fmt.Sprintf("Deletes local app data, sessions and settings. This cannot be undone.\n\nApp: %s\nDevice: %s\nAndroid user %d · UID %d\n\nThe selected app will then restart. Type RESET and press Enter to confirm. Esc cancels.", m.resetBinding.app, m.resetBinding.serial, m.resetBinding.uid/100000, m.resetBinding.uid)
	return strings.Split(lipgloss.Wrap(text, max(1, width-2), ""), "\n")
}
