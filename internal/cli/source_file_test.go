package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/adventures92/tapsift/internal/logcat"
)

func TestSnapshotPathRejectsNonregularFilesPromptly(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe.log")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.log")
	if err := os.Symlink(fifo, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, fifo, link} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- Run(ctx, []string{"query", "--file", path}, nil, &bytes.Buffer{}, &bytes.Buffer{}, nil)
			}()
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "regular log file") {
					t.Fatalf("nonregular path returned %v", err)
				}
			case <-ctx.Done():
				// Unblock a regressed open so the test worker can return.
				if pipe, err := os.OpenFile(fifo, os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
					_ = pipe.Close()
				}
				t.Fatal("offline path blocked without a pipe writer")
			}
		})
	}
}

func TestSnapshotPathReadsRegularFileAndHonorsCanceledContext(t *testing.T) {
	file := filepath.Join(t.TempDir(), "capture.log")
	if err := os.WriteFile(file, []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}
	want, err := invoke(t, "query", "--file", "-")
	if err != nil {
		t.Fatal(err)
	}
	if output, err := invoke(t, "query", "--file", file); err != nil || !bytes.Equal(output, want) {
		t.Fatalf("file and stdin changed the snapshot: %q, %v", output, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	if err := Run(ctx, []string{"query", "--file", file}, nil, &out, &bytes.Buffer{}, nil); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Fatalf("canceled file query returned %q, %v", out.String(), err)
	}
}

func TestSnapshotStdinStillReadsFromPipe(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	if _, err := writer.WriteString(sample); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run(t.Context(), []string{"query", "--file", "-"}, reader, &out, &bytes.Buffer{}, nil); err != nil ||
		!strings.Contains(out.String(), `"records_read":3`) {
		t.Fatalf("piped stdin returned %q, %v", out.String(), err)
	}
}

func TestBlockingOSPipeCancellationKeepsCallerDescriptorOpen(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	_ = reader.Fd() // Model the blocking descriptor inherited as os.Stdin.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- readInput(ctx, reader, func(event logcat.Event) error { return nil }) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("blocking pipe returned %v", err)
		}
	case <-time.After(time.Second):
		_ = writer.Close()
		<-done
		t.Fatal("blocking OS pipe ignored cancellation")
	}
	if _, err := reader.Stat(); err != nil {
		t.Fatalf("canceling input closed the caller's descriptor: %v", err)
	}
}
