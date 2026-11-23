package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/logcat"
)

func sendText(m *model, text string) {
	for _, r := range text {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func TestSearchUpdateAndCancel(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	m.Update(captured{events: []logcat.Event{{Tag: "Auth", Message: "connected"}, {Tag: "Cache", Message: "ready"}}})
	sendText(m, "/auth")
	if got := len(m.visible); got != 1 {
		t.Fatalf("search preview shows %d rows, want 1", got)
	}
	m.Update(captured{events: []logcat.Event{{Tag: "Cache", Message: "miss"}, {Tag: "Auth", Message: "retried"}}})
	if got := len(m.visible); got != 2 {
		t.Fatalf("search preview during capture shows %d rows, want 2", got)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.query != "" || len(m.visible) != 4 {
		t.Fatalf("cancel did not restore original query: query %q, rows %d", m.query, len(m.visible))
	}
	sendText(m, "/cache")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.query != "cache" || len(m.visible) != 2 {
		t.Fatalf("apply did not commit query: query %q, rows %d", m.query, len(m.visible))
	}
}

func TestPauseKeepsCaptureRunning(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	m.generation = 2
	m.Update(captured{generation: 2, events: []logcat.Event{{Tag: "one", Priority: logcat.Info}}})
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	m.Update(captured{generation: 2, events: []logcat.Event{{Tag: "two", Priority: logcat.Error}}})
	if !m.paused || len(m.visible) != 1 || m.store.Len() != 2 {
		t.Fatalf("pause must freeze the view only: paused %t, visible %d, retained %d", m.paused, len(m.visible), m.store.Len())
	}
	m.Update(captured{generation: 1, events: []logcat.Event{{Tag: "stale"}}, done: true})
	if m.store.Len() != 2 || m.complete {
		t.Fatal("an older capture changed the current session")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	if m.paused || len(m.visible) != 2 || m.cursor != 1 {
		t.Fatalf("resume did not catch up: paused %t, rows %d, cursor %d", m.paused, len(m.visible), m.cursor)
	}
	sendText(m, "lllll")
	if m.minPriority != logcat.Error || len(m.visible) != 1 || m.visible[0].Tag != "two" {
		t.Fatalf("unexpected severity filter %q, visible %+v", m.minPriority, m.visible)
	}
}

func TestRefusesAppWithoutUID(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	if cmd := m.selectApp(adb.Package{Name: "com.example"}); cmd != nil || m.stream != nil || m.app.Name != "" {
		t.Fatal("app selection created an unscoped capture")
	}
	if !strings.Contains(m.problem, "UID unavailable") {
		t.Fatalf("missing selection error: %q", m.problem)
	}
}

func TestExactTagAndInvalidRegex(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	m.Update(captured{events: []logcat.Event{{Tag: "DB", Message: "retry 2"}, {Tag: "DB", Message: "connected"}, {Tag: "DBWorker", Message: "retry 3"}}})
	sendText(m, "tDB")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.tag != "DB" || len(m.visible) != 2 {
		t.Fatalf("exact tag %q yielded %d rows, want 2", m.tag, len(m.visible))
	}
	sendText(m, "r[")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.filterProblem == "" || m.viewOverlay != overlayRegex || m.regex != "" || len(m.visible) != 2 {
		t.Fatalf("invalid draft changed the installed filter: %q / %q", m.filterProblem, m.regex)
	}
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	sendText(m, `retry \d+`)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.viewOverlay != overlayNone || m.filterProblem != "" || len(m.visible) != 1 || m.visible[0].Message != "retry 2" {
		t.Fatalf("valid regex did not combine with tag: %+v", m.visible)
	}
}

func TestViewFitsTerminal(t *testing.T) {
	m := newModel(context.Background(), Options{Demo: true})
	m.Update(captured{events: []logcat.Event{{Timestamp: "2026-11-18 11:42:00.123", Priority: logcat.Error,
		Tag: "AndroidRuntime", Message: strings.Repeat("崩溃 🪲\n\t", 200) + "\x1b]52;c;unsafe\a"}}})
	m.detail = m.visible[0]
	for _, size := range []tea.WindowSizeMsg{{Width: 1, Height: 1}, {Width: 36, Height: 7}, {Width: 80, Height: 22}, {Width: 126, Height: 34}} {
		m.Update(size)
		for _, mode := range []overlay{overlayNone, overlaySearch, overlayTag, overlayRegex, overlayPalette, overlayDetail, overlayHelp, overlayDevices, overlayApps, overlayHistory, overlaySave, overlaySettings, overlayFilters, overlayAppActions, overlayAppPermissions, overlayAppReset} {
			m.open(mode)
			view := m.View().Content
			lines := strings.Split(view, "\n")
			if len(lines) > size.Height || strings.Contains(view, "\x1b]52") {
				t.Fatalf("view mode %d at %dx%d exceeded height or rendered a control sequence", mode, size.Width, size.Height)
			}
			for _, line := range lines {
				if width := lipgloss.Width(line); width > size.Width {
					t.Fatalf("view mode %d at %dx%d draws a %d-cell line: %q", mode, size.Width, size.Height, width, line)
				}
			}
		}
	}
}

func TestExportUsesFilteredSnapshotAndPrivateMode(t *testing.T) {
	t.Chdir(t.TempDir())
	m := newModel(context.Background(), Options{Demo: true})
	m.Update(captured{events: []logcat.Event{{Tag: "Auth", Raw: "auth record\x1b[31m"}, {Tag: "Cache", Raw: "cache record"}}})
	m.query = "auth"
	m.recompute()
	result := confirmLogSave(t, m)
	if result.err != nil || result.count != 1 {
		t.Fatalf("export result %+v", result)
	}
	contents, err := os.ReadFile(result.path)
	if err != nil || strings.Contains(string(contents), "\x1b") || strings.Contains(string(contents), "cache") {
		t.Fatalf("unexpected export contents %q, error %v", contents, err)
	}
	for _, path := range []string{result.path, result.path + ".meta.json"} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("export mode %o gives group or other access", info.Mode().Perm())
		}
	}
}

func TestPausedExportIdentityAndBufferRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	m := newModel(context.Background(), Options{Demo: true})
	m.options = Options{}
	uid := uint32(10101)
	m.device = adb.Device{Serial: "emulator-5554"}
	m.app = adb.Package{Name: "com.example.sample", UID: &uid}
	m.store = logcat.NewStore(2)
	m.Update(captured{events: []logcat.Event{
		{Tag: "Old", Raw: "old"},
		{Tag: "Database", Buffer: "main", Raw: "11-18 12:00:01.000 101 102 E Database: failed", Truncated: true},
		{Tag: "Database", Buffer: "system", Raw: "11-18 12:00:02.000 101 102 I Database: retry"},
	}})
	m.perform(actionPause)
	m.Update(captured{events: []logcat.Event{{Tag: "New", Raw: "new"}}})
	result := confirmLogSave(t, m)
	if result.err != nil || result.count != 2 {
		t.Fatalf("export result %+v", result)
	}
	data, err := os.ReadFile(result.path + ".meta.json")
	if err != nil {
		t.Fatal(err)
	}
	var metadata exportMetadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata.Source != "adb" || metadata.Device != m.device.Serial || metadata.App != m.app.Name || metadata.UID == nil || *metadata.UID != uid {
		t.Fatalf("missing export scope: %+v", metadata)
	}
	if !metadata.PausedSnapshot || !metadata.SanitizedText || metadata.Evicted != 1 || metadata.Visible != 2 || metadata.Retained != 2 || metadata.TruncatedRecords != 1 {
		t.Fatalf("metadata did not describe the frozen snapshot: %+v", metadata)
	}
	file, err := os.Open(result.path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var buffers []string
	if err := logcat.Read(file, func(event logcat.Event) error {
		buffers = append(buffers, event.Buffer)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(buffers, ","); got != "main,system" {
		t.Fatalf("export round trip returned buffers %q", got)
	}
}

func TestExportCleansOnlyItsOwnFileOnSidecarConflict(t *testing.T) {
	t.Chdir(t.TempDir())
	const path = "recording.log"
	if err := os.WriteFile(path+".meta.json", []byte("existing metadata"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeExport(path, []logcat.Event{{Raw: "row"}}, exportMetadata{}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected exclusive sidecar failure, got %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial log export was left behind: %v", err)
	}
	if data, err := os.ReadFile(path + ".meta.json"); err != nil || string(data) != "existing metadata" {
		t.Fatalf("existing metadata was changed: %q, %v", data, err)
	}
}
