package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
)

type permissionStateLoaded struct {
	request   uint64
	binding   appBinding
	id, state string
	err       error
}

func (m *model) cancelPermissionRead() {
	if m.permissionCancel != nil {
		m.permissionCancel()
		m.permissionCancel = nil
	}
	m.permissionRequest++
	m.permissionReading = false
	m.permissionState = "unknown"
}

func (m *model) openPermissionControl(permission permissionChoice) tea.Cmd {
	m.permissionSelected = permission
	m.open(overlayPermissionControl)
	return m.readPermissionState()
}

func (m *model) readPermissionState() tea.Cmd {
	m.cancelPermissionRead()
	m.permissionError = ""
	binding, reason := m.selectedAppBinding()
	if reason != "" || binding != m.permissionBinding {
		m.permissionError = "Selected app changed; reopen App Actions"
		return nil
	}
	if binding.ios || binding.demo {
		return nil
	}
	m.permissionReading = true
	ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
	m.permissionCancel = cancel
	request, id, client := m.permissionRequest, m.permissionSelected.id, m.client
	result := make(chan tea.Msg, 1)
	m.appWorkers.Add(1)
	go func() {
		defer m.appWorkers.Done()
		defer cancel()
		msg := permissionStateLoaded{request: request, binding: binding, id: id}
		msg.err = client.VerifyAppDevice(ctx, binding.serial, binding.avd)
		if msg.err == nil {
			msg.state, msg.err = client.PermissionState(ctx, binding.serial, binding.app, id, binding.uid)
		}
		result <- msg
	}()
	return func() tea.Msg { return <-result }
}

func (m *model) applyPermissionState(msg permissionStateLoaded) {
	if m.viewOverlay != overlayPermissionControl || msg.request != m.permissionRequest || msg.id != m.permissionSelected.id {
		return
	}
	current, reason := m.selectedAppBinding()
	m.permissionReading, m.permissionCancel = false, nil
	if reason != "" || current != msg.binding || current != m.permissionBinding {
		m.permissionState, m.permissionError = "unknown", "Selected app changed; reopen App Actions"
		return
	}
	if msg.err != nil {
		m.permissionState, m.permissionError = "unknown", msg.err.Error()
		return
	}
	m.permissionState = msg.state
}

func (m *model) acceptPermissionControl(operation appOperation) tea.Cmd {
	if m.permissionReading || m.appOpBusy {
		return nil
	}
	current, reason := m.selectedAppBinding()
	if reason != "" || current != m.permissionBinding {
		m.permissionError = "Selected app changed; reopen App Actions"
		return nil
	}
	if operation != appGrant && operation != appRevoke {
		return nil
	}
	m.permissionState = "unknown"
	m.permissionError = ""
	return m.runAppOperation(operation, m.permissionSelected.id)
}

func (m *model) permissionControlChoices() []listChoice {
	allow, revoke := "", ""
	if m.permissionState == "granted" {
		allow = "current"
	}
	if m.permissionState == "denied" {
		revoke = "current"
	}
	if m.permissionReading {
		allow, revoke = "Reading state…", "Reading state…"
	}
	if m.appOpBusy {
		allow, revoke = "Updating…", "Updating…"
	}
	return []listChoice{{index: int(appGrant), name: "Allow " + m.permissionSelected.label, label: allow}, {index: int(appRevoke), name: "Revoke " + m.permissionSelected.label, label: revoke}}
}

func (m *model) permissionContext() string {
	if m.permissionReading {
		return "Checking current Android runtime grant…"
	}
	if m.permissionError != "" {
		return "State unavailable: " + m.permissionError
	}
	if m.permissionBinding.ios {
		return "State unavailable on Simulator; choose an explicit Allow or Revoke"
	}
	if m.permissionBinding.demo {
		return "Demo · no device state read or changed"
	}
	if m.packageUIDCounts[m.permissionBinding.uid] > 1 {
		return "Shared UID · changing this grant can affect other packages"
	}
	return "Android runtime grant: " + m.permissionState + " · app-ops and device policy can differ"
}
