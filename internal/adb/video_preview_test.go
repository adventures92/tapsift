package adb

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVideoWithPreviewTransitionsToDecodedFrames(t *testing.T) {
	image := screenshotFixture(t)
	source := fakeADB(t, "printf 'encoded source'\n")
	source, _ = source.WithTransportID("7")
	decoder := fakeADB(t, "cat >/dev/null\n"+printPNG(image))
	var frames []VideoFrame
	err := source.VideoWithPreview(t.Context(), "emulator-5554", decoder.Path, "sharp", VideoFrame{PNG: image}, func(f VideoFrame) error { frames = append(frames, f); return nil })
	if err != nil || len(frames) != 2 || !frames[0].Still || frames[1].Still {
		t.Fatalf("initial/decoded transition: frames=%d, error=%v", len(frames), err)
	}
	if frames[0].Width != 3 || frames[0].Height != 4 {
		t.Fatal("initial dimensions were not read from the validated PNG")
	}
}

func TestVideoWithPreviewAllowsIdleDecoderAfterSourceData(t *testing.T) {
	sourcePID := filepath.Join(t.TempDir(), "source-pid")
	decoderPID := filepath.Join(t.TempDir(), "decoder-pid")
	t.Setenv("TAPSIFT_TEST_VIDEO_SOURCE_PID", sourcePID)
	t.Setenv("TAPSIFT_TEST_VIDEO_DECODER_PID", decoderPID)
	source := fakeADB(t, `printf '%s' "$$" > "$TAPSIFT_TEST_VIDEO_SOURCE_PID"
printf 'encoded source'
exec sleep 30
`)
	source, _ = source.WithTransportID("7")
	decoder := fakeADB(t, `printf '%s' "$$" > "$TAPSIFT_TEST_VIDEO_DECODER_PID"
cat >/dev/null
`)
	ctx, cancel := context.WithTimeout(t.Context(), videoStartupLimit+2*time.Second)
	defer cancel()
	count := 0
	err := source.VideoWithPreview(ctx, "emulator-5554", decoder.Path, "sharp", VideoFrame{PNG: screenshotFixture(t)}, func(f VideoFrame) error {
		count++
		if !f.Still {
			t.Error("idle decoder unexpectedly delivered video")
		}
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) || count != 1 {
		t.Fatalf("static display failed at decoder startup: frames=%d error=%v", count, err)
	}
	assertVideoProcessExited(t, sourcePID)
	assertVideoProcessExited(t, decoderPID)
}

func TestVideoWithPreviewRetainsSourceStartupDeadline(t *testing.T) {
	sourcePID := filepath.Join(t.TempDir(), "source-pid")
	t.Setenv("TAPSIFT_TEST_VIDEO_SOURCE_PID", sourcePID)
	source := fakeADB(t, `printf '%s' "$$" > "$TAPSIFT_TEST_VIDEO_SOURCE_PID"
exec sleep 30
`)
	source, _ = source.WithTransportID("7")
	decoder := fakeADB(t, "cat >/dev/null\n")
	ctx, cancel := context.WithTimeout(t.Context(), videoStartupLimit+3*time.Second)
	defer cancel()
	err := source.VideoWithPreview(ctx, "emulator-5554", decoder.Path, "sharp", VideoFrame{PNG: screenshotFixture(t)}, func(VideoFrame) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "no encoded video data") {
		t.Fatalf("empty video source bypassed startup deadline: %v", err)
	}
	assertVideoProcessExited(t, sourcePID)
}

func TestVideoWithPreviewPreservesDecoderErrors(t *testing.T) {
	sourcePID := filepath.Join(t.TempDir(), "source-pid")
	t.Setenv("TAPSIFT_TEST_VIDEO_SOURCE_PID", sourcePID)
	source := fakeADB(t, `printf '%s' "$$" > "$TAPSIFT_TEST_VIDEO_SOURCE_PID"
printf 'encoded source'
exec sleep 30
`)
	source, _ = source.WithTransportID("7")
	decoder := fakeADB(t, `while [ ! -s "$TAPSIFT_TEST_VIDEO_SOURCE_PID" ]; do sleep 0.02; done
exit 27
`)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err := source.VideoWithPreview(ctx, "emulator-5554", decoder.Path, "sharp", VideoFrame{PNG: screenshotFixture(t)}, func(VideoFrame) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "FFmpeg could not complete") {
		t.Fatalf("initial still masked decoder failure: %v", err)
	}
	assertVideoProcessExited(t, sourcePID)
}

func TestVideoWithPreviewRejectsInvalidStillAndHonorsCancellation(t *testing.T) {
	source, _ := New("/missing-adb").WithTransportID("7")
	decoder := fakeADB(t, "exit 29\n")
	called := false
	if err := source.VideoWithPreview(t.Context(), "emulator-5554", decoder.Path, "sharp", VideoFrame{PNG: []byte("invalid")}, func(VideoFrame) error { called = true; return nil }); err == nil || called {
		t.Fatal("invalid still accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := source.VideoWithPreview(ctx, "emulator-5554", decoder.Path, "sharp", VideoFrame{PNG: screenshotFixture(t)}, func(VideoFrame) error { called = true; return nil }); !errors.Is(err, context.Canceled) || called {
		t.Fatal("canceled source displayed initial still")
	}
	stop := errors.New("stop before children")
	if err := source.VideoWithPreview(t.Context(), "emulator-5554", decoder.Path, "sharp", VideoFrame{PNG: screenshotFixture(t)}, func(VideoFrame) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("initial callback cancellation: %v", err)
	}
}

func TestVideoWithPreviewDoesNotCompleteFromStillAlone(t *testing.T) {
	source := fakeADB(t, "printf 'encoded source'\n")
	source, _ = source.WithTransportID("7")
	decoder := fakeADB(t, "cat >/dev/null\n")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err := source.VideoWithPreview(ctx, "emulator-5554", decoder.Path, "sharp", VideoFrame{PNG: screenshotFixture(t)}, func(VideoFrame) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "without a frame") {
		t.Fatalf("still image masked missing decoded video at EOF: %v", err)
	}
}
