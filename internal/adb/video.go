package adb

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image/png"
	"io"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"
)

const (
	videoLimit         = 180 * time.Second
	videoStartupLimit  = 10 * time.Second
	maxVideoFrameBytes = 4 * 1024 * 1024
	maxVideoWidth      = 1280
	maxVideoHeight     = 1280
	maxVideoShortSide  = 720
	maxVideoPixels     = 720 * 1280
)

// VideoFrame owns a PNG, ready to pass to a terminal image renderer.
type VideoFrame struct {
	PNG           []byte
	Width, Height int
	Still         bool
}

// Video streams a pinned Android display for up to three minutes. FFmpeg
// produces at most twelve PNG frames per second. Emit should return promptly;
// callers with slower rendering can retain only their most recent frame.
func (c Client) Video(ctx context.Context, serial, ffmpegPath string, emit func(VideoFrame) error) error {
	return c.VideoWithQuality(ctx, serial, ffmpegPath, "sharp", emit)
}

// VideoWithQuality chooses bounded PNG detail without enlarging the source.
func (c Client) VideoWithQuality(ctx context.Context, serial, ffmpegPath, quality string, emit func(VideoFrame) error) error {
	return c.video(ctx, serial, ffmpegPath, quality, nil, videoLimit, emit)
}

// VideoWithPreview displays a bounded still while a static H.264 source waits
// for another frame. The startup deadline still requires encoded source data.
func (c Client) VideoWithPreview(ctx context.Context, serial, ffmpegPath, quality string, initial VideoFrame, emit func(VideoFrame) error) error {
	return c.video(ctx, serial, ffmpegPath, quality, &initial, videoLimit, emit)
}

func (c Client) video(ctx context.Context, serial, ffmpegPath, quality string, initial *VideoFrame, segmentLimit time.Duration, emit func(VideoFrame) error) error {
	bitrate := "8000000"
	filter := "fps=12,scale=w='min(iw,if(gte(iw,ih),1280,720))':h='min(ih,if(gte(iw,ih),720,1280))':force_original_aspect_ratio=decrease:flags=bicubic"
	if quality == "economy" {
		bitrate = "4000000"
		filter = "fps=12,scale=w='min(480,iw)':h='min(854,ih)':force_original_aspect_ratio=decrease:flags=bicubic"
	} else if quality != "" && quality != "sharp" {
		return errors.New("mirror quality must be sharp or economy")
	}
	if err := validateSerial(serial); err != nil {
		return err
	}
	if c.transportID == "" {
		return errors.New("video preview requires a verified adb transport; refresh targets")
	}
	if emit == nil {
		return errors.New("video frame callback is required")
	}
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}
	ffmpeg, err := exec.LookPath(ffmpegPath)
	if err != nil {
		return errors.New("FFmpeg executable is unavailable; install FFmpeg or provide its executable path")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if initial != nil {
		frame, err := readVideoFrame(bytes.NewReader(initial.PNG))
		if err != nil || len(frame.PNG) != len(initial.PNG) {
			return errors.New("initial video preview must be one bounded PNG frame")
		}
		frame.Still = true
		if err := emit(frame); err != nil {
			return err
		}
	}
	boundedCtx, stopDeadline := context.WithTimeout(ctx, segmentLimit+5*time.Second)
	defer stopDeadline()
	streamCtx, cancel := context.WithCancelCause(boundedCtx)
	defer cancel(nil)
	segmentComplete := errors.New("Android video segment reached its duration limit")
	sourceCtx, stopSource := context.WithTimeoutCause(streamCtx, segmentLimit, segmentComplete)
	defer stopSource()
	startupFailure := "no video frame received from Android and FFmpeg within 10 seconds"
	if initial != nil {
		startupFailure = "no encoded video data received from Android within 10 seconds"
	}
	startup := time.AfterFunc(videoStartupLimit, func() { cancel(errors.New(startupFailure)) })
	defer startup.Stop()

	fromDevice, toDecoder, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("create video input pipe: %w", err)
	}
	defer fromDevice.Close()
	defer toDecoder.Close()
	source := c.command(sourceCtx, "-s", serial, "exec-out", "screenrecord", "--output-format=h264",
		"--bit-rate", bitrate, "--time-limit", "180", "-")
	var sourceDiagnostics diagnostics
	source.Stdout, source.Stderr = toDecoder, &sourceDiagnostics
	if initial != nil {
		source.Stdout = &videoProgressWriter{Writer: toDecoder, started: func() { startup.Stop() }}
	}
	decoder := exec.CommandContext(streamCtx, ffmpeg,
		"-hide_banner", "-loglevel", "error", "-nostats", "-nostdin",
		"-threads", "1", "-max_pixels", "8388608", "-probesize", "32768", "-analyzeduration", "1",
		"-f", "h264", "-i", "pipe:0", "-an",
		"-vf", filter,
		"-c:v", "png", "-pix_fmt", "rgb24", "-compression_level", "1", "-threads", "1",
		"-f", "image2pipe", "-flush_packets", "1", "pipe:1")
	decoder.Stdin, decoder.Stderr = fromDevice, io.Discard
	decoder.WaitDelay = time.Second
	output, err := decoder.StdoutPipe()
	if err != nil {
		return fmt.Errorf("create FFmpeg output pipe: %w", err)
	}
	defer output.Close()
	if err := decoder.Start(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("could not start the FFmpeg executable for video preview")
	}
	_ = fromDevice.Close()
	if err := source.Start(); err != nil {
		cancel(err)
		_ = decoder.Wait()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return commandError("start Android video capture", err, "", false)
	}
	if initial == nil {
		_ = toDecoder.Close()
	}
	var sourceErr error
	sourceDone := make(chan error, 1)
	go func() {
		err := source.Wait()
		stopSource()
		_ = toDecoder.Close()
		sourceDone <- err
	}()
	closeOutput := context.AfterFunc(streamCtx, func() { _ = output.Close() })
	defer closeOutput()

	reader := bufio.NewReaderSize(output, 32*1024)
	seenFrame := false
	for {
		frame, err := readVideoFrame(reader)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			cancel(err)
			break
		}
		startup.Stop()
		if streamCtx.Err() != nil {
			break
		}
		seenFrame = true
		if err := emit(frame); err != nil {
			cancel(err)
			break
		}
	}

	if err := decoder.Wait(); err != nil {
		cancel(fmt.Errorf("FFmpeg could not complete the Android H.264 stream: %w", err))
	}
	reapTimer := time.NewTimer(time.Second)
	defer reapTimer.Stop()
	select {
	case sourceErr = <-sourceDone:
	case <-reapTimer.C:
		cancel(errors.New("FFmpeg closed the video pipe before Android capture finished"))
		sourceErr = <-sourceDone
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if sourceErr != nil {
		if reason := diagnosticReason(sourceDiagnostics.String(), false); reason != nil {
			return fmt.Errorf("Android video capture: %w", reason)
		}
	}
	if cause := context.Cause(streamCtx); cause != nil {
		return cause
	}
	if sourceErr != nil && !errors.Is(context.Cause(sourceCtx), segmentComplete) {
		return commandError("Android video capture", sourceErr, "", false)
	}
	if !seenFrame {
		return errors.New("Android video ended without a frame; check that the selected display supports H.264 recording")
	}
	return nil
}

