package tui

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/adventures92/tapsift/internal/logcat"
)

func TestExportPairConflictsPreserveExistingFiles(t *testing.T) {
	const original = "already present"
	for _, collision := range []string{"", ".meta.json"} {
		t.Run("conflict"+collision, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "logs.log")
			existing := path + collision
			if err := os.WriteFile(existing, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := writeExport(path, []logcat.Event{{Raw: "fixture"}}, exportMetadata{}); !errors.Is(err, os.ErrExist) {
				t.Fatalf("expected no-overwrite conflict: %v", err)
			}
			got, err := os.ReadFile(existing)
			if err != nil || string(got) != original {
				t.Fatalf("preexisting file changed: %q, %v", got, err)
			}
			other := path
			if collision == "" {
				other += ".meta.json"
			}
			if _, err := os.Stat(other); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("failed save left an unpaired file: %v", err)
			}
		})
	}
}

func TestExportRollbackPreservesReplacementEntry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "capture.log")
	failed := errors.New("write failed")
	err := exportFile(path, func(io.Writer) error {
		if err := os.Rename(path, filepath.Join(dir, "moved.log")); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte("replacement"), 0o600); err != nil {
			return err
		}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Fatalf("rollback did not report write failure: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "replacement" {
		t.Fatalf("rollback removed a different file: %q, %v", data, err)
	}
}
