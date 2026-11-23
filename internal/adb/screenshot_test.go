package adb

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"
)

const testDisplayWarning = "[Warning] Multiple displays were found, but no display id was specified! Defaulting to the first display found, however this default is not guaranteed to be consistent across captures. A display id should be specified.\n" +
	"A display ID can be specified with the [-d display-id] option.\n" +
	"See \"dumpsys SurfaceFlinger --display-id\" for valid display IDs.\n"

func TestScreenshotUsesPinnedTransportAndDecodesPNG(t *testing.T) {
	data := screenshotFixture(t)
	client := fakeADB(t, "test \"$*\" = '-t 7 exec-out screencap -p'\n"+printPNG(data))
	client, err := client.WithTransportID("7")
	if err != nil {
		t.Fatal(err)
	}
	img, info, err := client.ScreenshotWithInfo(t.Context(), "emulator-5554")
	if err != nil {
		t.Fatal(err)
	}
	if info != "" {
		t.Fatalf("single display returned a notice: %q", info)
	}
	if img.Bounds() != image.Rect(0, 0, 3, 4) {
		t.Fatalf("unexpected screenshot bounds %v", img.Bounds())
	}
	if got := color.NRGBAModel.Convert(img.At(1, 2)); got != (color.NRGBA{R: 200, G: 100, B: 50, A: 255}) {
		t.Fatalf("unexpected decoded color: %v", got)
	}
}

func TestScreenshotAcceptsAOSPMultipleDisplayWarningBeforePNG(t *testing.T) {
	for _, spec := range []struct{ name, prefix string }{
		{name: "AOSP", prefix: testDisplayWarning},
		{name: "CRLF wrapper", prefix: strings.ReplaceAll(testDisplayWarning, "\n", "\r\n")},
	} {
		t.Run(spec.name, func(t *testing.T) {
			data := append([]byte(spec.prefix), screenshotFixture(t)...)
			adb := fakeADB(t, "test \"$*\" = '-t 7 exec-out screencap -p'\n"+printPNG(data))
			adb, err := adb.WithTransportID("7")
			if err != nil {
				t.Fatal(err)
			}
			img, info, err := adb.ScreenshotWithInfo(t.Context(), "emulator-5554")
			if err != nil {
				t.Fatal(err)
			}
			if info != "Device default display; multiple displays detected" {
				t.Fatalf("missing default display scope notice: %q", info)
			}
			if img.Bounds() != image.Rect(0, 0, 3, 4) {
				t.Fatalf("unexpected screenshot bounds %v", img.Bounds())
			}
		})
	}
}

func TestScreenshotRejectsUnexpectedPreamblesWithoutExposingOutput(t *testing.T) {
	fixture := screenshotFixture(t)
	testCases := []struct {
		name, output, errorText string
		withPNG                 bool
	}{
		{"empty", "", "no screenshot", false},
		{"warning only", testDisplayWarning, "no screenshot", false},
		{"known capture failure", testDisplayWarning + "Capturing failed.\n", "no screenshot", false},
		{"unknown prefix", "vendor private content\n", "no PNG header", true},
		{"unknown text alone", "vendor private content\n", "no PNG header", false},
		{"extra prefix", "vendor private content\n" + testDisplayWarning, "no PNG header", true},
		{"unknown text after warning", testDisplayWarning + "vendor private content\n", "no PNG header", true},
		{"partial warning", strings.Split(testDisplayWarning, "\n")[0] + "\n", "no PNG header", true},
	}
	for _, test := range testCases {
		t.Run(test.name, func(t *testing.T) {
			data := []byte(test.output)
			if test.withPNG {
				data = append(data, fixture...)
			}
			img, info, err := decodeScreenshot(t.Context(), data)
			if img != nil || info != "" || err == nil || !strings.Contains(err.Error(), test.errorText) || strings.Contains(err.Error(), "private content") {
				t.Fatalf("unexpected error or leaked diagnostic: %q, %v", info, err)
			}
		})
	}
}

func TestScreenshotRefusesUnverifiedTransport(t *testing.T) {
	client := New("/does-not-exist")
	if _, err := client.Screenshot(t.Context(), "emulator-5554"); err == nil || !strings.Contains(err.Error(), "verified adb transport") {
		t.Fatalf("unverified connection was accepted: %v", err)
	}
}

func TestScreenshotCancelsPendingRead(t *testing.T) {
	client := fakeADB(t, `
printf 'pending output'
exec sleep 30
`)
	client, _ = client.WithTransportID("7")
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	if _, err := client.Screenshot(ctx, "test-device"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestScreenshotEncodedSizeLimitAndPrivateDiagnostics(t *testing.T) {
	oversized := fakeADB(t, printPNG([]byte(testDisplayWarning))+fmt.Sprintf("\nexec head -c %d /dev/zero", maxScreenshotBytes))
	oversized, _ = oversized.WithTransportID("7")
	if _, err := oversized.Screenshot(t.Context(), "test-device"); err == nil || !strings.Contains(err.Error(), "encoded size limit") {
		t.Fatalf("oversized encoded screenshot: %v", err)
	}
	failed := fakeADB(t, `
printf 'device offline with private content\n' >&2
exit 17
`)
	failed, _ = failed.WithTransportID("7")
	if _, err := failed.Screenshot(t.Context(), "test-device"); err == nil || !strings.Contains(err.Error(), "device is offline") || strings.Contains(err.Error(), "private content") {
		t.Fatalf("private diagnostics reached caller or known error lost: %v", err)
	}
}

func TestScreenshotRejectsInvalidPNGAndOversizedDimensions(t *testing.T) {
	data := screenshotFixture(t)
	for _, raw := range [][]byte{[]byte("not a PNG"), data[:len(data)-4], append(bytes.Clone(data), 'X')} {
		if _, info, err := decodeScreenshot(t.Context(), raw); info != "" || err == nil {
			t.Fatal("malformed screenshot accepted or received a scope notice")
		}
		if _, info, err := decodeScreenshot(t.Context(), append([]byte(testDisplayWarning), raw...)); info != "" || err == nil {
			t.Fatal("valid warning hid a malformed screenshot")
		}
	}
	for _, bounds := range [][2]uint32{{maxScreenshotDimension + 1, 1}, {maxScreenshotDimension, maxScreenshotDimension}} {
		mutated := bytes.Clone(data)
		binary.BigEndian.PutUint32(mutated[16:20], bounds[0])
		binary.BigEndian.PutUint32(mutated[20:24], bounds[1])
		binary.BigEndian.PutUint32(mutated[29:33], crc32.ChecksumIEEE(mutated[12:29]))
		if _, info, err := decodeScreenshot(t.Context(), mutated); info != "" || err == nil || !strings.Contains(err.Error(), "decoded dimension or pixel limit") {
			t.Fatalf("oversized image header accepted: %v", err)
		}
	}
}

func screenshotFixture(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 3, 4))
	img.SetNRGBA(1, 2, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func printPNG(data []byte) string {
	var command strings.Builder
	command.WriteString("printf '")
	for _, value := range data {
		fmt.Fprintf(&command, "\\%03o", value)
	}
	command.WriteByte('\'')
	return command.String()
}