type videoProgressWriter struct {
	io.Writer
	once    sync.Once
	started func()
}

func (w *videoProgressWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n > 0 {
		w.once.Do(w.started)
	}
	return n, err
}

// readVideoFrame respects PNG chunk boundaries even when a payload contains
// bytes equal to the PNG signature or IEND marker.
func readVideoFrame(reader io.Reader) (VideoFrame, error) {
	var signature [len(pngSignature)]byte
	if _, err := io.ReadFull(reader, signature[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return VideoFrame{}, io.EOF
		}
		return VideoFrame{}, errors.New("truncated PNG signature from FFmpeg")
	}
	if string(signature[:]) != pngSignature {
		return VideoFrame{}, errors.New("FFmpeg video output did not start with a PNG frame")
	}
	frame := append([]byte(nil), signature[:]...)
	var header [8]byte
	var hasImageData bool
	for {
		if _, err := io.ReadFull(reader, header[:]); err != nil {
			return VideoFrame{}, errors.New("truncated PNG chunk header from FFmpeg")
		}
		size, kind := binary.BigEndian.Uint32(header[:4]), string(header[4:])
		if uint64(len(frame))+uint64(size)+12 > maxVideoFrameBytes {
			return VideoFrame{}, errors.New("FFmpeg PNG frame exceeds the preview byte limit")
		}
		first := len(frame) == len(signature)
		if (first && (kind != "IHDR" || size != 13)) || (!first && kind == "IHDR") {
			return VideoFrame{}, errors.New("invalid PNG frame header from FFmpeg")
		}
		frame = append(frame, header[:]...)
		start := len(frame)
		frame = slices.Grow(frame, int(size)+4)[:start+int(size)+4]
		if _, err := io.ReadFull(reader, frame[start:]); err != nil {
			return VideoFrame{}, errors.New("truncated PNG chunk from FFmpeg")
		}
		payloadEnd := len(frame) - 4
		if crc32.ChecksumIEEE(frame[start-4:payloadEnd]) != binary.BigEndian.Uint32(frame[payloadEnd:]) {
			return VideoFrame{}, errors.New("invalid PNG chunk checksum from FFmpeg")
		}
		if first {
			width := binary.BigEndian.Uint32(frame[start : start+4])
			height := binary.BigEndian.Uint32(frame[start+4 : start+8])
			if width == 0 || height == 0 || width > maxVideoWidth || height > maxVideoHeight || min(width, height) > maxVideoShortSide || uint64(width)*uint64(height) > maxVideoPixels {
				return VideoFrame{}, errors.New("FFmpeg PNG frame exceeds the preview dimension limit")
			}
		}
		if kind == "IDAT" {
			hasImageData = hasImageData || size != 0
		}
		if kind == "IEND" {
			if size != 0 || !hasImageData {
				return VideoFrame{}, errors.New("invalid PNG end chunk from FFmpeg")
			}
			config, err := png.DecodeConfig(bytes.NewReader(frame))
			if err != nil {
				return VideoFrame{}, errors.New("invalid PNG frame configuration from FFmpeg")
			}
			return VideoFrame{PNG: frame, Width: config.Width, Height: config.Height}, nil
		}
	}
}
