package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestNativeSavePickerKeepsScriptAndSuggestedPathArgumentsSeparate(t *testing.T) {
	dir := t.TempDir()
	name := `-image with 'quotes' and $(unexecuted).png`
	selected := filepath.Join(dir, "選択 photo.png")
	t.Setenv("TAPSIFT_TEST_PICKER_DIR", dir)
	t.Setenv("TAPSIFT_TEST_PICKER_NAME", name)
	t.Setenv("TAPSIFT_TEST_PICKER_SELECTION", selected)
	picker := fakeSavePicker(t, `
test "$#" -eq 6
test "$1" = -e
case "$2" in
  *'on run argv'*'choose file name'*'on error number -128'*) ;;
  *) exit 71 ;;
esac
case "$2" in *unexecuted*) exit 72 ;; esac
test "$3" = --
test "$4" = 'Save whole Android display, including visible notifications'
test "$5" = "$TAPSIFT_TEST_PICKER_NAME"
test "$6" = "$TAPSIFT_TEST_PICKER_DIR"
printf 'path:%s\n' "$TAPSIFT_TEST_PICKER_SELECTION"
`)
	path, cancelled, err := chooseSavePath(t.Context(), filepath.Join(dir, name), saveImage, picker)
	if err != nil || cancelled || path != selected {
		t.Fatalf("native picker = %q, cancelled=%t, err=%v", path, cancelled, err)
	}
	if _, err := os.Stat(selected); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("chooser wrote a file: %v", err)
	}
}

func TestNativeSavePickerRecognizesCancellation(t *testing.T) {
	picker := fakeSavePicker(t, `
test "$4" = 'Export filtered logs and companion .meta.json'
printf 'cancelled\n'
`)
	path, cancelled, err := chooseSavePath(t.Context(), filepath.Join(t.TempDir(), "capture.log"), saveLogs, picker)
	if err != nil || !cancelled || path != "" {
		t.Fatalf("cancel = %q, cancelled=%t, err=%v", path, cancelled, err)
	}
}

func TestNativeSavePickerRejectsMalformedOutputAndHidesDiagnostics(t *testing.T) {
	suggested := filepath.Join(t.TempDir(), "capture.png")
	for _, test := range []struct{ name, script, reason string }{
		{"empty", `exit 0`, "invalid destination"},
		{"empty path", `printf 'path:\n'`, "invalid destination"},
		{"relative", `printf 'path:relative.png\n'`, "invalid destination"},
		{"control", `printf 'path:/private/fixture\033.png\n'`, "invalid destination"},
		{"multiline", `printf 'path:/private/fixture.png\nprivate diagnostics\n'`, "invalid destination"},
		{"oversized", `head -c 8192 /dev/zero; exec sleep 20`, "oversized destination"},
		{"error", `printf 'private diagnostics\n' >&2; exit 27`, "could not complete"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			path, cancelled, err := chooseSavePath(ctx, suggested, saveImage, fakeSavePicker(t, test.script))
			if path != "" || cancelled || err == nil || !strings.Contains(err.Error(), test.reason) || strings.Contains(err.Error(), "private diagnostics") {
				t.Fatalf("invalid picker output leaked or succeeded: path=%q, cancelled=%t, err=%v", path, cancelled, err)
			}
		})
	}
}

func TestNativeSavePickerReturnsDeadlineAndMissingToolErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.png")
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	result, cancelled, err := chooseSavePath(ctx, path, saveImage, fakeSavePicker(t, `exec sleep 20`))
	if result != "" || cancelled || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline = %q, cancelled=%t, err=%v", result, cancelled, err)
	}
	if _, _, err := chooseSavePath(t.Context(), path, saveImage, filepath.Join(t.TempDir(), "missing-picker")); err == nil || !strings.Contains(err.Error(), "executable is unavailable") {
		t.Fatalf("missing tool did not report availability: %v", err)
	}
}

func fakeSavePicker(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("save picker fixture uses a POSIX shell")
	}
	path := filepath.Join(t.TempDir(), "fake save picker")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}
