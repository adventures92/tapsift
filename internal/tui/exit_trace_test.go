package tui

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/adventures92/tapsift/internal/adb"
	"github.com/adventures92/tapsift/internal/logcat"
)

func TestExitTraceIsOptIn(t *testing.T) {
	t.Setenv("TAPSIFT_EXIT_TRACE", "")
	trace, err := openExitTrace()
	if err != nil || trace != nil {
		t.Fatal("exit diagnostics enabled without opt-in")
	}
	trace.write(nil)
	trace.close()
}

func TestExitTraceRecordsDecisionWithoutDeviceOrLogContents(t *testing.T) {
	t.Setenv("TAPSIFT_EXIT_TRACE", "1")
	t.Setenv("TMPDIR", t.TempDir())
	trace, err := openExitTrace()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(trace.close)
	w := fixtureTabs(t)
	w.exitTrace = trace
	m := w.current().model
	m.options.Demo = false
	m.device = adb.Device{Serial: "private-device-id"}
	m.activeTargetID = "private-target-id"
	m.app = adb.Package{Name: "private.app.name"}
	m.store.Add(logcat.Event{Message: "private log body"})
	w.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	data, err := os.ReadFile(trace.file.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{m.device.Serial, m.activeTargetID, m.app.Name, "private log body"} {
		if strings.Contains(string(data), secret) {
			t.Fatal("exit diagnostics contain device or log contents")
		}
	}
	for _, event := range []string{"start", "key_q", "request_exit", "confirmation_opened"} {
		if !strings.Contains(string(data), `"event":"`+event+`"`) {
			t.Fatalf("missing trace event %s", event)
		}
	}
	info, err := os.Stat(trace.file.Name())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("exit report is not private")
	}
}

func TestExitTraceBoundsRecordsAndPreservesProgramEnd(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "trace")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	trace := &exitTrace{file: file}
	for range 100 {
		trace.write(map[string]any{"event": "key_q"})
	}
	trace.write(map[string]any{"event": "program_end", "context_canceled": true})
	data, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 65 {
		t.Fatalf("expected bounded report plus final result, got %d records", len(lines))
	}
	var last map[string]any
	if err := json.Unmarshal([]byte(lines[64]), &last); err != nil || last["event"] != "program_end" || last["context_canceled"] != true {
		t.Fatal("bounded report lost final program result")
	}
}
