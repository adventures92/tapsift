package adb

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestVideoBindsTransportAndPipesOnlyFrames(t *testing.T) {
	image := screenshotFixture(t)
	source := fakeADB(t, `
test "$*" = '-t 7 exec-out screenrecord --output-format=h264 --bit-rate 8000000 --time-limit 180 -'
printf 'synthetic H264 fixture'
`)
	source, _ = source.WithTransportID("7")
	decoder := fakeADB(t, `
case "$*" in
  *' -f h264 -i pipe:0 -an '*'-vf fps=12,scale=w='*'force_original_aspect_ratio=decrease:flags=bicubic '*'-f image2pipe -flush_packets 1 pipe:1') ;;
  *) exit 9 ;;
esac
test "$(cat)" = 'synthetic H264 fixture'
`+printPNG(image[:9])+"\n"+printPNG(image[9:])+"\n"+printPNG(image))
	var frames []VideoFrame
	err := source.Video(t.Context(), "emulator-5554", decoder.Path, func(frame VideoFrame) error {
		frames = append(frames, frame)
		return nil
	})
	if err != nil || len(frames) != 2 {
		t.Fatalf("video pipeline delivered %d frames, %v", len(frames), err)
	}
	for _, frame := range frames {
		if frame.Width != 3 || frame.Height != 4 || !bytes.Equal(frame.PNG, image) {
			t.Fatalf("invalid PNG dimensions or content: %dx%d", frame.Width, frame.Height)
		}
	}
	frames[0].PNG[0] = 0
	if !bytes.Equal(frames[1].PNG, image) {
		t.Fatal("successive frames shared storage")
	}
}

func TestVideoRejectsUnboundSourceAndMissingDecoder(t *testing.T) {
	source := New("/missing-adb")
	emit := func(VideoFrame) error { return nil }
	if err := source.Video(t.Context(), "emulator-5554", "/missing-ffmpeg", emit); err == nil || !strings.Contains(err.Error(), "verified adb transport") {
		t.Fatalf("capture accepted unverified source: %v", err)
	}
	source, _ = source.WithTransportID("7")
	if err := source.Video(t.Context(), "emulator-5554", "/missing-ffmpeg", emit); err == nil || !strings.Contains(err.Error(), "FFmpeg executable is unavailable") {
		t.Fatalf("missing FFmpeg diagnostic: %v", err)
	}
}

func TestVideoCallbackErrorAndCancellationReapBothProcesses(t *testing.T) {
	for _, abort := range []bool{false, true} {
		t.Run(map[bool]string{false: "context", true: "callback"}[abort], func(t *testing.T) {
			temp := t.TempDir()
			sourcePID := filepath.Join(temp, "source-pid")
			decoderPID := filepath.Join(temp, "decoder-pid")
			t.Setenv("TAPSIFT_TEST_VIDEO_SOURCE_PID", sourcePID)
			t.Setenv("TAPSIFT_TEST_VIDEO_DECODER_PID", decoderPID)
			source := fakeADB(t, `
printf '%s' "$$" > "$TAPSIFT_TEST_VIDEO_SOURCE_PID"
exec sleep 30
`)
			source, _ = source.WithTransportID("7")
			decoder := fakeADB(t, `
printf '%s' "$$" > "$TAPSIFT_TEST_VIDEO_DECODER_PID"
while [ ! -s "$TAPSIFT_TEST_VIDEO_SOURCE_PID" ]; do sleep 0.02; done
`+printPNG(screenshotFixture(t))+"\nexec sleep 30")
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			stop := errors.New("stop after first decoded frame")
			want := error(context.Canceled)
			if abort {
				want = stop
			}
			if err := source.Video(ctx, "emulator-5554", decoder.Path, func(VideoFrame) error {
				if abort {
					return stop
				}
				cancel()
				return nil
			}); !errors.Is(err, want) {
				t.Fatalf("video returned %v, want %v", err, want)
			}
			assertVideoProcessExited(t, sourcePID)
			assertVideoProcessExited(t, decoderPID)
		})
	}
}

func TestVideoDecoderFailureStopsSourceAndHidesDiagnostics(t *testing.T) {
	sourcePID := filepath.Join(t.TempDir(), "source-pid")
	t.Setenv("TAPSIFT_TEST_VIDEO_SOURCE_PID", sourcePID)
	source := fakeADB(t, `
printf '%s' "$$" > "$TAPSIFT_TEST_VIDEO_SOURCE_PID"
exec sleep 30
`)
	source, _ = source.WithTransportID("7")
	decoder := fakeADB(t, `
while [ ! -s "$TAPSIFT_TEST_VIDEO_SOURCE_PID" ]; do sleep 0.02; done
printf 'private decoder diagnostics\n' >&2
exit 27
`)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	err := source.Video(ctx, "emulator-5554", decoder.Path, func(VideoFrame) error {
		t.Fatal("failed decoder emitted a frame")
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "FFmpeg could not complete") || strings.Contains(err.Error(), "private decoder diagnostics") {
		t.Fatalf("unexpected decoder failure: %v", err)
	}
	assertVideoProcessExited(t, sourcePID)
}

func TestVideoReaderHandlesSplitFramesAndRejectsMalformedChunks(t *testing.T) {
	image := screenshotFixture(t)
	reader := &smallReads{bytes.NewReader(append(bytes.Clone(image), image...))}
	for range 2 {
		frame, err := readVideoFrame(reader)
		if err != nil || !bytes.Equal(frame.PNG, image) {
			t.Fatalf("fragmented images were not framed: %v", err)
		}
	}
	if _, err := readVideoFrame(reader); !errors.Is(err, io.EOF) {
		t.Fatalf("complete stream did not reach EOF: %v", err)
	}
	checksum := bytes.Clone(image)
	checksum[len(checksum)-1] ^= 1
	large := append([]byte(pngSignature), make([]byte, 8)...)
	binary.BigEndian.PutUint32(large[len(pngSignature):], maxVideoFrameBytes+1)
	largeBounds := bytes.Clone(image)
	binary.BigEndian.PutUint32(largeBounds[16:20], maxVideoWidth+1)
	binary.BigEndian.PutUint32(largeBounds[29:33], crc32.ChecksumIEEE(largeBounds[12:29]))
	for _, test := range []struct {
		name, reason string
		data         []byte
	}{
		{"bad signature", "did not start", []byte("not a PNG")},
		{"truncated", "truncated PNG", image[:len(image)-3]},
		{"checksum", "checksum", checksum},
		{"byte limit", "byte limit", large},
		{"dimension limit", "dimension limit", largeBounds},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := readVideoFrame(bytes.NewReader(test.data)); err == nil || !strings.Contains(err.Error(), test.reason) {
				t.Fatalf("malformed frame result: %v", err)
			}
		})
	}
}

type smallReads struct{ io.Reader }

func (r *smallReads) Read(p []byte) (int, error) {
	return r.Reader.Read(p[:min(3, len(p))])
}

func assertVideoProcessExited(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	process, err := os.FindProcess(pid)
	if err == nil {
		err = process.Signal(syscall.Signal(0))
	}
	if !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("video subprocess %d not reaped: %v", pid, err)
	}
}
