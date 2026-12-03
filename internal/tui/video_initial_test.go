package tui

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/adventures92/tapsift/internal/adb"
)

func TestInitialVideoPreviewUsesPinnedBoundedScreenshot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake Android capture uses the POSIX shell")
	}
	for _, tc := range []struct {
		name, quality                      string
		width, height, maxWidth, maxHeight int
	}{
		{"portrait-sharp", "sharp", 1080, 1920, 720, 1280},
		{"landscape-sharp", "sharp", 1920, 1080, 1280, 720},
		{"portrait-economy", "economy", 1080, 1920, 480, 854},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "fixture.png")
			img := image.NewNRGBA(image.Rect(0, 0, tc.width, tc.height))
			var encoded bytes.Buffer
			if err := png.Encode(&encoded, img); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, encoded.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TAPSIFT_TEST_INITIAL_VIDEO_PNG", path)
			tool := filepath.Join(dir, "adb")
			if err := os.WriteFile(tool, []byte("#!/bin/sh\nset -eu\ntest \"$*\" = '-t 7 exec-out screencap -p'\ncat \"$TAPSIFT_TEST_INITIAL_VIDEO_PNG\"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			client, err := adb.New(tool).WithTransportID("7")
			if err != nil {
				t.Fatal(err)
			}
			frame, err := initialVideoPreview(t.Context(), client, "synthetic-device", tc.quality)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(frame.PNG))
			if err != nil || !frame.Still || cfg.Width != frame.Width || cfg.Height != frame.Height || cfg.Width > tc.maxWidth || cfg.Height > tc.maxHeight || len(frame.PNG) > 4*1024*1024 {
				t.Fatalf("invalid initial preview: %dx%d %v", frame.Width, frame.Height, err)
			}
		})
	}
}
