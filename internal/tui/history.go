package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/history"
	"github.com/adventures92/tapsift/internal/logcat"
)

func (m *model) historyRepository() (*history.Repository, error) {
	dir := m.options.HistoryDir
	if dir == "" {
		var err error
		dir, err = history.DefaultDir()
		if err != nil {
			return nil, err
		}
	}
	return history.New(dir, history.Limits{})
}

func (m *model) captureMetadata() history.Metadata {
	metadata := history.Metadata{Source: "adb", Scope: "app_uid", Device: m.device.Serial, App: m.app.Name, UID: m.app.UID, Target: m.activeTargetID}
	switch {
	case m.options.Demo:
		metadata = history.Metadata{Source: "demo", Scope: "synthetic"}
	case m.isIOS():
		metadata = history.Metadata{Source: "simulator", Scope: "app_process_path", Device: m.device.Serial, Target: m.activeTargetID, App: m.app.Name}
	case m.options.File != "":
		metadata = history.Metadata{Source: "file", Scope: "offline_unscoped", Input: m.options.File}
	}
	return metadata
}

type recordingFinished struct {
	recording *recording
	metadata  history.Metadata
	err       error
}

func (m *model) beginRecording(seed []logcat.Event, lost uint64) tea.Cmd {
	if m.recording != nil && !m.recording.isStopped() {
		return nil
	}
	repo, err := m.historyRepository()
	if err != nil {
		m.problem = "Save history: " + err.Error()
		return nil
	}
	meta := m.captureMetadata()
	meta.LostPrefix = lost
	writer, err := repo.Begin(meta)
	if err != nil {
		m.problem = "Save history: " + err.Error()
		return nil
	}
	id := writer.Metadata().ID
	r := newRecording(writer, seed)
	m.recording = r
	m.recordings = append(m.recordings, r)
	m.status = "Saving session " + id
	if m.complete {
		state := m.captureStatus
		if state == "" {
			state = history.StatusInterrupted
		}
		r.stop(state)
	}
	return func() tea.Msg {
		<-r.done
		r.mu.Lock()
		err := r.err
		r.mu.Unlock()
		return recordingFinished{r, r.writer.Metadata(), err}
	}
}

func (m *model) applyRecordingFinished(msg recordingFinished) tea.Cmd {
	if m.recording != msg.recording {
		return nil
	}
	m.recording = nil
	if msg.err != nil {
		m.problem = "History save: " + msg.err.Error()
		return nil
	}
	m.status = fmt.Sprintf("Saved %d records as %s (%s)", msg.metadata.Saved, msg.metadata.ID, msg.metadata.Status)
	if msg.metadata.Dropped > 0 {
		m.problem = fmt.Sprintf("Saved prefix reached the history limit: %d records not saved", msg.metadata.Dropped)
	}
	return nil
}

type historyListed struct {
	request uint64
	entries []history.Metadata
	err     error
}
type historyLoaded struct {
	request uint64
	session history.Session
	err     error
}

func (m *model) listHistory() tea.Cmd {
	m.cancelTargetWait()
	m.discovery++
	m.open(overlayHistory)
	m.loading = "Reading saved sessions"
	m.historyRequest++
	repo, err := m.historyRepository()
	request := m.historyRequest
	return func() tea.Msg {
		if err != nil {
			return historyListed{request: request, err: err}
		}
		entries, err := repo.List()
		return historyListed{request, entries, err}
	}
}

func (m *model) applyHistoryList(msg historyListed) tea.Cmd {
	if msg.request != m.historyRequest {
		return nil
	}
	m.loading = ""
	if msg.err != nil {
		m.problem = "Read history: " + msg.err.Error()
		return nil
	}
	m.historyEntries = msg.entries
	m.choice = 0
	return nil
}

func (m *model) loadHistory(id string) tea.Cmd {
	m.cancelTargetWait()
	m.discovery++
	m.loading = "Opening saved session"
	m.historyRequest++
	repo, err := m.historyRepository()
	request := m.historyRequest
	return func() tea.Msg {
		if err != nil {
			return historyLoaded{request: request, err: err}
		}
		session, err := repo.Load(id)
		return historyLoaded{request, session, err}
	}
}

func (m *model) applyHistoryLoaded(msg historyLoaded) tea.Cmd {
	if msg.request != m.historyRequest {
		return nil
	}
	m.loading = ""
	if msg.err != nil {
		m.problem = "Open history: " + msg.err.Error()
		return nil
	}
	m.resetCapture()
	m.open(overlayNone)
	m.replaying = true
	meta := msg.session.Metadata
	m.replayMetadata = &meta
	m.source = "Session " + meta.ID
	m.problem = ""
	for _, record := range msg.session.Records {
		m.store.Add(record.Event)
	}
	m.complete = true
	m.captureStatus = meta.Status
	m.recompute()
	m.status = fmt.Sprintf("Replaying %d saved records (%s)", meta.Saved, meta.Status)
	if meta.Status != history.StatusCompleted || meta.Dropped > 0 || meta.LostPrefix > 0 || meta.PartialTail {
		m.problem = "Saved session is incomplete; inspect history metadata for interruptions or omitted records."
	}
	return nil
}
