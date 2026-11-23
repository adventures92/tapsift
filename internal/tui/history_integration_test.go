package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/devices"
	"github.com/adventures92/tapsift/internal/history"
	"github.com/adventures92/tapsift/internal/logcat"
)

func historyModel(t *testing.T) (*model, *history.Repository) {
	t.Helper()
	m := newModel(context.Background(), Options{
		Demo: true, HistoryDir: filepath.Join(t.TempDir(), "history"),
	})
	repo, err := m.historyRepository()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, recording := range m.recordings {
			recording.stop(history.StatusInterrupted)
			select {
			case <-recording.done:
			case <-time.After(5 * time.Second):
				t.Error("history writer did not finish")
			}
		}
	})
	return m, repo
}

func pressHistoryKey(m *model, r rune) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	return cmd
}

func startHistoryRecording(t *testing.T, m *model) (*recording, tea.Cmd) {
	t.Helper()
	cmd := pressHistoryKey(m, 's')
	if cmd == nil || m.recording == nil {
		t.Fatalf("could not start saving: %s", m.problem)
	}
	return m.recording, cmd
}

func awaitHistoryRecording(t *testing.T, m *model, recording *recording, cmd tea.Cmd) recordingFinished {
	t.Helper()
	select {
	case <-recording.done:
	case <-time.After(5 * time.Second):
		t.Fatal("history writer did not finish")
	}
	finished := cmd().(recordingFinished)
	m.Update(finished)
	return finished
}

func loadSavedHistory(t *testing.T, repo *history.Repository, id string) history.Session {
	t.Helper()
	session, err := repo.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

func useLiveHistorySource(m *model) {
	uid := uint32(10101)
	m.options.Demo = false
	m.device = adb.Device{Serial: "emulator-5554", State: "device"}
	m.activeTargetID = "avd:old"
	m.app = adb.Package{Name: "com.example.original", UID: &uid}
}

func replayNewestHistory(t *testing.T, m *model) {
	t.Helper()
	list := pressHistoryKey(m, 'h')
	if list == nil {
		t.Fatal("history key did not start listing")
	}
	m.Update(list())
	if m.viewOverlay != overlayHistory || len(m.historyEntries) == 0 {
		t.Fatalf("history list is empty: %s", m.problem)
	}
	_, load := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if load == nil {
		t.Fatal("history selection did not start loading")
	}
	m.Update(load())
	if !m.replaying || m.replayMetadata == nil || m.viewOverlay != overlayNone {
		t.Fatalf("history selection did not open replay: %s", m.problem)
	}
}

func TestSaveCompletedDemoRetainsHiddenEventsAndReportsEviction(t *testing.T) {
	m, repo := historyModel(t)
	m.store = logcat.NewStore(2)
	hidden := logcat.Event{Tag: "Cache", Message: "cache read", Raw: "cache read"}
	visible := logcat.Event{Tag: "Auth", Message: "signed in", Raw: "signed in"}
	m.Update(captured{events: []logcat.Event{{Message: "old"}, hidden, visible}, done: true})
	sendText(m, "/auth")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if list, err := repo.List(); err != nil || len(list) != 0 {
		t.Fatalf("capture persisted without opt-in: %+v, %v", list, err)
	}
	recording, cmd := startHistoryRecording(t, m)
	finished := awaitHistoryRecording(t, m, recording, cmd)
	if finished.err != nil {
		t.Fatal(finished.err)
	}
	saved := loadSavedHistory(t, repo, finished.metadata.ID)
	meta := saved.Metadata
	if meta.Status != history.StatusCompleted || meta.Source != "demo" || meta.Scope != "synthetic" ||
		meta.LostPrefix != 1 || meta.Saved != 2 || meta.Dropped != 0 || meta.Device != "" || meta.App != "" || meta.UID != nil {
		t.Fatalf("saved demo metadata: %+v", meta)
	}
	if len(saved.Records) != 2 || saved.Records[0].Event != hidden || saved.Records[1].Event != visible {
		t.Fatalf("saved records did not match the retained capture: %+v", saved.Records)
	}
	if m.query != "auth" || len(m.visible) != 1 || m.visible[0] != visible {
		t.Fatalf("saving changed the active filter: %q %+v", m.query, m.visible)
	}

	replayNewestHistory(t, m)
	if m.replayMetadata.ID != meta.ID || m.store.Len() != 2 || m.query != "auth" || len(m.visible) != 1 ||
		m.visible[0] != visible || !strings.Contains(m.problem, "incomplete") {
		t.Fatalf("replay lost filter, data or omission status: %+v, %q, %q", m.visible, m.query, m.problem)
	}
}

func TestCaptureOutcomePersistsInHistory(t *testing.T) {
	failure := errors.New("synthetic capture failure")
	for _, tc := range []struct {
		name      string
		live      bool
		err       error
		saveAfter bool
		status    history.Status
	}{
		{name: "offline EOF", status: history.StatusCompleted},
		{name: "live EOF", live: true, status: history.StatusInterrupted},
		{name: "live error", live: true, err: failure, status: history.StatusError},
		{name: "live cancellation", live: true, err: context.Canceled, status: history.StatusInterrupted},
		{name: "save after offline failure", err: failure, saveAfter: true, status: history.StatusError},
		{name: "save after live EOF", live: true, saveAfter: true, status: history.StatusInterrupted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, repo := historyModel(t)
			if tc.live {
				useLiveHistorySource(m)
			}
			var rec *recording
			var cmd tea.Cmd
			if !tc.saveAfter {
				rec, cmd = startHistoryRecording(t, m)
			}
			m.Update(captured{events: []logcat.Event{{Message: "retained event"}}, done: true, err: tc.err})
			if m.captureStatus != tc.status || !m.complete {
				t.Fatalf("capture outcome: %s, complete %t", m.captureStatus, m.complete)
			}
			if tc.saveAfter {
				rec, cmd = startHistoryRecording(t, m)
			}
			finished := awaitHistoryRecording(t, m, rec, cmd)
			if finished.err != nil {
				t.Fatal(finished.err)
			}
			meta := loadSavedHistory(t, repo, finished.metadata.ID).Metadata
			if meta.Status != tc.status || meta.Saved != 1 || meta.EndedAt.IsZero() {
				t.Fatalf("persisted outcome: %+v", meta)
			}
			if tc.live && (meta.Source != "adb" || meta.Scope != "app_uid" || meta.Device != m.device.Serial ||
				meta.App != m.app.Name || meta.UID == nil || *meta.UID != *m.app.UID || meta.Target != m.activeTargetID) {
				t.Fatalf("live recording lost scope: %+v", meta)
			}
		})
	}
}

