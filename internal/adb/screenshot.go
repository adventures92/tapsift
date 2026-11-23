package adb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"strings"
	"time"
)

const (
	maxScreenshotBytes     = 24 * 1024 * 1024
	maxScreenshotDimension = 4096
	maxScreenshotPixels    = 8 * 1024 * 1024
	screenshotTimeout      = 5 * time.Second
	pngSignature           = "\x89PNG\r\n\x1a\n"
	aospDisplayWarning     = "[Warning] Multiple displays were found, but no display id was specified! " +
		"Defaulting to the first display found, however this default is not guaranteed " +
		"to be consistent across captures. A display id should be specified.\n" +
		"A display ID can be specified with the [-d display-id] option.\n" +
		"See \"dumpsys SurfaceFlinger --display-id\" for valid display IDs.\n"
)

var aospDisplayWarningCRLF = strings.ReplaceAll(aospDisplayWarning, "\n", "\r\n")

// Screenshot retrieves a PNG directly from an ADB transport without writing a file.
// A transport ID is required because a reconnect can reuse the device serial.
func (c Client) Screenshot(ctx context.Context, serial string) (image.Image, error) {
	frame, _, err := c.ScreenshotWithInfo(ctx, serial)
	return frame, err
}

// ScreenshotWithInfo also reports when Android selected a default from multiple displays.
func (c Client) ScreenshotWithInfo(ctx context.Context, serial string) (image.Image, string, error) {
	if err := validateSerial(serial); err != nil {
		return nil, "", err
	}
	if c.transportID == "" {
		return nil, "", errors.New("screen preview requires a verified adb transport; refresh targets")
	}
	ctx, cancel := context.WithTimeout(ctx, screenshotTimeout)
	defer cancel()
	cmd := c.command(ctx, "-s", serial, "exec-out", "screencap", "-p")
	var stderr diagnostics
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, "", commandError("capture screen", err, "", false)
	}
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", commandError("capture screen", err, "", false)
	}
	stop := context.AfterFunc(ctx, func() { _ = stdout.Close() })
	defer stop()
	data, readErr := io.ReadAll(io.LimitReader(stdout, maxScreenshotBytes+1))
	tooLarge := len(data) > maxScreenshotBytes
	if readErr != nil || tooLarge {
		_ = stdout.Close()
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	if tooLarge {
		return nil, "", errors.New("screenshot exceeds the 24 MiB encoded size limit")
	}
	if readErr != nil {
		return nil, "", fmt.Errorf("read screen output: %w", readErr)
	}
	if waitErr != nil {
		return nil, "", commandError("capture screen", waitErr, stderr.String(), false)
	}
	return decodeScreenshot(ctx, data)
}

func decodeScreenshot(ctx context.Context, data []byte) (image.Image, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	// exec-out merges the remote streams. AOSP emits this warning before
	// writing the PNG. Accept only this full preamble at the start of output.
	info := ""
	for _, preamble := range []string{aospDisplayWarning, aospDisplayWarningCRLF} {
		if frame, ok := bytes.CutPrefix(data, []byte(preamble)); ok {
			data = frame
			info = "Device default display; multiple displays detected"
			break
		}
	}
	switch {
	case len(data) == 0, bytes.HasPrefix(data, []byte("Failed to get ID for any displays.")),
		bytes.HasPrefix(data, []byte("Failed to take screenshot")), bytes.HasPrefix(data, []byte("Capturing failed.")):
		return nil, "", errors.New("Android returned no screenshot; wake the device and refresh the preview")
	case !bytes.HasPrefix(data, []byte(pngSignature)):
		return nil, "", fmt.Errorf("unexpected Android screenshot output (%d bytes, no PNG header); refresh the selected device and retry", len(data))
	}
	reader := screenshotReader{ctx: ctx, data: bytes.NewReader(data)}
	config, err := png.DecodeConfig(reader)
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	if err != nil {
		return nil, "", fmt.Errorf("invalid screenshot PNG header (%d bytes); refresh the preview", len(data))
	}
	if config.Width < 1 || config.Height < 1 || config.Width > maxScreenshotDimension ||
		config.Height > maxScreenshotDimension || config.Width*config.Height > maxScreenshotPixels {
		return nil, "", errors.New("screenshot exceeds the decoded dimension or pixel limit")
	}
	reader.data.Reset(data)
	frame, err := png.Decode(reader)
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	if err != nil {
		return nil, "", fmt.Errorf("incomplete or malformed screenshot PNG (%d bytes); refresh the preview", len(data))
	}
	if trailing := reader.data.Len(); trailing != 0 {
		return nil, "", fmt.Errorf("screenshot PNG has %d trailing bytes; refresh the preview", trailing)
	}
	return frame, info, nil
}

type screenshotReader struct {
	ctx  context.Context
	data *bytes.Reader
}

func (r screenshotReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.data.Read(p)
}
