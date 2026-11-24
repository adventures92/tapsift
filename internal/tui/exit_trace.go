package tui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/adventures92/tapsift/internal/buildinfo"
)

type exitTrace struct {
	file    *os.File
	records int
	err     error
}

func openExitTrace() (*exitTrace, error) {
	if os.Getenv("TAPSIFT_EXIT_TRACE") != "1" {
		return nil, nil
	}
	file, err := os.CreateTemp("", "tapsift-exit-*.jsonl")
	if err != nil {
		return nil, fmt.Errorf("create exit diagnostics: %w", err)
	}
	trace := &exitTrace{file: file}
	executable, _ := os.Executable()
	var digest string
	if binary, err := os.Open(executable); err == nil {
		hash := sha256.New()
		if _, err := io.Copy(hash, binary); err == nil {
			digest = hex.EncodeToString(hash.Sum(nil))
		}
		_ = binary.Close()
	}
	trace.write(map[string]any{"event": "start", "executable": executable, "sha256": digest, "build": buildinfo.Current()})
	return trace, nil
}

func (t *exitTrace) write(record map[string]any) {
	if t == nil || t.err != nil || t.records >= 64 && record["event"] != "program_end" {
		return
	}
	t.records++
	t.err = json.NewEncoder(t.file).Encode(record)
}

func (w *tabWorkspace) traceExit(event string) {
	if w.exitTrace == nil {
		return
	}
	var tabs []map[string]any
	for index, tab := range w.tabs {
		m := tab.model
		tabs = append(tabs, map[string]any{
			"index": index, "selected_app": m.app.Name != "", "selected_target": m.activeTargetID != "",
			"offline": m.offline(), "complete": m.complete, "retained_rows": m.store.Len(),
			"stream_present": m.stream != nil, "stream_canceled": m.stream != nil && m.stream.ctx.Err() != nil,
			"active_work": m.hasActiveWork(), "requires_confirmation": m.requiresExitConfirmation(),
			"overlay": int(m.viewOverlay), "startup": m.startup.active,
		})
	}
	w.exitTrace.write(map[string]any{
		"event": event, "active_tab": w.active, "tabs": tabs,
		"confirmation_open": w.exitPrompt != nil, "quitting": w.quitting, "context_canceled": w.ctx.Err() != nil,
	})
}

func (t *exitTrace) close() {
	if t == nil {
		return
	}
	if err := t.file.Close(); err != nil && t.err == nil {
		t.err = err
	}
	fmt.Fprintln(os.Stderr, "Exit diagnostic report:", t.file.Name())
	if t.err != nil {
		fmt.Fprintln(os.Stderr, "Exit diagnostics incomplete:", t.err)
	}
}