func TestDeviceSwitchFinalizesSavedCaptureAndIgnoresStaleEvents(t *testing.T) {
	m, repo := historyModel(t)
	useLiveHistorySource(m)
	rec, cmd := startHistoryRecording(t, m)
	generation := m.generation
	original := logcat.Event{Message: "old app event"}
	m.Update(captured{generation: generation, events: []logcat.Event{original}})
	m.selectDevice(adb.Device{Serial: "another-device", State: "device"}, false)
	if m.recording != nil || m.store.Len() != 0 || m.generation == generation {
		t.Fatal("switch did not reset the capture")
	}
	m.Update(captured{generation: generation, events: []logcat.Event{{Message: "stale"}}, done: true})
	if m.store.Len() != 0 || m.complete {
		t.Fatal("stale message affected the switched capture")
	}
	finished := awaitHistoryRecording(t, m, rec, cmd)
	if finished.err != nil {
		t.Fatal(finished.err)
	}
	saved := loadSavedHistory(t, repo, finished.metadata.ID)
	if saved.Metadata.Status != history.StatusInterrupted || saved.Metadata.Device != "emulator-5554" ||
		saved.Metadata.App != "com.example.original" || len(saved.Records) != 1 || saved.Records[0].Event != original {
		t.Fatalf("switched capture did not keep original scope and records: %+v", saved)
	}
}

