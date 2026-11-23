package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/adventures92/tapsift/internal/logcat"
)

func TestOfflineFileReadsRegularLogsAndHonorsCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.log")
	data := []byte("2026-11-18 12:00:00.001 8102 8124 I Network: fixture line\n")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var events []logcat.Event
	emit := func(e logcat.Event) error {
		events = append(events, e)
		return nil
	}
	if err := readOfflineFile(t.Context(), path, emit); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Message != "fixture line" {
		t.Fatalf("unexpected parsed log: %+v", events)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := readOfflineFile(ctx, path, emit); !errors.Is(err, context.Canceled) || len(events) != 1 {
		t.Fatalf("canceled read emitted records or returned %v", err)
	}
}

func TestOfflineFileRejectsFIFOWithoutWaitingForWriter(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "capture.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, fifo} {
		result := make(chan error, 1)
		go func() {
			result <- readOfflineFile(t.Context(), path, func(logcat.Event) error { return nil })
		}()
		select {
		case err := <-result:
			if !errors.Is(err, errOfflineFileType) {
				t.Fatalf("expected file type error for %s, got %v", filepath.Base(path), err)
			}
		case <-time.After(time.Second):
			t.Fatalf("offline capture blocked opening %s", filepath.Base(path))
		}
	}
}
