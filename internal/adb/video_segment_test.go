package adb

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVideoSegmentStopsOverlongSourceAndDrainsDecoder(t *testing.T) {
	for _, preview := range []bool{false, true} {
		name := "video"
		if preview {
			name = "initial still"
		}
		t.Run(name, func(t *testing.T) {
			sourcePID := filepath.Join(t.TempDir(), "source-pid")
			decoderPID := filepath.Join(t.TempDir(), "decoder-pid")
			t.Setenv("TAPSIFT_TEST_VIDEO_SOURCE_PID", sourcePID)
			t.Setenv("TAPSIFT_TEST_VIDEO_DECODER_PID", decoderPID)
			source := fakeADB(t, `printf '%s' "$$" > "$TAPSIFT_TEST_VIDEO_SOURCE_PID"
printf 'synthetic source that ignores its recording limit'
exec sleep 30
`)
			source, _ = source.WithTransportID("7")
			image := screenshotFixture(t)
			decoder := fakeADB(t, `printf '%s' "$$" > "$TAPSIFT_TEST_VIDEO_DECODER_PID"
cat >/dev/null
`+printPNG(image))
			var initial *VideoFrame
			if preview {
				initial = &VideoFrame{PNG: image}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var stills, frames int
			err := source.video(ctx, "emulator-5554", decoder.Path, "sharp", initial, time.Second, func(frame VideoFrame) error {
				if frame.Still {
					stills++
				} else {
					frames++
				}
				return nil
			})
			if err != nil || frames != 1 || (preview && stills != 1) || (!preview && stills != 0) {
				t.Fatalf("overlong source failed to drain and complete: stills=%d frames=%d error=%v", stills, frames, err)
			}
			assertVideoProcessExited(t, sourcePID)
			assertVideoProcessExited(t, decoderPID)
		})
	}
}

func TestVideoSegmentPreservesFailures(t *testing.T) {
	image := screenshotFixture(t)
	for _, test := range []struct {
		name, source, decoder, want string
		parentLimit                 time.Duration
	}{
		{"still alone", "exec sleep 30", "cat >/dev/null", "without a frame", 5 * time.Second},
		{"decoder failure on drain", "exec sleep 30", "cat >/dev/null\nexit 27", "FFmpeg could not complete", 5 * time.Second},
		{"invalid frame on drain", "exec sleep 30", "cat >/dev/null\nprintf 'not a PNG frame'", "did not start with a PNG", 5 * time.Second},
		{"source failure before slow drain", "exit 23", "cat >/dev/null\nsleep 2\n" + printPNG(image), "Android video capture", 5 * time.Second},
		{"parent deadline during drain", "exec sleep 30", printPNG(image) + "\ncat >/dev/null\nexec sleep 30", "", 1500 * time.Millisecond},
	} {
		t.Run(test.name, func(t *testing.T) {
			sourcePID := filepath.Join(t.TempDir(), "source-pid")
			decoderPID := filepath.Join(t.TempDir(), "decoder-pid")
			t.Setenv("TAPSIFT_TEST_VIDEO_SOURCE_PID", sourcePID)
			t.Setenv("TAPSIFT_TEST_VIDEO_DECODER_PID", decoderPID)
			source := fakeADB(t, `printf '%s' "$$" > "$TAPSIFT_TEST_VIDEO_SOURCE_PID"
printf 'encoded source'
`+test.source)
			source, _ = source.WithTransportID("7")
			decoder := fakeADB(t, `printf '%s' "$$" > "$TAPSIFT_TEST_VIDEO_DECODER_PID"
`+test.decoder)
			ctx, cancel := context.WithTimeout(t.Context(), test.parentLimit)
			defer cancel()
			err := source.video(ctx, "emulator-5554", decoder.Path, "sharp", &VideoFrame{PNG: image}, time.Second, func(VideoFrame) error { return nil })
			if test.want == "" {
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("parent deadline was hidden: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("segment failure was hidden: %v, want %q", err, test.want)
			}
			assertVideoProcessExited(t, sourcePID)
			assertVideoProcessExited(t, decoderPID)
		})
	}
}