func TestRecordingQueueOverflowLeavesCaptureRunning(t *testing.T) {
	m, repo := historyModel(t)
	useLiveHistorySource(m)
	seed := logcat.Event{Message: "retained prefix"}
	m.Update(captured{events: []logcat.Event{seed}})
	rec, cmd := startHistoryRecording(t, m)
	message := strings.Repeat("x", 50*1024)
	oversizedBatch := make([]logcat.Event, recordingQueueBytes/(2*len(message))+1)
	for i := range oversizedBatch {
		oversizedBatch[i] = logcat.Event{Message: message, Raw: message}
	}
	m.Update(captured{events: oversizedBatch})
	if !rec.isStopped() || m.complete || m.store.Len() != len(oversizedBatch)+1 ||
		!strings.Contains(m.problem, "capture continues") {
		t.Fatalf("recording overflow affected live capture: %d retained, complete %t, problem %q", m.store.Len(), m.complete, m.problem)
	}
	finished := awaitHistoryRecording(t, m, rec, cmd)
	if finished.err == nil || !strings.Contains(finished.err.Error(), "queue filled") {
		t.Fatalf("missing recording overflow error: %v", finished.err)
	}
	saved := loadSavedHistory(t, repo, finished.metadata.ID)
	if saved.Metadata.Status != history.StatusError || len(saved.Records) != 1 || saved.Records[0].Event != seed {
		t.Fatalf("queue overflow did not save the prefix with an error status: %+v", saved)
	}
	after := logcat.Event{Message: "captured after save stopped"}
	m.Update(captured{events: []logcat.Event{after}})
	if m.complete || len(m.visible) != len(oversizedBatch)+2 || m.visible[len(m.visible)-1] != after {
		t.Fatal("capture did not continue after recording stopped")
	}
}

func TestReplayExportUsesOriginalSessionIdentity(t *testing.T) {
	t.Chdir(t.TempDir())
	m, repo := historyModel(t)
	useLiveHistorySource(m)
	m.Update(captured{events: []logcat.Event{{Message: "stale live event", Raw: "stale live event"}}})
	uid := uint32(12019)
	writer, err := repo.Begin(history.Metadata{
		Source: "adb", Scope: "app_uid", Device: "emulator-5560", Target: "avd:saved",
		App: "com.example.saved", UID: &uid, LostPrefix: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close(history.StatusInterrupted) })
	event := logcat.Event{Message: "saved event", Raw: "saved event"}
	if err := writer.Append(event); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(history.StatusInterrupted); err != nil {
		t.Fatal(err)
	}
	replayNewestHistory(t, m)
	export := m.perform(actionExport)
	if export == nil {
		t.Fatal("replay provided no export")
	}
	result := export().(exported)
	if result.err != nil || result.count != 1 {
		t.Fatalf("unexpected export result: %+v", result)
	}
	data, err := os.ReadFile(result.path)
	if err != nil || string(data) != "saved event\n" {
		t.Fatalf("replay exported unexpected records: %q, %v", data, err)
	}
	data, err = os.ReadFile(result.path + ".meta.json")
	if err != nil {
		t.Fatal(err)
	}
	var exported exportMetadata
	if err := json.Unmarshal(data, &exported); err != nil {
		t.Fatal(err)
	}
	meta := exported.Session
	if exported.Source != "history" || exported.File != "" || exported.Device != "" || exported.App != "" || exported.UID != nil ||
		meta == nil || meta.ID != writer.Metadata().ID || meta.Source != "adb" || meta.Scope != "app_uid" ||
		meta.Device != "emulator-5560" || meta.Target != "avd:saved" || meta.App != "com.example.saved" ||
		meta.UID == nil || *meta.UID != uid || meta.Status != history.StatusInterrupted || meta.LostPrefix != 2 {
		t.Fatalf("export did not preserve original history identity: %s", data)
	}

	target := devices.Target{
		ID: m.activeTargetID, Serial: m.device.Serial, Kind: devices.KindAndroidAVD, State: "device", TransportID: "7",
	}
	m.targets = []devices.Target{target}
	m.chooseTarget(target)
	if m.replaying || m.replayMetadata != nil || m.store.Len() != 0 || m.app.Name != "" {
		t.Fatal("returning to the previous live target kept replay data or stale app scope")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd := pressHistoryKey(m, 's'); cmd != nil || m.recording != nil {
		t.Fatal("saving started without a new live app selection")
	}
	if entries, err := repo.List(); err != nil || len(entries) != 1 {
		t.Fatalf("returning to live target changed saved sessions: %+v, %v", entries, err)
	}
}
